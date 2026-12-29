package main

import (
	"cmp"
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"unicode"

	"github.com/jmylchreest/aide/aide/pkg/memory"
	"github.com/jmylchreest/aide/aide/pkg/personalcontext"
)

const defaultDecisionSearchLimit = 8

// Split identifiers and paths the same way for prompts and explicit queries.
// Match only whole terms so short names such as "go" do not match "ongoing".
func decisionTerms(text string) []string {
	return strings.FieldsFunc(strings.ToLower(text), func(c rune) bool { return !unicode.IsLetter(c) && !unicode.IsDigit(c) })
}

// Search ranking cannot change a rule's authority. Score only after resolving
// the active records, and count each query term once at its strongest match.
func decisionMatchScore(query string, row SessionDecision) int {
	terms := decisionTerms(query)
	if len(terms) == 0 {
		return 0
	}
	topic := decisionTerms(row.Topic)
	if slices.Equal(terms, topic) {
		return 1000
	}
	words := map[string]int{}
	for _, term := range terms[:min(len(terms), 16)] {
		words[term] = 0
	}
	score := func(text string, weight int) {
		for _, word := range decisionTerms(text) {
			if prior, ok := words[word]; ok && prior < weight {
				words[word] = weight
			}
		}
	}
	score(row.Topic, 8)
	score(row.Applicability.Label(), 5)
	score(strings.Join(row.Tags, " "), 5)
	score(row.Value, 3)
	if row.Value == "" {
		score(row.Assessment, 3)
	}
	score(row.Rationale, 1)
	score(row.Details, 1)
	score(strings.Join(row.References, " "), 1)
	total := 0
	for _, weight := range words {
		total += weight
	}
	return total
}

type decisionPreview struct {
	Topic      string `json:"topic"`
	Source     string `json:"source"`
	Precedence int    `json:"precedence"`
	Preview    string `json:"preview"`
	Multiple   bool   `json:"multiple,omitempty"`
	memory.DecisionContext
}

// Limit topics, never the variants within a topic. A match in one source
// cannot silently settle a disagreement with another source.
func decisionPreviews(result effectiveContext, query string, limit int) []decisionPreview {
	type group struct {
		topic string
		score int
		rows  []decisionPreview
	}
	byTopic := make(map[string]*group)
	var groups []*group
	for _, e := range result.Ranked {
		if e.Kind != "decision" || e.Status != "included" {
			continue
		}
		g := byTopic[e.Topic]
		if g == nil {
			g = &group{topic: e.Topic}
			byTopic[e.Topic] = g
			groups = append(groups, g)
		}
		if query != "" {
			g.score = max(g.score, decisionMatchScore(query, SessionDecision{
				DecisionMetadata: e.DecisionMetadata, DecisionContext: e.DecisionContext,
				Topic: e.Topic, Value: e.Content, Rationale: e.Rationale, Details: e.Details, References: e.References,
			}))
		}
		g.rows = append(g.rows, decisionPreview{
			Topic: e.Topic, Source: e.SourceID, Precedence: e.PrecedenceOrder,
			Preview: truncate(strings.Join(strings.Fields(e.Content), " "), 120), DecisionContext: e.DecisionContext,
		})
	}
	slices.SortFunc(groups, func(a, b *group) int {
		if c := cmp.Compare(b.score, a.score); c != 0 {
			return c
		}
		if c := cmp.Compare(b.rows[0].Precedence, a.rows[0].Precedence); c != 0 {
			return c
		}
		return cmp.Compare(a.topic, b.topic)
	})
	previews := make([]decisionPreview, 0, len(groups))
	for i, g := range groups {
		if (limit > 0 && i >= limit) || (query != "" && g.score == 0) {
			break
		}
		for _, row := range g.rows {
			row.Multiple = len(g.rows) > 1
			previews = append(previews, row)
		}
	}
	return previews
}

func formatDecisionPreviews(rows []decisionPreview) string {
	if len(rows) == 0 {
		return "No matching decisions.\n"
	}
	var out strings.Builder
	out.WriteString("Decision previews. Expand a topic with decision_get (effective=true) or aide decision get TOPIC --effective.\n")
	for _, r := range rows {
		note := ""
		if r.Multiple {
			note = ", multiple sources or variants"
		}
		fmt.Fprintf(&out, "- %s (%s, precedence %d%s) %s%s%s\n", r.Topic, r.Source, r.Precedence, note, r.Applicability.Prefix(), r.Preview, supersedesText(r.Supersedes))
	}
	return out.String()
}

// Use the same decision hierarchy as session startup without refreshing
// subscriptions during a lookup. Personal admission happens before matching.
func lookupDecisions(ctx context.Context, dbPath string, list func() ([]*memory.Decision, error), topic string) (effectiveContext, error) {
	rows, err := projectDecisionRows(dbPath, list, false)
	if err != nil {
		return effectiveContext{}, err
	}
	result, _ := loadEffectiveContext(ctx, dbPath, topic, rows)
	return result, nil
}

// A failed source can leave an older revision visible. Raw Loom diagnostics
// may name unrelated files, so keep them out of targeted lookups.
func (r effectiveContext) lookupWarning() string {
	if personalReadIncomplete(r.Diagnostics) {
		return "Warning: Personal context was only partially read. Personal decisions may be missing or outdated.\n"
	}
	return ""
}

// Keep JSON output compatible with clients that expect an array or a topic.
func printDecisionJSON(value any, warning string) error {
	if warning != "" {
		fmt.Fprint(os.Stderr, warning)
	}
	return printJSON(value)
}

type decisionPreviewResult struct {
	rows    []decisionPreview
	warning string
}

func (r decisionPreviewResult) text() string {
	return r.warning + formatDecisionPreviews(r.rows)
}

func (r decisionPreviewResult) print(asJSON bool) error {
	if asJSON {
		return printDecisionJSON(r.rows, r.warning)
	}
	fmt.Print(r.text())
	return nil
}

func compactDecisionList(ctx context.Context, dbPath string, list func() ([]*memory.Decision, error), effective bool, origin string) (decisionPreviewResult, error) {
	if effective {
		if origin != "" {
			return decisionPreviewResult{}, fmt.Errorf("use either effective or origin for a compact list")
		}
		result, err := lookupDecisions(ctx, dbPath, list, "")
		if err != nil {
			return decisionPreviewResult{}, err
		}
		return decisionPreviewResult{rows: decisionPreviews(result, "", 0), warning: result.lookupWarning()}, nil
	}
	decisions, err := list()
	if err != nil {
		return decisionPreviewResult{}, err
	}
	rows := listedDecisions(dbPath, decisions, origin, true)
	result, _ := rankContext("", "", rows, personalcontext.ReadResult{}, nil)
	return decisionPreviewResult{rows: decisionPreviews(result, "", 0)}, nil
}

func searchDecisionTopics(ctx context.Context, dbPath string, list func() ([]*memory.Decision, error), query string, limit int) (decisionPreviewResult, error) {
	if len(decisionTerms(query)) == 0 {
		return decisionPreviewResult{}, fmt.Errorf("decision search requires a query with at least one word")
	}
	if limit == 0 {
		limit = defaultDecisionSearchLimit
	}
	if limit < 1 || limit > 50 {
		return decisionPreviewResult{}, fmt.Errorf("decision search limit must be between 1 and 50")
	}
	result, err := lookupDecisions(ctx, dbPath, list, "")
	if err != nil {
		return decisionPreviewResult{}, err
	}
	return decisionPreviewResult{rows: decisionPreviews(result, query, limit), warning: result.lookupWarning()}, nil
}

func decisionSearch(b *Backend, args []string) error {
	if len(args) == 0 || strings.HasPrefix(args[0], "--") {
		return fmt.Errorf("usage: aide decision search QUERY [--limit=N] [--format=json]")
	}
	limit, err := parseIntFlag(args[1:], "--limit=", defaultDecisionSearchLimit)
	if err != nil {
		return err
	}
	if limit == 0 {
		return fmt.Errorf("decision search limit must be between 1 and 50")
	}
	for _, arg := range args[1:] {
		if arg != "--json" && arg != "--format=json" && !strings.HasPrefix(arg, "--limit=") {
			return fmt.Errorf("unexpected argument %q, quote a multi-word query", arg)
		}
	}
	previews, err := searchDecisionTopics(context.Background(), b.dbPath, b.ListDecisions, args[0], limit)
	if err != nil {
		return err
	}
	return previews.print(wantJSON(args))
}

// A full context assessment also contains memories, guidance, and references.
// A topic expansion must never emit those unrelated records or excluded sources.
func decisionDetails(result effectiveContext, topic string) effectiveContext {
	detail := effectiveContext{Decisions: []SessionDecision{}, Ranked: []rankedContext{}}
	for _, d := range result.Decisions {
		if d.Topic == topic {
			detail.Decisions = append(detail.Decisions, d)
		}
	}
	for _, e := range result.Ranked {
		if e.Kind == "decision" && e.Topic == topic && e.Status != "excluded" {
			detail.Ranked = append(detail.Ranked, e)
		}
	}
	return detail
}

func formatDecisionDetails(detail effectiveContext, topic string) string {
	if len(detail.Decisions) == 0 {
		return "No decision found for topic: " + topic + "\n"
	}
	var out strings.Builder
	out.WriteString(detail.text())
	for _, e := range detail.Ranked {
		if e.Status != "included" {
			continue
		}
		if e.CreatedAt == "" && e.DecidedBy == "" && e.Details == "" && len(e.References) == 0 {
			continue
		}
		fmt.Fprintf(&out, "\n## %s", e.SourceID)
		if e.DecidedBy != "" {
			fmt.Fprintf(&out, " — %s", e.DecidedBy)
		}
		if e.CreatedAt != "" {
			fmt.Fprintf(&out, " (%s)", e.CreatedAt)
		}
		out.WriteString("\n")
		if e.Details != "" {
			fmt.Fprintln(&out, e.Details)
		}
		for _, ref := range e.References {
			fmt.Fprintf(&out, "- %s\n", ref)
		}
	}
	return out.String()
}
