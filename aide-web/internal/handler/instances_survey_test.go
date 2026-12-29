package handler

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/jmylchreest/aide/aide-web/internal/instance"
	"github.com/jmylchreest/aide/aide/pkg/checkout"
	"github.com/jmylchreest/aide/aide/pkg/config"
	"github.com/jmylchreest/aide/aide/pkg/store"
	"github.com/jmylchreest/aide/aide/pkg/survey"
)

func idleSurveyFixture(t *testing.T) (*instance.Instance, string, string) {
	t.Helper()
	old := config.Get()
	config.Set(&config.Config{})
	t.Cleanup(func() { config.Set(old) })
	root := t.TempDir()
	db := filepath.Join(root, ".aide", "memory", "memory.db")
	inst := instance.NewInstance(root, "project", "", db, "")
	inst.SetIdle()
	return inst, db, root
}

func writeSurveyChildren(t *testing.T, dir, label string) {
	t.Helper()
	owner, err := store.NewSurveyStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := owner.Close(); err != nil {
			t.Error(err)
		}
	}()
	for _, kind := range []string{survey.KindSubproject, survey.KindModule} {
		if err := owner.AddEntry(&survey.Entry{ID: kind, Name: label, Title: label, Kind: kind, Analyzer: survey.AnalyzerTopology, FilePath: "nested", Metadata: map[string]string{"evidence": "VCS", "has_aide_store": "true"}}); err != nil {
			t.Fatal(err)
		}
	}
}

func checkSurveyChild(t *testing.T, inst *instance.Instance, label string) {
	t.Helper()
	got := instanceSubprojects(inst)
	want := SubprojectInfo{Name: label, Path: "nested", Evidence: "VCS", HasStore: true}
	if len(got) != 1 || got[0] != want {
		t.Fatalf("expected subproject %+v, got %+v", want, got)
	}
}

func TestIdleSurveyCheckoutSelection(t *testing.T) {
	inst, db, root := idleSurveyFixture(t)
	writeSurveyChildren(t, filepath.Join(filepath.Dir(db), "survey"), "legacy")
	checkSurveyChild(t, inst, "legacy")
	if _, err := checkout.Lookup(root, root); !os.IsNotExist(err) {
		t.Fatalf("observer registered checkout: %v", err)
	}
	if got := idleSurveyDir(db, t.TempDir()); got != "" {
		t.Fatalf("foreign checkout selected %q", got)
	}
	c, err := store.CheckoutInfo(db, root)
	if err != nil {
		t.Fatal(err)
	}
	if err = store.RegisterCheckout(db, c); err != nil {
		t.Fatal(err)
	}
	if got := instanceSubprojects(inst); len(got) != 0 {
		t.Fatalf("missing checkout survey borrowed legacy entries: %+v", got)
	}
	dir := filepath.Join(store.CheckoutDir(db, c), "survey")
	writeSurveyChildren(t, dir, "checkout")
	checkSurveyChild(t, inst, "checkout")
	// Without a reciprocal worktree registration, Git's upward discovery
	// would silently treat a nested folder as its parent's checkout.
	nested := filepath.Join(root, "unregistered")
	if err = os.Mkdir(nested, 0700); err != nil {
		t.Fatal(err)
	}
	if got := idleSurveyDir(db, nested); got != "" {
		t.Fatalf("unregistered directory selected the parent survey: %s", got)
	}
	if err = os.WriteFile(filepath.Join(dir, "survey.storage.json"), []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	if got := instanceSubprojects(inst); len(got) != 0 {
		t.Fatalf("invalid profile returned stale entries: %+v", got)
	}
}
