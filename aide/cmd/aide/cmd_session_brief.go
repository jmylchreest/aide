package main

import (
	"slices"

	"github.com/jmylchreest/aide/aide/pkg/memory"
)

// Project only an already resolved snapshot. Never rank instructions against
// memories or infer that an unmatched rule does not apply.
func sessionBrief(full SessionInitResult) SessionInitResult {
	const maxExamples = 3
	const maxModules = 4
	result := full
	result.Brief = true
	result.Decisions = slices.Clone(full.Decisions)
	for i := range result.Decisions {
		d := &result.Decisions[i]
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
