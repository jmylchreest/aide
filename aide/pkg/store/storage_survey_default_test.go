//go:build !indicis_backend

package store

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/jmylchreest/aide/aide/pkg/survey"
)

func TestUntaggedBuildRefusesIndicisSurveyPrimary(t *testing.T) {
	root := t.TempDir()
	db := filepath.Join(root, ".aide", "memory", "memory.db")
	checkout, err := CheckoutInfo(db, root)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(CheckoutDir(db, checkout), "survey")
	// Even if a stale Bolt file has been restored at the legacy path, it
	// cannot supersede a profile pointing at authoritative Indicis rows.
	old, err := NewSurveyStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err = old.AddEntry(&survey.Entry{ID: "stale", Analyzer: survey.AnalyzerTopology, Kind: survey.KindSubproject, Title: "snapshot"}); err != nil {
		t.Fatal(err)
	}
	if err = old.Close(); err != nil {
		t.Fatal(err)
	}
	p := storageProfile{Domain: "survey", Backend: "indicis", Version: 1, Schema: 2}
	if err = writeProfile(dir, p); err != nil {
		t.Fatal(err)
	}
	if err = os.Mkdir(filepath.Join(dir, "search.indicis-v2"), 0700); err != nil {
		t.Fatal(err)
	}
	if s, err := NewSurveyStore(dir); err == nil {
		s.Close()
		t.Fatal("opened stale Bolt survey")
	}
	if rows, err := ReadSurveyEntriesRO(dir, "", 0); err == nil {
		t.Fatalf("returned stale observer results: %+v", rows)
	}
	if _, err = MigrateStorage(t.Context(), db, root, []string{"survey"}, true); err == nil {
		t.Fatal("rolled back without a native reader")
	}
	if after, err := readProfile(dir, "survey"); err != nil || after != p {
		t.Fatalf("profile changed: %+v %v", after, err)
	}
}
