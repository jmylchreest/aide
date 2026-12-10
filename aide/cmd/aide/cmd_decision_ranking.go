package main

import (
	"cmp"
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/jmylchreest/aide/aide/internal/loom"
	"github.com/jmylchreest/aide/aide/pkg/anchor"
	"github.com/jmylchreest/aide/aide/pkg/memory"
	"github.com/jmylchreest/aide/aide/pkg/personalcontext"
	"github.com/jmylchreest/aide/aide/pkg/store"
)

type rankedContext struct {
	personalcontext.Record
	ScopeTier       int         `json:"scope_tier"`
	PrecedenceOrder int         `json:"precedence_order"`
	MemoryRank      *memoryRank `json:"memory_rank,omitempty"`
	Status          string      `json:"status"`
	Reason          string      `json:"reason"`
}

type effectiveContext struct {
	Hash        string            `json:"collection_hash,omitempty"`
	Cache       string            `json:"cache,omitempty"`
	Ranked      []rankedContext   `json:"ranked"`
	Decisions   []SessionDecision `json:"decisions"`
	Diagnostics []string          `json:"diagnostics,omitempty"`
}

// AIDE applies scope admission and ranking to the user-owned Loom snapshot.
func loadEffectiveContext(_ context.Context, dbPath, topic string, rows []SessionDecision) (effectiveContext, []personalcontext.Record) {
	read, teams := loom.Read()
	return rankProjectContext(dbPath, topic, rows, read, teams)
}

func rankProjectContext(dbPath, topic string, rows []SessionDecision, read personalcontext.ReadResult, teams []string) (effectiveContext, []personalcontext.Record) {
	project := store.ProjectRootFromDB(dbPath)
	if resolved, err := filepath.EvalSymlinks(project); err == nil {
		project = resolved
	}
	return rankContext(project, topic, rows, read, teams)
}

func rankContext(project, topic string, rows []SessionDecision, read personalcontext.ReadResult, teams []string) (effectiveContext, []personalcontext.Record) {
	result := effectiveContext{Hash: read.Hash, Cache: read.Cache, Diagnostics: read.Diagnostics, Ranked: []rankedContext{}, Decisions: []SessionDecision{}}
	for _, row := range rows {
		if topic != "" && topic != row.Topic {
			continue
		}
		metadata := row.DecisionMetadata
		if metadata.Scope == "" {
			metadata.Scope, metadata.ScopeID = memory.DecisionScopeProject, project
		}
		result.Ranked = append(result.Ranked, rankedContext{
			Record: personalcontext.Record{
				Kind: "decision", Topic: row.Topic, Content: row.Value, Rationale: row.Rationale,
				Details: row.Details, DecidedBy: row.DecidedBy, References: row.References, Checkout: row.Checkout,
				DecisionContext: row.DecisionContext, DecisionMetadata: metadata, CreatedAt: row.CreatedAt, Precedence: &row.Precedence,
				SourceID: originLabel(row),
			},
			ScopeTier: 4, PrecedenceOrder: row.Precedence, Status: "included", Reason: "active project decision",
		})
	}
	proxy := admitLoomContext(project, read.Records, teams)
	slices.SortStableFunc(proxy, compareContextRank)
	var active []personalcontext.Record
	for i, entry := range proxy {
		if entry.Status == "included" {
			if entry.Kind == "decision" && slices.ContainsFunc(proxy[:i], func(earlier rankedContext) bool {
				return earlier.Status == "included" && earlier.Kind == "decision" && earlier.Topic == entry.Topic && earlier.Content != entry.Content &&
					(earlier.ScopeTier > entry.ScopeTier || earlier.PrecedenceOrder > entry.PrecedenceOrder) &&
					(projectWide(earlier.Applicability) || sameScope(earlier.Applicability, entry.Applicability))
			}) {
				entry.Status, entry.Reason = "shadowed", "higher-ranked decision covers the same applicability"
			} else {
				active = append(active, entry.Record)
			}
		}
		proxy[i] = entry
		if topic == "" || entry.Kind != "decision" || entry.Topic == topic {
			if entry.Status == "excluded" {
				entry.Record = personalcontext.Record{
					Kind: entry.Kind, SourceID: entry.SourceID,
					DecisionMetadata: memory.DecisionMetadata{Scope: entry.Scope, ScopeID: entry.ScopeID},
				}
			} else if entry.Status == "included" && entry.Kind == "decision" && coveredByProjectDecision(rows, entry) {
				entry.Status, entry.Reason = "shadowed", "active project decision covers this applicability"
			}
			result.Ranked = append(result.Ranked, entry)
		}
	}
	slices.SortStableFunc(result.Ranked, compareContextRank)
	assessed, other := assessPersonalContext(slices.Clone(rows), active)
	for _, row := range assessed {
		if topic == "" || row.Topic == topic {
			result.Decisions = append(result.Decisions, row)
		}
	}
	return result, other
}

func admitLoomContext(project string, records []personalcontext.Record, teams []string) []rankedContext {
	now, cfg := time.Now(), memoryScoringConfig()
	proxy := make([]rankedContext, 0, len(records))
	var projectName string
	for _, record := range records {
		if record.SourceScope != "" {
			record.Scope, record.ScopeID = record.SourceScope, record.SourceScopeID
		}
		if record.Scope == "" {
			record.Scope = memory.DecisionScopePersonal
		}
		rank := rankedContext{Record: record, Status: "included"}
		switch record.Scope {
		case memory.DecisionScopePersonal:
			filtersByProject := record.Kind == "decision" || record.Kind == "memory"
			if filtersByProject && projectName == "" && len(record.Tags) > 0 {
				projectName, _ = anchor.ProjectIdentity(project)
			}
			if !filtersByProject || personalcontext.AppliesToProject(record.Tags, projectName) {
				rank.ScopeTier, rank.Reason = 1, "personal default"
			} else {
				rank.Reason = "personal " + record.Kind + " is tagged for another project"
			}
		case memory.DecisionScopeProject:
			if record.ScopeID != "" && record.ScopeID == project {
				rank.ScopeTier, rank.Reason = 3, "matches the active project"
			}
		case memory.DecisionScopeTeam:
			if record.ScopeID != "" && slices.Contains(teams, record.ScopeID) {
				rank.ScopeTier, rank.Reason = 2, "team admitted by user configuration"
			}
		}
		if rank.ScopeTier == 0 {
			rank.Status = "excluded"
			if rank.Reason == "" {
				rank.Reason = "scope is not active in this lookup"
			}
		}
		if record.Kind == "decision" && record.Precedence != nil {
			rank.PrecedenceOrder = *record.Precedence
		}
		if rank.ScopeTier > 0 && record.Memory != nil {
			value := rankMemory(record.Memory, now, cfg, memoryScopeBias(record.Scope), record.WeightModifier)
			rank.MemoryRank = &value
		}
		proxy = append(proxy, rank)
	}
	return proxy
}

func coveredByProjectDecision(rows []SessionDecision, entry rankedContext) bool {
	return slices.ContainsFunc(rows, func(row SessionDecision) bool {
		related := row.Topic == entry.Topic || slices.Contains(row.Supersedes, entry.Topic) || slices.Contains(entry.Supersedes, row.Topic)
		return related && row.Value != entry.Content && (projectWide(row.Applicability) || sameScope(row.Applicability, entry.Applicability))
	})
}

func compareContextRank(a, b rankedContext) int {
	kinds := [...]string{"decision", "guidance", "reference", "memory"}
	if order := cmp.Compare(slices.Index(kinds[:], a.Kind), slices.Index(kinds[:], b.Kind)); order != 0 {
		return order
	}
	if a.Kind == "memory" {
		if a.MemoryRank == nil || b.MemoryRank == nil {
			return cmp.Compare(b.ScopeTier, a.ScopeTier)
		}
		if a.MemoryRank.ScoringEnabled && b.MemoryRank.ScoringEnabled {
			return cmp.Compare(b.MemoryRank.EffectiveScore, a.MemoryRank.EffectiveScore)
		}
		return 0
	}
	if order := cmp.Compare(b.ScopeTier, a.ScopeTier); order != 0 {
		return order
	}
	if byPrecedence := cmp.Compare(b.PrecedenceOrder, a.PrecedenceOrder); byPrecedence != 0 {
		return byPrecedence
	}
	return cmp.Compare(b.WeightModifier, a.WeightModifier)
}

func (r effectiveContext) text() string {
	var out strings.Builder
	for _, row := range r.Decisions {
		text := row.Assessment
		if text == "" {
			text = projectDecisionText(row)
		}
		fmt.Fprintf(&out, "- %s\n", text)
	}
	if len(r.Ranked) > 0 {
		out.WriteString("\n## Ranking\n\n")
		for _, entry := range r.Ranked {
			title := entry.Topic
			if title == "" {
				title = entry.Kind
			}
			fmt.Fprintf(&out, "- %s (%s, %s) — %s, scope tier %d, precedence %d, source modifier %+d. %s.\n",
				title, entry.Scope, entry.SourceID, entry.Status, entry.ScopeTier, entry.PrecedenceOrder, entry.WeightModifier, entry.Reason)
			if entry.MemoryRank != nil {
				fmt.Fprintf(&out, "  Memory score %.2f base + %d scope %+d source = %.2f.\n", entry.MemoryRank.BaseScore, entry.MemoryRank.ScopeBias, entry.WeightModifier, entry.MemoryRank.EffectiveScore)
			}
			if entry.Status == "included" && entry.Kind != "decision" {
				fmt.Fprintf(&out, "\n%s\n\n", entry.Content)
			}
		}
	}
	for _, diagnostic := range r.Diagnostics {
		fmt.Fprintln(&out, "Warning:", diagnostic)
	}
	return out.String()
}
