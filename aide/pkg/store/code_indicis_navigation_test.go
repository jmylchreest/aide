//go:build indicis_backend

package store

import (
	"strings"
	"testing"

	"github.com/jmylchreest/aide/aide/pkg/code"
)

func TestPackedNavigationSpelling(t *testing.T) {
	_, cs := packedFixture(t)
	defer cs.Close()
	// A full page of partial names must not bury the complete spelling.
	partial := []*code.Symbol{{Name: "load", StartLine: 1}}
	for i := range 24 {
		partial = append(partial, &code.Symbol{Name: "New", Signature: "Manager", StartLine: i + 2})
	}
	densityPublish(t, cs, []code.FileBatch{
		{Path: "api.go", Symbols: partial},
		{Path: "internal/files/api.go", Symbols: []*code.Symbol{
			{Name: "Load", StartLine: 3},
			{Name: "NewManager", StartLine: 4},
		}},
	})
	// The native search is case-folded. Resolve the entire boundary tie
	// using this spelling even when the previous request is cached.
	for _, query := range []string{"load", "Load", "load", "*Load*"} {
		hit := densitySearch(t, cs, query, code.SearchOptions{Limit: 1}, 1)[0].Symbol
		if hit.Name != strings.Trim(query, "*") {
			t.Fatalf("wrong spelling for %q: %q", query, hit.Name)
		}
	}
	for _, query := range []string{"new manager", "New Manager"} {
		hit := densitySearch(t, cs, query, code.SearchOptions{Limit: 1}, 1)[0].Symbol
		if hit.Name != "NewManager" {
			t.Fatalf("split identifier ranked below a partial match: %q", hit.Name)
		}
	}
	hit := densitySearch(t, cs, "Load", code.SearchOptions{FilePath: "internal/", Limit: 1}, 1)[0].Symbol
	if hit.Name != "Load" {
		t.Fatalf("wrong filtered spelling: %q", hit.Name)
	}
}

func TestPackedNavigationPages(t *testing.T) {
	t.Setenv("AIDE_INDICIS_BUDGET_MB", "32")
	t.Setenv("AIDE_INDICIS_RESIDENCY", "budgeted")
	_, cs := packedFixture(t)
	defer cs.Close()
	first := densitySearch(t, cs, "BeforeChange", code.SearchOptions{}, 1)[0].Symbol
	pages := cs.nativeSearch().recent.pages
	if pages == nil || pages.used <= 0 || pages.used > pages.budget {
		t.Fatal("expected a small decoded page")
	}
	// A result must not expose an alias into the same or a later query.
	first.Name = "mutated"
	densitySearch(t, cs, "Stationary", code.SearchOptions{}, 1)
	again := densitySearch(t, cs, "BeforeChange", code.SearchOptions{}, 1)[0].Symbol
	if again.Name != "BeforeChange" || again.StartLine != 1 {
		t.Fatal("symbol page mutated by caller")
	}
	// The search reader is unchanged by line moves. The primary is new.
	densityPublish(t, cs, packedBatch("BeforeChange", 37))
	updated := densitySearch(t, cs, "BeforeChange", code.SearchOptions{}, 1)[0].Symbol
	if updated.StartLine != 37 || updated.ID != again.ID {
		t.Fatal("stale symbol after a primary-only update")
	}
	tiny := &symbolPageCache{budget: 1}
	if rows, err := tiny.get(cs.pages(), "file.go"); err != nil || len(rows) != 2 || tiny.used != 0 {
		t.Fatalf("oversized page should still resolve without being cached: %v", err)
	}
	t.Setenv("AIDE_INDICIS_RESIDENCY", "lazy")
	if newSymbolPageCache() != nil {
		t.Fatal("lazy reader should not retain decoded pages")
	}
}
