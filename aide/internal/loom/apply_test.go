package loom

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/jmylchreest/aide/aide/pkg/contextshare"
	"github.com/jmylchreest/aide/aide/pkg/memory"
	"github.com/jmylchreest/aide/aide/pkg/personalcontext"
)

func TestApplyPersonalDecisionImportAndEdit(t *testing.T) {
	home := t.TempDir()
	configDir := filepath.Join(home, ".aide", "config")
	if err := os.MkdirAll(configDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(configDir, "aide.json"), []byte(`{"loom":{"enabled":true}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	applicability := "Changelog entries"
	decision := memory.Decision{
		Topic: "change-notes", Decision: "Explain every change.",
		DecisionMetadata: memory.DecisionMetadata{Scope: memory.DecisionScopeProject, Tags: []string{"writing", "review"}},
		Checkout:         &memory.CheckoutProvenance{ID: "checkout-id", Branch: "example", Commit: "abc123"},
		Rationale:        "Help future readers.", Details: "# Example\nDescribe why.",
		References: []string{"https://example.test/notes"}, DecidedBy: "example",
		CreatedAt:       time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
		DecisionContext: memory.DecisionContext{Applicability: &memory.Applicability{Text: &applicability}},
		Precedence:      17,
	}
	exported := string(contextshare.MarshalDecision(&decision))
	cache := new(snapshotCache)
	before := cache.refresh(home)
	for _, want := range []string{"created", "exists"} {
		result, err := applyDecision(home, &personalcontext.ApplyInput{Markdown: exported, Import: true})
		if err != nil || result.Status != want {
			t.Fatalf("import = %+v, %v, want %s", result, err, want)
		}
	}
	personal := filepath.Join(home, ".aide", "personal")
	path := contextshare.DecisionPath(personal, &decision)
	data, err := os.ReadFile(path)
	if err != nil || string(data) != exported {
		t.Fatalf("expected an exact copy of the export: %v", err)
	}
	snapshot := cache.refresh(home)
	if len(snapshot.Records) != 1 {
		t.Fatalf("expected one wire record, got %d", len(snapshot.Records))
	}
	var wire personalcontext.Record
	if err := json.Unmarshal(snapshot.Records[0], &wire); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(wire.DecisionMetadata, decision.DecisionMetadata) ||
		!reflect.DeepEqual(wire.DecisionContext, decision.DecisionContext) ||
		!reflect.DeepEqual(wire.Checkout, decision.Checkout) ||
		!reflect.DeepEqual(wire.References, decision.References) ||
		wire.Topic != decision.Topic || wire.Content != decision.Decision ||
		wire.Rationale != decision.Rationale || wire.Details != decision.Details ||
		wire.DecidedBy != decision.DecidedBy || wire.CreatedAt != decision.CreatedAt.Format(time.RFC3339Nano) ||
		wire.Precedence == nil || *wire.Precedence != decision.Precedence {
		t.Fatalf("wire record lost Markdown revision fields: %+v", wire)
	}

	decision.Decision = "Write complete sentences."
	decision.DecisionContext = memory.DecisionContext{}
	decision.Precedence = 0
	decision.Tags = nil
	edited := string(contextshare.MarshalDecision(&decision))
	if _, err := applyDecision(home, &personalcontext.ApplyInput{Markdown: edited, Import: true}); err == nil {
		t.Fatal("conflicting import should fail")
	}
	if _, err := applyDecision(home, &personalcontext.ApplyInput{Markdown: edited, InheritContext: true, InheritPrecedence: true, InheritTags: true}); err != nil {
		t.Fatal(err)
	}
	latest, diagnostics := latestPersonalDecisions(observeDecisionSources(personal), decisionsID)
	d := latest[decision.Topic]
	if len(diagnostics) != 0 || d == nil || !d.CreatedAt.After(decision.CreatedAt) || d.Decision != decision.Decision ||
		d.Applicability.Label() != applicability || d.Precedence != 17 || d.Scope != memory.DecisionScopePersonal || !reflect.DeepEqual(d.Tags, []string{"writing", "review"}) {
		t.Fatalf("unexpected current revision: %+v", d)
	}
	after := cache.refresh(home)
	if before.Hash == after.Hash || len(after.Records) != 1 {
		t.Fatal("write did not invalidate the cached snapshot")
	}
	if _, err := applyDecision(home, &personalcontext.ApplyInput{Markdown: "not a decision", Import: true}); err == nil {
		t.Fatal("malformed decision should fail")
	}
}

func TestNamedPersonalStores(t *testing.T) {
	home := t.TempDir()
	config := filepath.Join(home, ".aide", "config", "aide.json")
	if err := os.MkdirAll(filepath.Dir(config), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(config, []byte(`{"loom":{"enabled":true,"default_store":"work","stores":{"work":{"path":"~/notes/work"}}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	input := personalcontext.ApplyInput{
		Markdown: "---\ntopic: worktrees\ndecision: Use a local worktree root.\ncreated_at: 2026-12-01T00:00:00Z\n---\n",
		Import:   true,
	}
	written, err := applyDecision(home, &input)
	if err != nil || written.StoreID != "work" || written.Status != "created" {
		t.Fatalf("write to configured default: %+v %v", written, err)
	}
	input.StoreID = "personal"
	written, err = applyDecision(home, &input)
	if err != nil || written.StoreID != "personal" || written.Status != "created" {
		t.Fatalf("write to explicit built-in store: %+v %v", written, err)
	}
	input.StoreID = "unknown"
	if _, err := applyDecision(home, &input); err == nil {
		t.Fatal("unknown store was accepted")
	}
	records, _ := personalcontext.DecodeRecords(listContext(observeSources(home)))
	if len(records) != 2 || records[0].StoreID != "personal" || records[1].StoreID != "work" ||
		records[0].SourceID == records[1].SourceID {
		t.Fatalf("two stores did not retain independent revisions: %+v", records)
	}
}
