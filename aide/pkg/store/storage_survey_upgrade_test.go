//go:build indicis_backend

package store

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/jmylchreest/aide/aide/pkg/survey"
	bolt "go.etcd.io/bbolt"
)

// Early builds selected Indicis for survey search but retained the rows in
// Bolt. Both the primary and the query API must survive this second switch.
func TestUpgradeSearchOnlySurvey(t *testing.T) {
	for _, automatic := range []bool{false, true} {
		label := "manual"
		if automatic {
			label = "automatic"
		}
		t.Run(label, func(t *testing.T) {
			root, db, checkout := migrationProject(t)
			dir := filepath.Join(checkout, "survey")
			must := func(err error) { t.Helper(); checkSurveyError(t, err) }
			open := func() *SurveyStoreImpl { t.Helper(); s, err := NewSurveyStore(dir); must(err); return s }
			old := open()
			row := &survey.Entry{ID: "original", Analyzer: survey.AnalyzerTopology, Kind: survey.KindModule, Title: "Authentic", FilePath: "app"}
			must(old.AddEntry(row))
			must(old.Close())
			must(writeProfile(dir, storageProfile{Domain: "survey", Version: 1, Backend: "indicis", Schema: 1}))
			old = open()
			if old.db == nil || filepath.Base(old.searchPath) != "search.indicis-v1" {
				t.Fatal("implicitly switched the old search-only owner")
			}
			row.Metadata = map[string]string{"run_commit": "revision", "identity": "stable"}
			must(old.AddEntry(row))
			data, err := old.idx.Lookup([]string{row.ID})
			must(err)
			if len(data) != 1 || len(data[0]) != 32 {
				t.Fatal("legacy search expected a digest")
			}
			must(old.Close())
			plan, err := PlanStorage(db, root, []string{"survey"}, false)
			must(err)
			if len(plan) != 1 || plan[0].Current != "bolt-indicis" || plan[0].Target != "indicis" || plan[0].Action != "move records" {
				t.Fatalf("wrong plan %+v", plan)
			}
			if automatic {
				autoMigrateForTest(true)
			} else {
				_, err = MigrateStorage(t.Context(), db, root, []string{"survey"}, false)
				must(err)
			}
			after := open()
			if after.db != nil || after.searchPath != filepath.Join(dir, "search.indicis-v2") {
				t.Fatal("failed to select combined store")
			}
			checkRetiredSurveyFiles(t, dir)
			if _, e := os.Stat(plan[0].Path); !os.IsNotExist(e) {
				t.Fatalf("obsolete digest index remains: %v", e)
			}
			hits, err := after.SearchEntries("Authentic", survey.SearchOptions{})
			must(err)
			if len(hits) != 1 || hits[0].Entry.Metadata["identity"] != "stable" {
				t.Fatalf("lost metadata %+v", hits)
			}
			must(after.Close())
			_, err = MigrateStorage(t.Context(), db, root, []string{"survey"}, true)
			must(err)
			restored := open()
			defer restored.Close()
			if restored.db == nil || restored.backend != "bleve" {
				t.Fatal("rollback failed to pin legacy layout")
			}
			checkSurveyGroup(t, restored, row.Analyzer, row.FilePath, row.ID)
		})
	}
}

func TestSurveyUnknownDataPreventsRemoval(t *testing.T) {
	for _, bucket := range []string{"extension", string(BucketSurveyMeta)} {
		t.Run(bucket, func(t *testing.T) {
			root, db, checkout := migrationProject(t)
			dir := filepath.Join(checkout, "survey")
			s, err := NewSurveyStore(dir)
			checkSurveyError(t, err)
			checkSurveyError(t, s.db.Update(func(tx *bolt.Tx) error {
				b, e := tx.CreateBucketIfNotExists([]byte(bucket))
				if e != nil {
					return e
				}
				return b.Put([]byte("item"), []byte("retain"))
			}))
			checkSurveyError(t, s.Close())
			if _, err := MigrateStorage(t.Context(), db, root, []string{"survey"}, false); err == nil {
				t.Fatal("migrated unrecognized source")
			}
			s, err = NewSurveyStore(dir)
			checkSurveyError(t, err)
			defer s.Close()
			checkSurveyError(t, s.db.View(func(tx *bolt.Tx) error {
				if string(tx.Bucket([]byte(bucket)).Get([]byte("item"))) != "retain" {
					t.Fatal("lost unrelated data")
				}
				return nil
			}))
		})
	}
}

// Simulate a crash between profile publication and cleanup. A different
// source must be retained even if counts and IDs happen to match.
func TestSurveyRecoveryComparesTransferBeforeDelete(t *testing.T) {
	for _, different := range []bool{false, true} {
		name := "identical"
		if different {
			name = "different"
		}
		t.Run(name, func(t *testing.T) {
			root, db, checkout := migrationProject(t)
			dir := filepath.Join(checkout, "survey")
			must := func(err error) { t.Helper(); checkSurveyError(t, err) }
			src, err := NewSurveyStore(dir)
			must(err)
			row := &survey.Entry{ID: "one", Title: "same", Analyzer: survey.AnalyzerChurn, Kind: survey.KindChurn}
			must(src.AddEntry(row))
			must(src.Close())
			image, err := os.ReadFile(filepath.Join(dir, "survey.db"))
			must(err)
			_, err = MigrateStorage(t.Context(), db, root, []string{"survey"}, false)
			must(err)
			if different {
				owner, err := NewSurveyStore(dir)
				must(err)
				row.Metadata = map[string]string{"evidence": "added later"}
				must(owner.AddEntry(row))
				must(owner.Close())
			}
			transfer := filepath.Join(dir, surveyRecords.transferDir())
			must(os.Mkdir(transfer, 0700))
			must(os.WriteFile(filepath.Join(transfer, "survey.db"), image, 0600))
			owner, err := NewSurveyStore(dir)
			must(err)
			defer owner.Close()
			got, err := owner.GetEntry(row.ID)
			must(err)
			if (got.Metadata["evidence"] != "") != different {
				t.Fatal("recovery replaced live rows")
			}
			backups, err := filepath.Glob(filepath.Join(dir, ".aide-retired-*", "survey.db"))
			must(err)
			if (len(backups) > 0) != different {
				t.Fatalf("unexpected backups: %v", backups)
			}
		})
	}
}
