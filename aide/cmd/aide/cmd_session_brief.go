package main

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/jmylchreest/aide/aide/pkg/memory"
	"github.com/jmylchreest/aide/aide/pkg/personalcontext"
)

// Explicit false markers distinguish opt-out from an empty set of rules.
func skipSessionDecisions() error {
	var result SessionInitResult
	sessionInitDefaults(&result)
	return printJSON(struct {
		SessionInitResult
		Brief         bool `json:"brief"`
		DecisionsOnly bool `json:"decisions_only"`
	}{SessionInitResult: result})
}

// sessionDecisionContext refreshes rules on prompt submission. Only an
// authoritative read can tell a harness that a previously known rule is gone.
func sessionDecisionContext(dbPath string, inputs sessionLoom) error {
	if !validateProjectRoot(dbPath) {
		return errors.New("cannot refresh decisions outside the project root")
	}
	var result SessionInitResult
	rows, err := collectProjectDecisionRows(dbPath, func() ([]*memory.Decision, error) {
		return readStoreDecisions(dbPath)
	}, false, &result)
	if err != nil {
		return fmt.Errorf("refresh decisions: %w", err)
	}
	if !inputs.Disabled {
		// Loom shares a snapshot across kinds. Omit observations before
		// admission so this path never scores personal memories.
		var rules []personalcontext.Record
		for _, record := range inputs.Read.Records {
			if record.Kind == "decision" {
				rules = append(rules, record)
			}
		}
		inputs.Read.Records = rules
		assessed, _ := rankProjectContext(dbPath, "", rows, inputs.Read, inputs.Teams)
		rows = assessed.Decisions
		result.PersonalContextDiagnostics = assessed.Diagnostics
	}
	result.Decisions = rows
	result.DecisionsOnly = true
	result = sessionBrief(result)
	sessionInitDefaults(&result)
	return printJSON(result)
}

// Loom reports adjustments such as capped weights even when every source
// loaded. Only incomplete reads should delay personal rule changes.
func personalReadIncomplete(diagnostics []string) bool {
	return slices.ContainsFunc(diagnostics, func(message string) bool {
		return !strings.HasPrefix(message, "info: ")
	})
}

// Project only an already resolved snapshot. Never rank instructions against
// memories or infer that an unmatched rule does not apply.
func sessionBrief(full SessionInitResult) SessionInitResult {
	const maxExamples = 3
	const maxModules = 4
	result := full
	result.Brief = true
	if personalReadIncomplete(result.PersonalContextDiagnostics) {
		result.incompleteDecisionLayer("personal")
	}
	result.Decisions = slices.Clone(full.Decisions)
	for i := range result.Decisions {
		d := &result.Decisions[i]
		// A rationale or reference can change even if the visible rule did not.
		d.Revision = personalcontext.HashJSON(d)
		if d.OriginKind != "personal" && len(d.LoomOrigins) > 0 {
			// Keep the project component comparable to a project-only read
			// when a personal source is temporarily unavailable.
			project := full.Decisions[i]
			project.Assessment, project.LoomOrigins = "", nil
			d.ProjectRevision = personalcontext.HashJSON(project)
		}
		// Compound assessments can contain qualifications, alternatives and
		// personal defaults. Leave them intact, even if they are long.
		plain := d.Assessment == "" || d.Assessment == projectDecisionText(*d)
		d.Expandable = d.Details != "" || len(d.References) > 0 || len(d.LoomOrigins) > 0
		if plain && d.Value != "" && d.Precedence < memory.PrecedenceOverride && d.Rationale != "" {
			d.Expandable = true
			d.Rationale = ""
			if d.Assessment != "" {
				d.Assessment = projectDecisionText(*d)
			}
		}
		d.Details, d.References = "", nil
	}
	result.ProjectMemories = make([]SessionMemory, 0, len(full.ProjectMemories))
	examples := 0
	for _, m := range full.ProjectMemories {
		// Project memory_get cannot retrieve personal records.
		if m.LoomOrigin == nil && m.ID != "" {
			if examples >= maxExamples {
				result.ProjectMemoryOverflow = true
				continue
			}
			examples++
			m.Content = memoryPreview(m.Content)
		}
		result.ProjectMemories = append(result.ProjectMemories, m)
	}
	result.RecentSessions = nil
	for _, session := range full.RecentSessions {
		if session == nil || len(session.Memories) == 0 {
			continue
		}
		recent := *session
		item := *recent.Memories[0]
		item.Content = memoryPreview(item.Content)
		recent.Memories = []*memory.Memory{&item}
		result.RecentSessions = []*SessionGroup{&recent}
		break
	}
	result.CodebaseMap = full.CodebaseMap[:min(len(full.CodebaseMap), maxModules)]
	return result
}
