package main

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jmylchreest/aide/aide/pkg/config"
	"github.com/jmylchreest/aide/aide/pkg/store"
)

func TestStorageReadOnlyEntryPoint(t *testing.T) {
	_, root := newConfigProject(t)
	if err := os.Mkdir(filepath.Join(root, ".aide"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("AIDE_PROJECT_ROOT", "")
	t.Setenv("AIDE_STORAGE_AUTO_MIGRATE", "1")
	old := os.Args
	defer func() { os.Args = old }()
	for _, args := range [][]string{
		{"status"}, {"migrate"}, {"migrate", "--plan"}, {"rollback"}, {"rollback", "--plan"},
	} {
		os.Args = append([]string{"aide", "--project-root", root, "--store=self", "storage"}, args...)
		os.Args = append(os.Args, "--domain=memory", "--json")
		out := captureStdout(t, main)
		var rows []store.StoragePlan
		if err := json.Unmarshal([]byte(out), &rows); err != nil || len(rows) != 1 || rows[0].Domain != "memory" {
			t.Fatalf("%v: %q (%v)", args, out, err)
		}
		if entries, err := os.ReadDir(filepath.Join(root, ".aide")); err != nil || len(entries) != 0 {
			t.Fatalf("%v changed the project: %v %v", args, entries, err)
		}
	}
}

func TestStorageOptions(t *testing.T) {
	_, root := newConfigProject(t)
	t.Setenv("AIDE_PROJECT_ROOT", "")
	a := anchorInfo{Root: root, HasMarker: true}
	for _, args := range [][]string{
		{"remove"}, {"status", "--apply"}, {"migrate", "--apply", "--plan"},
		{"migrate", "--domain=unknown"}, {"rollback", "--domain="},
		{"rollback", "--domain=memory", "--domain=all"}, {"migrate", "--apply", "extra"},
		{"rollback", "--apply", "--aply"},
	} {
		if err := cmdStorage(a, args, io.Discard); err == nil {
			t.Errorf("accepted %v", args)
		}
	}
	for _, args := range [][]string{nil, {"help"}, {"migrate", "--help", "--apply"}} {
		var out bytes.Buffer
		if err := cmdStorage(a, args, &out); err != nil || !strings.Contains(out.String(), "storage rollback") {
			t.Errorf("%v: %q %v", args, out.String(), err)
		}
	}
	if entries, err := os.ReadDir(root); err != nil || len(entries) != 0 {
		t.Fatalf("invalid options or help changed the project: %v %v", entries, err)
	}
}

func TestStorageRefusesFallback(t *testing.T) {
	_, root := newConfigProject(t)
	t.Setenv("AIDE_PROJECT_ROOT", filepath.Join(root, "missing"))
	for _, action := range []string{"migrate", "rollback"} {
		err := cmdStorage(anchorInfo{Root: root, Source: "walk", HasMarker: true}, []string{action, "--apply"}, io.Discard)
		if err == nil || !strings.Contains(err.Error(), "project root") {
			t.Fatalf("accepted fallback for %s: %v", action, err)
		}
	}
	t.Setenv("AIDE_PROJECT_ROOT", "")
	t.Setenv("AIDE_FORCE_INIT", "0")
	if err := cmdStorage(anchorInfo{Root: root}, []string{"migrate", "--apply"}, io.Discard); err == nil || !strings.Contains(err.Error(), "marker") {
		t.Fatalf("accepted unmarked project: %v", err)
	}
	if entries, err := os.ReadDir(root); err != nil || len(entries) != 0 {
		t.Fatalf("fallback project changed: %v %v", entries, err)
	}
}

func TestStorageDaemon(t *testing.T) {
	isolateHome(t)
	t.Setenv("AIDE_PROJECT_ROOT", "")
	db := startDaemonForTest(t)
	a := anchorInfo{Root: store.ProjectRootFromDB(db), HasMarker: true}
	for _, action := range []string{"migrate", "rollback"} {
		var out bytes.Buffer
		if err := cmdStorage(a, []string{action, "--plan", "--domain", "memory"}, &out); err != nil || !strings.Contains(out.String(), "Preview") {
			t.Fatalf("read-only %s: %q %v", action, out.String(), err)
		}
		err := cmdStorage(a, []string{action, "--apply", "--domain", "memory"}, io.Discard)
		if err == nil || !strings.Contains(err.Error(), "daemon") {
			t.Fatalf("%s with active daemon: %v", action, err)
		}
	}
}

func TestStorageStatusResolvesSearchProfiles(t *testing.T) {
	db, root := newConfigProject(t)
	defer config.Set(config.Get())
	config.Set(&config.Config{})
	dir, err := analysisDir(db, root)
	if err != nil {
		t.Fatal(err)
	}
	paths := map[string]string{
		"memory":   filepath.Dir(db),
		"findings": filepath.Join(dir, "findings"),
		"survey":   filepath.Join(dir, "survey"),
	}
	for domain, folder := range paths {
		profile := `{"domain":"` + domain + `","backend":"indicis","version":1,"schema":1}`
		doctorWrite(t, filepath.Join(folder, domain+".storage.json"), profile)
		searchPath := store.DomainSearchPath(folder, domain)
		if !filepath.IsAbs(searchPath) {
			t.Fatalf("no active search for %s: %q", domain, searchPath)
		}
		doctorWrite(t, filepath.Join(searchPath, "block"), "chosen")
		doctorWrite(t, filepath.Join(folder, "search.bleve", "block"), "other")
	}
	legacy := filepath.Join(paths["findings"], "findings.db")
	doctorWrite(t, legacy, "retained")
	got := getStoreStatus(db)
	if slices.Contains(storeCompactPaths(db), legacy) || got.Paths["findings.bleve"] != "" {
		t.Fatalf("selected retained findings or duplicated active search: %+v", got)
	}
	for domain, folder := range paths {
		key := domain + ".bleve"
		if domain == "findings" {
			key = "findings.db"
		}
		if got.Paths[key] != store.DomainSearchPath(folder, domain) || got.Sizes[key] != 6 {
			t.Errorf("unexpected %s search status: %+v", domain, got)
		}
	}
}

func TestStorageSurveyPathsAndMaintenance(t *testing.T) {
	db, root := newConfigProject(t)
	defer config.Set(config.Get())
	config.Set(&config.Config{})
	dir, err := analysisDir(db, root)
	if err != nil {
		t.Fatal(err)
	}
	dir = filepath.Join(dir, "survey")
	bolt := filepath.Join(dir, "survey.db")
	profile := filepath.Join(dir, "survey.storage.json")
	v1 := filepath.Join(dir, "search.indicis-v1")
	v2 := filepath.Join(dir, "search.indicis-v2")
	doctorWrite(t, bolt, "old")
	doctorWrite(t, filepath.Join(v1, "block"), "search")
	doctorWrite(t, filepath.Join(v2, "block"), "combined")
	doctorWrite(t, profile, `{"version":1,"domain":"survey","backend":"indicis","schema":1}`)
	if got := getStoreStatus(db); got.Paths["survey.db"] != bolt || got.Sizes["survey.db"] != 3 || got.Paths["survey.bleve"] != v1 || got.Sizes["survey.bleve"] != 6 || !slices.Contains(storeCompactPaths(db), bolt) {
		t.Fatalf("search-only survey: %+v", got)
	}
	doctorWrite(t, profile, `{"version":1,"domain":"survey","backend":"indicis","schema":2}`)
	if got := getStoreStatus(db); got.Paths["survey.db"] != v2 || got.Sizes["survey.db"] != 8 || got.Paths["survey.bleve"] != "" || slices.Contains(storeCompactPaths(db), bolt) {
		t.Fatalf("combined survey: %+v", got)
	}
	doctorWrite(t, profile, `{"version":1,"domain":"survey","backend":"indicis","schema":42}`)
	if got := getStoreStatus(db); got.Paths["survey.db"] != "" || got.Paths["survey.bleve"] != "" || slices.Contains(storeCompactPaths(db), bolt) {
		t.Fatalf("unknown survey fell back to retired data: %+v", got)
	}
}
