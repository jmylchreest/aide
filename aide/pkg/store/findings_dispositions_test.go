package store

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/jmylchreest/aide/aide/pkg/checkout"
	"github.com/jmylchreest/aide/aide/pkg/findings"
)

func TestFindingDispositionSurvivesCacheRemoval(t *testing.T) {
	root := t.TempDir()
	st, err := NewBoltStore(filepath.Join(root, "memory.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	c := checkout.Info{ID: "checkout-one", Root: root}
	dir := filepath.Join(root, "cache")
	fs, err := NewCheckoutFindingsStore(dir, st, c)
	if err != nil {
		t.Fatal(err)
	}
	f := &findings.Finding{ID: "finding-1", Analyzer: "complexity", FilePath: "same.go", Title: "Too complex"}
	if err := fs.AddFinding(f); err != nil {
		t.Fatal(err)
	}
	if _, err := fs.AcceptFindings([]string{f.ID}); err != nil {
		t.Fatal(err)
	}
	fs.Close()
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	fs, err = NewCheckoutFindingsStore(dir, st, c)
	if err != nil {
		t.Fatal(err)
	}
	defer fs.Close()
	f.Accepted = false
	f.ID = "new-analysis-id"
	if err := fs.AddFinding(f); err != nil {
		t.Fatal(err)
	}
	actual, err := fs.GetFinding(f.ID)
	if err != nil || !actual.Accepted {
		t.Fatalf("disposition lost: %+v %v", actual, err)
	}
	other, err := NewCheckoutFindingsStore(filepath.Join(root, "other"), st, checkout.Info{ID: "checkout-two"})
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	f.Accepted = false
	if err := other.AddFinding(f); err != nil {
		t.Fatal(err)
	}
	actual, _ = other.GetFinding(f.ID)
	if actual.Accepted {
		t.Fatal("acceptance leaked to another checkout")
	}
	// The bounded RPC append path uses AddFindings, including after a clear.
	if _, err := fs.ClearAnalyzer("complexity"); err != nil {
		t.Fatal(err)
	}
	f.ID = "batch-analysis-id"
	f.Accepted = false
	if err := fs.AddFindings([]*findings.Finding{f}); err != nil {
		t.Fatal(err)
	}
	actual, err = fs.GetFinding(f.ID)
	if err != nil || !actual.Accepted {
		t.Fatalf("batch lost disposition: %+v %v", actual, err)
	}
}

func TestPruneObsoleteFindings(t *testing.T) {
	root := t.TempDir()
	for path, content := range map[string]string{".aideignore": "docs/.preview/\n", "docs/.preview/app.js": "generated", "docs/preview/app.js": "source"} {
		full := filepath.Join(root, path)
		if err := os.MkdirAll(filepath.Dir(full), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	st, err := NewFindingsStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	for _, p := range []string{"docs/.preview/app.js", "docs/preview/app.js", "deleted.go", "accepted.go", "<project>"} {
		if err := st.AddFinding(&findings.Finding{FilePath: p, Analyzer: "security", Title: "test", Accepted: p == "accepted.go"}); err != nil {
			t.Fatal(err)
		}
	}
	if n, err := st.PruneObsolete(root); err != nil || n != 2 {
		t.Fatalf("removed %d: %v", n, err)
	}
	rows, err := st.ListFindings(findings.SearchOptions{IncludeAccepted: true})
	if err != nil || len(rows) != 3 {
		t.Fatalf("remaining: %v %v", rows, err)
	}
	for _, r := range rows {
		if r.FilePath != "docs/preview/app.js" && r.FilePath != "accepted.go" && r.FilePath != "<project>" {
			t.Fatal(r.FilePath)
		}
	}
}

func TestReviewSurvivesPruningAndReopensAfterResolution(t *testing.T) {
	root := t.TempDir()
	st, err := NewBoltStore(filepath.Join(root, "memory.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	fs, err := NewCheckoutFindingsStore(filepath.Join(root, "cache"), st, checkout.Info{ID: "one", Root: root})
	if err != nil {
		t.Fatal(err)
	}
	defer fs.Close()
	report := func() *findings.Finding {
		f := &findings.Finding{Analyzer: findings.AnalyzerReview, FilePath: "renamed.go", Line: 1, Title: "Missing timeout", Detail: "Request hangs"}
		if err := fs.AddFinding(f); err != nil {
			t.Fatal(err)
		}
		return f
	}
	first := report()
	if count, err := fs.PruneObsolete(root); err != nil || count != 0 {
		t.Fatal(count, err)
	}
	if count, err := fs.AcceptFindings([]string{first.ID}); err != nil || count != 1 {
		t.Fatal(count, err)
	}
	if retry := report(); retry.ID != first.ID || !retry.Accepted {
		t.Fatal(retry)
	}
	if err := fs.DeleteFinding(first.ID); err != nil {
		t.Fatal(err)
	}
	if next := report(); next.ID == first.ID || next.Accepted {
		t.Fatal(next)
	}
}
