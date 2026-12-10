package main

import (
	"strings"
	"testing"

	"github.com/jmylchreest/aide/aide/pkg/memory"
	"github.com/jmylchreest/aide/aide/pkg/personalcontext"
)

func TestAssessPersonalContext(t *testing.T) {
	changelog := "When editing changelog entries"
	rows, other := assessPersonalContext([]SessionDecision{
		{Topic: "change-notes", Value: "Write terse fragments.", Precedence: 100, DecisionContext: memory.DecisionContext{Applicability: &memory.Applicability{Text: &changelog}}},
		{Topic: "comments", Value: "Explain intent."},
		{Topic: "errors", Value: "Wrap errors."},
	}, []personalcontext.Record{
		{Kind: "decision", SourceID: "prefs", Topic: "change-notes", Content: "Use complete sentences."},
		{Kind: "decision", SourceID: "another-source", Topic: "change-notes", Content: "Use complete sentences."},
		{Kind: "decision", SourceID: "prefs", Topic: "comments", Content: "Explain intent."},
		{Kind: "decision", SourceID: "prefs", Topic: "errors", Content: "Return errors as-is."},
		{Kind: "decision", SourceID: "one", Topic: "headings", Content: "Use title case."},
		{Kind: "decision", SourceID: "two", Topic: "headings", Content: "Use sentence case."},
		{Kind: "guidance", SourceID: "agents", Content: "Reference some notes."},
	})
	if len(rows) != 4 || len(other) != 1 || other[0].SourceID != "agents" {
		t.Fatalf("unexpected rows or guidance: %+v, %+v", rows, other)
	}
	got := rows[0].Assessment
	for _, want := range []string{changelog, "Write terse fragments.", "only where", "another-source, prefs", "Use complete sentences."} {
		if !strings.Contains(got, want) {
			t.Errorf("assessment should contain %q, got %q", want, got)
		}
	}
	if rows[0].Precedence != 100 || strings.Count(got, "Use complete sentences.") != 1 {
		t.Fatal("merge lost project weight or repeated the equivalent default")
	}
	if got := rows[1].Assessment; strings.Count(got, "Explain intent.") != 1 || !strings.Contains(got, "Also supplied by personal sources prefs") {
		t.Errorf("expected one rule with both sources, got %q", got)
	}
	if !strings.Contains(rows[2].Assessment, "Shadowed") || !strings.Contains(rows[3].Assessment, "Unresolved overlap") {
		t.Fatalf("expected shadowing and conflict, got %+v", rows)
	}
}
