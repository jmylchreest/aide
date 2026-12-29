package store

import (
	"context"
	"testing"

	"github.com/jmylchreest/aide/aide/pkg/code"
	"github.com/jmylchreest/aide/aide/pkg/memory"
	"github.com/jmylchreest/aide/aide/pkg/survey"
)

func TestCheckOpenCodeSearch(t *testing.T) {
	cs, cleanup := setupTestCodeStore(t)
	defer cleanup()
	sym := &code.Symbol{Name: "receiptEvidence", FilePath: "retrieval-evidence.ts"}
	if err := cs.AddSymbol(sym); err != nil {
		t.Fatal(err)
	}
	if err := cs.search.Delete(sym.ID); err != nil {
		t.Fatal(err)
	}
	if err := cs.CheckSearchIndex(); err != nil {
		t.Fatal(err)
	}
	if doc, err := cs.search.Document(sym.ID); err != nil || doc == nil {
		t.Fatalf("missing symbol after repair: %v", err)
	}
	healthy := cs.search
	if err := cs.CheckSearchIndex(); err != nil {
		t.Fatal(err)
	}
	if cs.search != healthy {
		t.Fatal("healthy index rebuilt")
	}
}

func TestCheckOpenSurveySearch(t *testing.T) {
	ss, cleanup := setupTestSurveyStore(t)
	defer cleanup()
	entry := &survey.Entry{Analyzer: survey.AnalyzerTopology, Kind: survey.KindModule, Name: "store", Title: "Store package"}
	if err := ss.AddEntry(entry); err != nil {
		t.Fatal(err)
	}
	if err := ss.idx.Apply(nil, []string{entry.ID}); err != nil {
		t.Fatal(err)
	}
	if err := ss.CheckSearchIndex(); err != nil {
		t.Fatal(err)
	}
	if doc, err := ss.idx.Lookup([]string{entry.ID}); err != nil || len(doc) != 1 || doc[0] == nil {
		t.Fatalf("missing entry after repair: %v", err)
	}
}

func TestCheckOpenMemorySearch(t *testing.T) {
	cs, _, cleanup := setupTestCombinedStore(t)
	defer cleanup()
	m := &memory.Memory{ID: "test", Content: "Prefer short summaries"}
	if err := cs.AddMemory(m); err != nil {
		t.Fatal(err)
	}
	if err := cs.search.DeleteMemory(m.ID); err != nil {
		t.Fatal(err)
	}
	if err := cs.CheckMemorySearch(context.Background()); err != nil {
		t.Fatal(err)
	}
	if count, err := cs.SearchCount(); err != nil || count != 1 {
		t.Fatalf("repaired memory count = %d: %v", count, err)
	}
}
