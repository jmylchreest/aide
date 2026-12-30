package store

import (
	"testing"

	"github.com/jmylchreest/aide/aide/pkg/findings"
	"github.com/jmylchreest/aide/aide/pkg/survey"
)

func TestStructuredPathFilters(t *testing.T) {
	for _, backend := range []string{"bleve", "indicis"} {
		t.Run(backend, func(t *testing.T) {
			if backend == "indicis" && !hasIndicis {
				t.Skip("requires indicis_backend")
			}
			dir := func(layout recordLayout) string {
				t.Helper()
				d := t.TempDir()
				if backend == "indicis" {
					if err := layout.migrate(t.Context(), d, backend); err != nil {
						t.Fatal(err)
					}
				}
				return d
			}
			f, err := NewFindingsStore(dir(findingRecords))
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			s, err := NewSurveyStore(dir(surveyRecords))
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			// Keep a regexp lookalike, a different case and an accepted finding
			// ahead of the desired row. The path option is a literal substring.
			for id, path := range map[string]string{
				"a": "pkg/aa1.go", "b": "pkg/A+[1].go", "c": "other/a+[1].go", "d": "pkg/a+[1].go",
			} {
				if err := f.AddFinding(&findings.Finding{ID: id, Title: "Router", FilePath: path, Analyzer: "check", Accepted: id == "c"}); err != nil {
					t.Fatal(err)
				}
				kind := "package"
				if id == "c" {
					kind = "test"
				}
				if err := s.AddEntry(&survey.Entry{ID: id, Title: "Router", Name: "router", Kind: kind, FilePath: path, Analyzer: "check"}); err != nil {
					t.Fatal(err)
				}
			}
			fo := findings.SearchOptions{FilePath: "a+[1].go", Analyzer: "check", Limit: 1}
			if hits, err := f.SearchFindings("router", fo); err != nil || len(hits) != 1 || hits[0].Finding.ID != "d" {
				t.Fatalf("findings search: %v, %v", hits, err)
			}
			if rows, err := f.ListFindings(fo); err != nil || len(rows) != 1 || rows[0].ID != "d" {
				t.Fatalf("findings list: %v, %v", rows, err)
			}
			fo.IncludeAccepted = true
			if stats, err := f.Stats(fo); err != nil || stats.Total != 2 {
				t.Fatalf("findings stats: %v, %v", stats, err)
			}
			so := survey.SearchOptions{FilePath: fo.FilePath, Kind: "package", Limit: 1}
			if hits, err := s.SearchEntries("router", so); err != nil || len(hits) != 1 || hits[0].Entry.ID != "d" {
				t.Fatalf("survey search: %v, %v", hits, err)
			}
			if rows, err := s.ListEntries(so); err != nil || len(rows) != 1 || rows[0].ID != "d" {
				t.Fatalf("survey list: %v, %v", rows, err)
			}
			so.Kind = ""
			if stats, err := s.Stats(so); err != nil || stats.Total != 2 {
				t.Fatalf("survey stats: %v, %v", stats, err)
			}
		})
	}
}
