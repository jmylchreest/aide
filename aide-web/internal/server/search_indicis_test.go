//go:build indicis_backend

package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jmylchreest/aide/aide-web/internal/handler"
	"github.com/jmylchreest/aide/aide-web/internal/instance"
	"github.com/jmylchreest/aide/aide/pkg/code"
	"github.com/jmylchreest/aide/aide/pkg/config"
	"github.com/jmylchreest/aide/aide/pkg/findings"
	"github.com/jmylchreest/aide/aide/pkg/grpcapi"
	"github.com/jmylchreest/aide/aide/pkg/grpcapi/registry"
	"github.com/jmylchreest/aide/aide/pkg/memory"
	"github.com/jmylchreest/aide/aide/pkg/store"
	"github.com/jmylchreest/aide/aide/pkg/survey"
)

func TestMigratedSearch(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("AIDE_CODE_EXPERIMENTAL_BACKEND", "")
	t.Setenv("AIDE_CODE_EXPERIMENTAL_COMPACT_REFS", "")
	t.Setenv("AIDE_STORAGE_AUTO_MIGRATE", "")
	previous := config.Get()
	defer config.Set(previous)
	config.Set(&config.Config{})
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	root := filepath.Join(home, "sample")
	db := filepath.Join(root, ".aide", "memory", "memory.db")
	must(os.MkdirAll(filepath.Dir(db), 0700))
	checkout, err := store.CheckoutInfo(db, root)
	must(err)
	must(store.RegisterCheckout(db, checkout))
	dir := store.CheckoutDir(db, checkout)
	var a *store.CombinedStore
	var f *store.FindingsStoreImpl
	var s *store.SurveyStoreImpl
	var c *store.CodeStore
	open := func() {
		t.Helper()
		a, err = store.NewCombinedStore(db)
		must(err)
		f, err = store.NewFindingsStore(filepath.Join(dir, "findings"))
		must(err)
		s, err = store.NewSurveyStore(filepath.Join(dir, "survey"))
		must(err)
		c, err = store.CheckoutCode(dir).Open()
		must(err)
	}
	closeAll := func() { must(c.Close()); must(s.Close()); must(f.Close()); must(a.Close()) }
	open()
	must(a.AddMemory(&memory.Memory{Content: "Orchard memory", Category: memory.CategoryLearning}))
	for _, name := range []string{"Apricot", "Orchard"} {
		must(s.AddEntry(&survey.Entry{Title: name, Name: name, Kind: "module", Analyzer: "modules", FilePath: "demo.go"}))
		must(f.AddFinding(&findings.Finding{Analyzer: "review", Title: name, Severity: "high", FilePath: "demo.go"}))
	}
	must(c.IndexFiles([]code.FileBatch{{Path: "demo.go", Symbols: []*code.Symbol{{Name: "Orchard", Kind: "function", StartLine: 3}}}}))
	closeAll()
	_, err = store.MigrateStorage(t.Context(), db, root, nil, false)
	must(err)
	open()
	defer closeAll()
	sock := grpcapi.SocketPathFromDB(db)
	daemon := grpcapi.NewServer(a, db, sock, nil)
	must(daemon.EnableCheckouts(root, nil))
	daemon.SetSurveyStore(s)
	daemon.SetFindingsStore(f)
	daemon.SetCodeStore(c)
	done := make(chan error, 1)
	go func() { done <- daemon.Start() }()
	defer func() { daemon.Stop(); must(<-done) }()
	deadline := time.Now().Add(10 * time.Second)
	for {
		if _, err = os.Stat(sock); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("waiting for daemon: %v", err)
		}
		time.Sleep(10 * time.Millisecond)
	}
	must(registry.Register(root, sock, db))
	mgr, err := instance.NewManager()
	must(err)
	defer mgr.Close()
	for len(mgr.ConnectedInstances()) != 1 {
		if time.Now().After(deadline) {
			t.Fatal("Web did not connect to the migrated checkout")
		}
		time.Sleep(10 * time.Millisecond)
	}
	web, err := New(mgr, false)
	must(err)
	read := func(path string, out any) {
		t.Helper()
		w := httptest.NewRecorder()
		web.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		if w.Code != 200 {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body.String())
		}
		must(json.Unmarshal(w.Body.Bytes(), out))
	}
	slug := mgr.ConnectedInstances()[0].Slug()
	api := "/api/instances/" + slug
	var status handler.DetailedStatusOutput
	read(api+"/status/detailed", &status.Body)
	if len(status.Body.Stores) != 6 {
		t.Fatalf("combined stores were counted incorrectly: %+v", status.Body.Stores)
	}
	for _, row := range status.Body.Stores {
		if strings.HasSuffix(row.Name, ".bleve") || !strings.HasPrefix(filepath.ToSlash(row.Path), ".aide/memory/") {
			t.Fatalf("wrong store label or path: %+v", row)
		}
	}
	var codeHits struct{ Symbols []struct{ Name string } }
	read("/instances/"+slug+"/code/search.json?q=Orchard", &codeHits)
	if len(codeHits.Symbols) != 1 || codeHits.Symbols[0].Name != "Orchard" {
		t.Fatalf("code: %+v", codeHits)
	}
	read("/instances/"+slug+"/code/search.json?q=Orchard&kind=class", &codeHits)
	if len(codeHits.Symbols) != 0 {
		t.Fatalf("code query ignored kind: %+v", codeHits)
	}
	var hits handler.SearchOutput
	read("/api/search?q=Orchard", &hits.Body)
	if hits.Body.Connected != 1 || len(hits.Body.Unavailable) != 0 {
		t.Fatalf("unexpected partial results: %+v", hits.Body)
	}
	found := map[string]bool{}
	for _, hit := range hits.Body.Results {
		found[hit.Type] = true
		link, err := url.Parse(hit.Link)
		must(err)
		if !strings.HasPrefix(link.Path, "/instances/"+slug+"/") {
			t.Fatalf("ambiguous link: %s", hit.Link)
		}
		id := link.Query().Get("q")
		switch hit.Type {
		case "survey":
			if link.Query().Get("view") != "list" {
				t.Fatalf("survey link opens overview: %s", link)
			}
			var rows handler.ListSurveyOutput
			read(api+"/survey?limit=1&id="+id, &rows.Body)
			if len(rows.Body.Entries) != 1 || rows.Body.Entries[0].Name != "Orchard" {
				t.Fatalf("survey: %+v", rows)
			}
			read(api+"/survey?kind=subproject&id="+id, &rows.Body)
			if len(rows.Body.Entries) != 0 {
				t.Fatal("survey ID bypassed kind filter")
			}
		case "finding":
			var rows handler.ListFindingsOutput
			read(api+"/findings?limit=1&id="+id, &rows.Body)
			if len(rows.Body.Findings) != 1 || rows.Body.Findings[0].Title != "Orchard" {
				t.Fatalf("findings: %+v", rows)
			}
			_, err = f.AcceptFindings([]string{id})
			must(err)
			read(api+"/findings?id="+id, &rows.Body)
			if len(rows.Body.Findings) != 0 {
				t.Fatal("finding ID bypassed accepted filter")
			}
			read(api+"/findings?include_accepted=true&id="+id, &rows.Body)
			if len(rows.Body.Findings) != 1 || !rows.Body.Findings[0].Accepted {
				t.Fatal("accepted finding was lost")
			}
		}
	}
	if !found["survey"] || !found["finding"] || !found["memory"] {
		t.Fatalf("global results: %+v", hits.Body.Results)
	}

	daemon.SetSurveyStore(nil)
	var partial handler.SearchOutput
	read("/api/search?q=Orchard", &partial.Body)
	if len(partial.Body.Unavailable) != 1 || partial.Body.Unavailable[0] != slug+" (survey)" || len(partial.Body.Results) == 0 {
		t.Fatalf("missing warning or dropped other results: %+v", partial.Body)
	}
}
