//go:build indicis_backend

package store

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jmylchreest/aide/aide/pkg/survey"
	indicis "github.com/jmylchreest/indicis/go"
	bolt "go.etcd.io/bbolt"
)

func checkSurveyError(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func checkSurveyGroup(t *testing.T, s *SurveyStoreImpl, analyzer, path string, want ...string) {
	t.Helper()
	rows, err := s.EntriesForAnalyzerAndFile(analyzer, path)
	checkSurveyError(t, err)
	var ids []string
	for _, row := range rows {
		if row.Analyzer != analyzer || row.FilePath != path {
			t.Fatalf("unexpected row in %s/%q: %+v", analyzer, path, row)
		}
		ids = append(ids, row.ID)
	}
	if !slices.Equal(ids, want) {
		t.Fatalf("%s/%q IDs: got %q, want %q", analyzer, path, ids, want)
	}
}

func checkRetiredSurveyFiles(t *testing.T, dir string) {
	t.Helper()
	guard, err := os.Lstat(filepath.Join(dir, "survey.db"))
	if err != nil || !guard.IsDir() {
		t.Fatalf("legacy path not guarded: %v %v", guard, err)
	}
	if _, err = os.Lstat(filepath.Join(dir, "search.bleve")); !os.IsNotExist(err) {
		t.Fatalf("inactive Bleve index retained: %v", err)
	}
	copies, err := filepath.Glob(filepath.Join(dir, ".aide-retired-*", "survey.db"))
	if err != nil || len(copies) != 0 {
		t.Fatalf("retained survey database snapshots: %q %v", copies, err)
	}
}

func TestSurveyPrimaryIncrementalRoundTrip(t *testing.T) {
	root, db, checkout := migrationProject(t)
	dir := filepath.Join(checkout, "survey")
	domains := []string{"survey"}
	const (
		ep      = survey.AnalyzerEntrypoints
		changed = "cmd/Server/main.go"
		sibling = "cmd/server/main.go"
		gone    = "nested/cmd/Server/main.go"
		future  = `{ "id":"future","analyzer":"modules","kind":"module","name":"shared","title":"Quartz","metadata":{"run_commit":"initial","community":"12"},"extension":{"count":9007199254740993} }`
	)
	entry := func(id, path, title string) *survey.Entry {
		return &survey.Entry{ID: id, Analyzer: ep, Kind: survey.KindEntrypoint, FilePath: path, Name: id, Title: title}
	}
	legacy, err := NewSurveyStore(dir)
	checkSurveyError(t, err)
	checkSurveyError(t, legacy.ReplaceEntriesForAnalyzer(ep, []*survey.Entry{
		entry("z", changed, "Quartz"), entry("a", changed, "Quartz"),
		entry("keep", sibling, "Quartz"), entry("drop", gone, "Quartz"),
	}))
	checkSurveyError(t, legacy.AddEntry(&survey.Entry{ID: "same-file", Analyzer: survey.AnalyzerChurn, Kind: survey.KindChurn, FilePath: changed, Title: "Quartz"}))
	checkSurveyError(t, legacy.AddEntry(&survey.Entry{ID: "future", Analyzer: survey.AnalyzerModules, Kind: survey.KindModule, Title: "Quartz"}))
	// A newer writer stores an extension beyond the fields known to this build.
	checkSurveyError(t, legacy.db.Update(func(tx *bolt.Tx) error {
		return tx.Bucket(BucketSurvey).Put([]byte("future"), []byte(future))
	}))
	checkSurveyError(t, legacy.Close())
	_, err = MigrateStorage(t.Context(), db, root, domains, false)
	checkSurveyError(t, err)

	path := SurveyDataPath(dir)
	if path != filepath.Join(dir, "search.indicis-v2") || DomainSearchPath(dir, "survey") != path {
		t.Fatalf("unexpected native survey layout: %q", path)
	}
	checkRetiredSurveyFiles(t, dir)
	// Inspect the actual Indicis payload before an owner could rebuild from Bolt.
	reader, err := indicis.Open(t.Context(), path, indicis.OpenOptions{ReadOnly: true})
	checkSurveyError(t, err)
	payload, _, err := reader.LookupBytes(t.Context(), []indicis.Key{{Namespace: "survey", ID: "future"}}, "data")
	reader.Close()
	if err != nil || len(payload) != 1 || string(payload[0].Value) != future {
		t.Fatalf("native payload mismatch: %+v %v", payload, err)
	}

	native, err := NewSurveyStore(dir)
	checkSurveyError(t, err)
	if native.db != nil {
		t.Fatal("native survey retained a live Bolt handle")
	}
	if _, err = MigrateStorage(t.Context(), db, root, domains, true); err == nil {
		t.Fatal("allowed rollback with active owner")
	}
	checkSurveyGroup(t, native, ep, changed, "a", "z")
	checkSurveyGroup(t, native, ep, gone, "drop")
	rows := []*survey.Entry{entry("a", changed, "Sapphire"), entry("new", changed, "Sapphire")}
	survey.StampRunCommit(rows, "next")
	// The incremental worker includes removed files in the batch even if
	// they produce no replacement rows. Unrelated exact groups must survive.
	checkSurveyError(t, native.ReplaceEntriesForFiles(ep, map[string]bool{changed: true, gone: true}, rows))

	verify := func(s *SurveyStoreImpl) {
		t.Helper()
		checkSurveyGroup(t, s, ep, changed, "a", "new")
		checkSurveyGroup(t, s, ep, sibling, "keep")
		checkSurveyGroup(t, s, ep, gone)
		checkSurveyGroup(t, s, survey.AnalyzerChurn, changed, "same-file")
		checkSurveyGroup(t, s, survey.AnalyzerModules, "", "future")
		for _, id := range []string{"drop", "z"} {
			if _, err := s.GetEntry(id); !errors.Is(err, ErrNotFound) {
				t.Fatalf("stale %q: %v", id, err)
			}
		}
		matches, err := s.SearchEntries("Sapphire", survey.SearchOptions{Analyzer: ep, FilePath: changed})
		if err != nil || len(matches) != 2 {
			t.Fatalf("new search hits: %+v %v", matches, err)
		}
		for _, hit := range matches {
			if hit.Entry.Metadata[survey.MetaRunCommit] != "next" {
				t.Fatalf("stale hit: %+v", hit.Entry)
			}
		}
		if hits, err := s.SearchEntries("Quartz", survey.SearchOptions{Analyzer: ep}); err != nil || len(hits) != 1 || hits[0].Entry.ID != "keep" {
			t.Fatalf("old search hits: %+v %v", hits, err)
		}
		stats, err := s.Stats(survey.SearchOptions{})
		if err != nil || stats.Total != 5 || stats.ByAnalyzer[ep] != 3 {
			t.Fatalf("survey counts: %+v %v", stats, err)
		}
	}
	verify(native)
	// An independent reader sees the latest publication while the daemon
	// owns the writer. It must also honor the kind filter before the limit.
	current, err := ReadSurveyEntriesRO(dir, survey.KindEntrypoint, 0)
	if err != nil || len(current) != 3 || current[0].ID != "a" || current[0].Title != "Sapphire" {
		t.Fatalf("observer saw stale rows: %+v %v", current, err)
	}
	churn, err := ReadSurveyEntriesRO(dir, survey.KindChurn, 1)
	if err != nil || len(churn) != 1 || churn[0].ID != "same-file" {
		t.Fatalf("observer filter: %+v %v", churn, err)
	}

	// A rejected final row must not commit the deletes or earlier valid edits.
	oversized := entry("oversized", changed, "Rejected")
	oversized.Metadata = map[string]string{"details": strings.Repeat("x", 1<<20)}
	err = native.ReplaceEntriesForFiles(ep, map[string]bool{changed: true, sibling: true}, []*survey.Entry{entry("a", changed, "Rejected"), oversized})
	if !errors.Is(err, indicis.ErrLimit) {
		t.Fatalf("oversized primary update: %v", err)
	}
	verify(native)
	checkSurveyError(t, native.Close())

	_, err = MigrateStorage(t.Context(), db, root, domains, true)
	checkSurveyError(t, err)
	restored, err := NewSurveyStore(dir)
	checkSurveyError(t, err)
	defer restored.Close()
	if restored.db == nil {
		t.Fatal("rollback did not select Bolt")
	}
	verify(restored)
	checkSurveyError(t, restored.db.View(func(tx *bolt.Tx) error {
		if raw := tx.Bucket(BucketSurvey).Get([]byte("future")); string(raw) != future {
			t.Fatalf("rollback changed unknown fields: %s", raw)
		}
		return nil
	}))
	// Verify the reconstructed secondary index is writable too.
	checkSurveyError(t, restored.ReplaceEntriesForFiles(ep, map[string]bool{changed: true}, nil))
	checkSurveyGroup(t, restored, ep, changed)
	checkSurveyGroup(t, restored, ep, sibling, "keep")
}

func TestSurveyPrimaryMissingBlocksRecoveryFromStaleBolt(t *testing.T) {
	root, db, checkout := migrationProject(t)
	dir := filepath.Join(checkout, "survey")
	write := func(title string) {
		t.Helper()
		s, err := NewSurveyStore(dir)
		checkSurveyError(t, err)
		checkSurveyError(t, s.AddEntry(&survey.Entry{ID: "one", Analyzer: survey.AnalyzerTopology, Kind: survey.KindSubproject, Title: title}))
		checkSurveyError(t, s.Close())
	}
	write("snapshot")
	autoMigrateForTest(true)
	write("current")
	checkRetiredSurveyFiles(t, dir)
	primary := SurveyDataPath(dir)
	if filepath.Base(primary) != "search.indicis-v2" {
		t.Fatalf("automatic migration picked %q", primary)
	}
	checkSurveyError(t, os.Rename(primary, primary+".saved"))
	if s, err := NewSurveyStore(dir); err == nil {
		s.Close()
		t.Fatal("missing primary was opened")
	}
	if _, err := ReadSurveyEntriesRO(dir, "", 0); err == nil {
		t.Fatal("observer accepted missing primary")
	}
	for _, rollback := range []bool{false, true} {
		if _, err := MigrateStorage(t.Context(), db, root, []string{"survey"}, rollback); err == nil {
			t.Fatalf("migration accepted missing primary, rollback=%t", rollback)
		}
	}
	if _, err := os.Lstat(primary); !os.IsNotExist(err) {
		t.Fatalf("missing primary was recreated: %v", err)
	}
	checkSurveyError(t, os.Rename(primary+".saved", primary))
	rows, err := ReadSurveyEntriesRO(dir, "", 0)
	if err != nil || len(rows) != 1 || rows[0].Title != "current" {
		t.Fatalf("recovered stale primary: %+v %v", rows, err)
	}
}

func TestSurveyPrimaryOversizedMigrationKeepsBolt(t *testing.T) {
	root, db, checkout := migrationProject(t)
	dir := filepath.Join(checkout, "survey")
	large := &survey.Entry{ID: "module", Analyzer: survey.AnalyzerModules, Kind: survey.KindModule, Title: "Large community", Metadata: map[string]string{"members": strings.Repeat("x", 1<<20)}}
	legacy, err := NewSurveyStore(dir)
	checkSurveyError(t, err)
	checkSurveyError(t, legacy.AddEntry(large))
	checkSurveyError(t, legacy.Close())
	_, err = MigrateStorage(t.Context(), db, root, []string{"survey"}, false)
	if !errors.Is(err, indicis.ErrLimit) {
		t.Fatalf("oversized survey migration: %v", err)
	}
	if p, e := readProfile(dir, "survey"); e != nil || p.Backend != "" {
		t.Fatalf("changed selection after rejected row: %+v %v", p, e)
	}
	if info, e := os.Stat(filepath.Join(dir, "search.bleve")); e != nil || !info.IsDir() {
		t.Fatalf("legacy search lost after failed verification: %v", e)
	}
	if _, e := os.Stat(filepath.Join(dir, "search.indicis-v2")); !os.IsNotExist(e) {
		t.Fatalf("published incomplete native store: %v", e)
	}
	rows, err := ReadSurveyEntriesRO(dir, survey.KindModule, 0)
	if err != nil || len(rows) != 1 || rows[0].ID != large.ID || rows[0].Metadata["members"] != large.Metadata["members"] {
		t.Fatalf("legacy source missing after failed migration: %v", err)
	}
}
