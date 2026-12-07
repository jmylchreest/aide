package loom

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/jmylchreest/aide/aide/pkg/personalcontext"
)

// Both list and status use this view so their hashes describe exactly what
// callers can see. The cache retains the underlying diagnostic snapshot.
func contentOnly(response personalcontext.ListResponse) personalcontext.ListResponse {
	response.Diagnostics = nil
	if !slices.ContainsFunc(response.Sources, func(source personalcontext.Source) bool {
		return source.Status != "ok"
	}) {
		return response
	}
	published := make(map[string]bool)
	for _, raw := range response.Records {
		var record personalcontext.Record
		if json.Unmarshal(raw, &record) == nil {
			published[record.SourceID] = true
		}
	}
	sources := make([]personalcontext.Source, 0, len(response.Sources))
	for _, source := range response.Sources {
		if published[source.ID] {
			source.Status = "ok"
			sources = append(sources, source)
		}
	}
	response.Sources = sources
	response.Records = slices.Clone(response.Records)
	response.SetHashes()
	return response
}

func promptMarkdown(response personalcontext.ListResponse) string {
	var decisions, guidance, references strings.Builder
	for _, raw := range response.Records {
		var record personalcontext.Record
		if json.Unmarshal(raw, &record) != nil {
			continue
		}
		switch record.Kind {
		case "decision":
			fmt.Fprintf(&decisions, "### %s\n\n%s\n\n", record.Topic, strings.TrimSpace(record.Content))
			fmt.Fprintf(&decisions, "**Scope** %s\n\n", record.Scope)
			if applicability := record.Applicability.Label(); applicability != "" {
				fmt.Fprintf(&decisions, "**Applies when** %s\n\n", applicability)
			}
			if len(record.Tags) > 0 {
				fmt.Fprintf(&decisions, "**Tags** %s\n\n", strings.Join(record.Tags, ", "))
			}
			if record.Precedence != nil && *record.Precedence != 0 {
				fmt.Fprintf(&decisions, "**Precedence** %d\n\n", *record.Precedence)
			}
			if len(record.Supersedes) > 0 {
				fmt.Fprintf(&decisions, "**Supersedes within this scope** %s\n\n", strings.Join(record.Supersedes, ", "))
			}
			if rationale := strings.TrimSpace(record.Rationale); rationale != "" {
				fmt.Fprintf(&decisions, "%s\n\n", rationale)
			}
			if details := strings.TrimSpace(record.Details); details != "" {
				fmt.Fprintf(&decisions, "%s\n\n", details)
			}
			for _, reference := range record.References {
				fmt.Fprintf(&decisions, "- %s\n", reference)
			}
			if len(record.References) > 0 {
				decisions.WriteString("\n")
			}
		case "guidance":
			fmt.Fprintf(&guidance, "### %s (%s)\n\n%s%s\n\n", record.SourceID, record.Scope, record.Applicability.Prefix(), strings.TrimSpace(record.Content))
		case "reference", "memory":
			fmt.Fprintf(&references, "### %s (%s)\n\n%s\n\n", record.SourceID, record.Scope, strings.TrimSpace(record.Content))
		}
	}
	var prompt strings.Builder
	for _, section := range []struct {
		title string
		body  *strings.Builder
	}{
		{"Decisions", &decisions},
		{"Guidance", &guidance},
		{"References and memories", &references},
	} {
		if section.body.Len() > 0 {
			fmt.Fprintf(&prompt, "## %s\n\n%s\n\n", section.title, strings.TrimSpace(section.body.String()))
		}
	}
	if prompt.Len() == 0 {
		return ""
	}
	return strings.TrimSpace(prompt.String()) + "\n"
}
