package main

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/jmylchreest/aide/aide/pkg/memory"
	"github.com/jmylchreest/aide/aide/pkg/personalcontext"
)

func decisionContext(backend *Backend, args []string) error {
	var topic string
	for _, arg := range args {
		if arg == "--format=json" || arg == "--effective" {
			continue
		}
		if topic != "" || strings.HasPrefix(arg, "-") {
			return fmt.Errorf("usage: aide decision context [TOPIC] [--format=json]")
		}
		topic = arg
	}
	rows, err := sessionProjectDecisions(backend)
	if err != nil {
		return err
	}
	result, _ := loadEffectiveContext(context.Background(), backend.dbPath, topic, rows)
	if wantJSON(args) {
		return printJSON(result)
	}
	if topic != "" && len(result.Decisions) == 0 {
		fmt.Println("No decision found for topic:", topic)
	}
	fmt.Print(result.text())
	return nil
}

func withPersonalContext(dbPath string, rows []SessionDecision) ([]SessionDecision, []personalcontext.Record, []string) {
	result, other := loadEffectiveContext(context.Background(), dbPath, "", rows)
	return result.Decisions, other, result.Diagnostics
}

type personalCandidate struct {
	personalcontext.Record
	sources    []string
	rationales []string
	origins    []loomOrigin
}

func assessPersonalContext(rows []SessionDecision, records []personalcontext.Record) ([]SessionDecision, []personalcontext.Record) {
	byTopic := make(map[string][]personalCandidate)
	var topics []string
	var other []personalcontext.Record
	for _, record := range records {
		if record.Kind != "decision" {
			other = append(other, record)
			continue
		}
		candidates, seen := byTopic[record.Topic]
		if !seen {
			topics = append(topics, record.Topic)
		}
		index := slices.IndexFunc(candidates, func(c personalCandidate) bool {
			return c.Content == record.Content && sameScope(c.Applicability, record.Applicability) &&
				slices.Equal(c.Supersedes, record.Supersedes)
		})
		if index == -1 {
			candidates = append(candidates, personalCandidate{Record: record})
			index = len(candidates) - 1
		}
		c := &candidates[index]
		c.origins = append(c.origins, recordOrigin(record))
		if !slices.Contains(c.sources, record.SourceID) {
			c.sources = append(c.sources, record.SourceID)
		}
		if record.Rationale != "" && !slices.Contains(c.rationales, record.Rationale) {
			c.rationales = append(c.rationales, record.Rationale)
		}
		byTopic[record.Topic] = candidates
	}

	projects := rows
	for _, topic := range topics {
		index := slices.IndexFunc(projects, func(row SessionDecision) bool { return row.Topic == topic })
		var project *SessionDecision
		if index != -1 {
			project = &rows[index]
		}
		assessment := assessTopic(topic, project, projects, byTopic[topic])
		var origins []loomOrigin
		for _, candidate := range byTopic[topic] {
			origins = append(origins, candidate.origins...)
		}
		if project != nil {
			project.Assessment = assessment
			project.LoomOrigins = origins
		} else {
			rows = append(rows, SessionDecision{Topic: topic, OriginKind: "personal", Assessment: assessment, LoomOrigins: origins})
		}
	}
	return rows, other
}

func assessTopic(topic string, project *SessionDecision, projects []SessionDecision, candidates []personalCandidate) string {
	var lines []string
	active := 0
	projectText := ""
	if project != nil {
		projectText = projectDecisionText(*project)
	}
	for _, c := range candidates {
		sort.Strings(c.sources)
		scope := string(c.Scope)
		if scope == "" {
			scope = "personal"
		}
		sources := scope + " sources " + strings.Join(c.sources, ", ")
		rationale := formatRationale(strings.Join(c.rationales, " / "))
		if project != nil && project.Value == c.Content && sameScope(project.Applicability, c.Applicability) && slices.Equal(project.Supersedes, c.Supersedes) {
			projectText += " Also supplied by " + sources + "." + rationale
			continue
		}
		var rules []string
		var coveringRules []string
		for _, row := range projects {
			if row.Topic != topic && !slices.Contains(row.Supersedes, topic) && !slices.Contains(c.Supersedes, row.Topic) {
				continue
			}
			rules = append(rules, row.Topic)
			if projectWide(row.Applicability) || sameScope(row.Applicability, c.Applicability) {
				coveringRules = append(coveringRules, row.Topic)
			}
		}
		label := "Personal default"
		if c.Scope != "" && c.Scope != memory.DecisionScopePersonal {
			label = scope + " guidance"
		}
		switch {
		case len(coveringRules) > 0:
			label = "Shadowed by project rules (" + strings.Join(coveringRules, ", ") + ")"
		case len(rules) > 0:
			label += " only where the following project rules do not apply (" + strings.Join(rules, ", ") + ")"
			active++
		default:
			active++
		}
		lines = append(lines, fmt.Sprintf("%s (%s) — %s%s%s", label, sources, c.Applicability.Prefix(), c.Content, rationale))

	}
	if active > 1 {
		lines = append([]string{"Unresolved overlap between personal sources. Treat the active personal defaults below as alternatives pending clarification."}, lines...)
	}
	if projectText != "" {
		lines = append([]string{projectText}, lines...)
		return strings.Join(lines, "\n  - ")
	}
	return "**" + topic + "**\n  - " + strings.Join(lines, "\n  - ")
}

func projectWide(a *memory.Applicability) bool {
	return a.IsBlank() || a.Kind == "project"
}

func sameScope(a, b *memory.Applicability) bool {
	if a.IsBlank() || b.IsBlank() {
		return a.IsBlank() && b.IsBlank()
	}
	if a.Text != nil || b.Text != nil {
		return a.Text != nil && b.Text != nil && *a.Text == *b.Text
	}
	// Compare selectors, since their display labels can be identical even
	// when the restrictions name different fields.
	return a.Kind == b.Kind && slices.EqualFunc(a.AnyOf, b.AnyOf, func(a, b memory.ApplicabilitySelector) bool {
		return a.Language == b.Language && a.Framework == b.Framework && a.Component == b.Component &&
			a.Concern == b.Concern && slices.Equal(a.Tools, b.Tools) && slices.Equal(a.Paths, b.Paths)
	})
}

func projectDecisionText(row SessionDecision) string {
	return fmt.Sprintf("**%s** (%s project rule) — %s%s%s%s", row.Topic, originLabel(row), row.Applicability.Prefix(), row.Value, formatRationale(row.Rationale), supersedesText(row.Supersedes))
}

func formatRationale(rationale string) string {
	if rationale == "" {
		return ""
	}
	return " (" + rationale + ")"
}

func supersedesText(topics []string) string {
	if len(topics) == 0 {
		return ""
	}
	return " Supersedes within applicability: " + strings.Join(topics, ", ") + "."
}
