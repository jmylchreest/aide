package main

import (
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/jmylchreest/aide/aide/pkg/findings"
	"github.com/jmylchreest/aide/aide/pkg/store"
)

func TestReviewLifecycle(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join("src", "client.go")
	if err := os.Mkdir(filepath.Join(root, "src"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, file), []byte("package client\n"), 0600); err != nil {
		t.Fatal(err)
	}
	fs, err := store.NewFindingsStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer fs.Close()
	in := FindingsReportInput{File: "./src/client.go", Line: 1, Title: "Missing timeout", Evidence: "Unbounded request", Decision: "http-deadline"}
	for _, change := range []func(*FindingsReportInput){
		func(i *FindingsReportInput) { i.File = "../client.go" },
		func(i *FindingsReportInput) { i.File = "." },
		func(i *FindingsReportInput) { i.File = "missing.go" },
		func(i *FindingsReportInput) { i.Line = 0 },
		func(i *FindingsReportInput) { i.Evidence = " " },
		func(i *FindingsReportInput) { i.Title = "bad\nline" },
		func(i *FindingsReportInput) { i.Severity = "high" },
	} {
		bad := in
		change(&bad)
		if _, err := reportReview(fs, root, "cli", bad); err == nil {
			t.Errorf("accepted %#v", bad)
		}
	}
	scan := &findings.Finding{Analyzer: "todos", FilePath: file, Title: "scanner"}
	if err := fs.AddFinding(scan); err != nil {
		t.Fatal(err)
	}
	if err := resolveReview(fs, scan.ID); err == nil {
		t.Fatal("removed scanner issue")
	}
	var group sync.WaitGroup
	for range 6 {
		group.Go(func() {
			if _, err := reportReview(fs, root, "cli", in); err != nil {
				t.Error(err)
			}
		})
	}
	group.Wait()
	if err := fs.ReplaceFindingsForAnalyzer("todos", nil); err != nil {
		t.Fatal(err)
	}
	list, err := fs.ListFindings(findings.SearchOptions{})
	if err != nil || len(list) != 1 {
		t.Fatalf("after scan %v %v", list, err)
	}
	f := list[0]
	if f.ID == "" || f.FilePath != file || f.Severity != "warning" || f.Metadata["decision"] != "http-deadline" || f.Category != "cli" {
		t.Fatal(f)
	}
	// Absolute MCP file filters are converted to native checkout-relative paths.
	filtered, err := fs.ListFindings(findings.SearchOptions{FilePath: file})
	if err != nil || len(filtered) != 1 || filtered[0].ID != f.ID {
		t.Fatalf("filter by %q: %v %v", file, filtered, err)
	}
	if err := resolveReview(fs, f.ID); err != nil {
		t.Fatal(err)
	}
	hits, err := fs.SearchFindings("Unbounded", findings.SearchOptions{})
	if err != nil || len(hits) != 0 {
		t.Fatalf("still indexed: %v %v", hits, err)
	}
	again, err := reportReview(fs, root, "cli", in)
	if err != nil || again.ID == f.ID || again.Accepted {
		t.Fatal(again, err)
	}
}
