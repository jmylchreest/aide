package grpcapi

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	git "github.com/go-git/go-git/v5"
	"github.com/jmylchreest/aide/aide/pkg/checkout"
	"github.com/jmylchreest/aide/aide/pkg/code"
	"github.com/jmylchreest/aide/aide/pkg/findings"
	"github.com/jmylchreest/aide/aide/pkg/store"
	"github.com/jmylchreest/aide/aide/pkg/survey"
	"google.golang.org/grpc/metadata"
)

func TestClientRejectsUnavailableCheckout(t *testing.T) {
	if _, err := NewClientForCheckout(filepath.Join(t.TempDir(), "memory.db"), ""); err == nil || !strings.Contains(err.Error(), "caller checkout directory is unavailable") {
		t.Fatalf("missing caller context was not rejected: %v", err)
	}
}

func checkoutRoots(t *testing.T) (string, string) {
	t.Helper()
	root := t.TempDir()
	if _, err := git.PlainInit(root, false); err != nil {
		t.Fatal(err)
	}
	wt := t.TempDir()
	admin := filepath.Join(root, ".git", "worktrees", "older")
	if err := os.MkdirAll(admin, 0700); err != nil {
		t.Fatal(err)
	}
	for p, data := range map[string]string{filepath.Join(wt, ".git"): "gitdir: " + admin, filepath.Join(admin, "HEAD"): "ref: refs/heads/older\n", filepath.Join(admin, "commondir"): "../..", filepath.Join(admin, "gitdir"): filepath.Join(wt, ".git")} {
		if err := os.WriteFile(p, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	return root, wt
}

func TestCheckoutRouting(t *testing.T) {
	root, wt := checkoutRoots(t)
	writeGoFile(t, filepath.Join(root, "same.go"), "package p\nfunc MainOnly() {}\n")
	writeGoFile(t, filepath.Join(wt, "same.go"), "package p\nfunc OlderOnly() {}\n")
	svc := newCodeServiceFixture(t, root)
	if err := svc.server.EnableCheckouts(root, nil); err != nil {
		t.Fatal(err)
	}
	defer svc.server.closeCheckouts()
	contexts := []context.Context{metadata.NewIncomingContext(context.Background(), metadata.Pairs(checkoutRootKey, root)), metadata.NewIncomingContext(context.Background(), metadata.Pairs(checkoutRootKey, wt))}
	var wg sync.WaitGroup
	for _, ctx := range contexts {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := svc.Index(&CodeIndexRequest{Paths: []string{"."}}, &fakeIndexStream{ctx: ctx}); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	for i, ctx := range contexts {
		result, err := svc.Search(ctx, &CodeSearchRequest{Query: "Only", Limit: 10})
		if err != nil {
			t.Fatal(err)
		}
		want := []string{"MainOnly", "OlderOnly"}[i]
		if len(result.Symbols) != 1 || result.Symbols[0].Name != want {
			t.Fatalf("checkout %d: %+v", i, result.Symbols)
		}
	}
	foreign := metadata.NewIncomingContext(context.Background(), metadata.Pairs(checkoutRootKey, t.TempDir()))
	if _, err := svc.Search(foreign, &CodeSearchRequest{Query: "Only"}); err == nil {
		t.Fatal("foreign root accepted")
	}
	stale := filepath.Join(root, "former-worktree")
	for _, exists := range []bool{false, true} {
		if exists {
			if err := os.Mkdir(stale, 0700); err != nil {
				t.Fatal(err)
			}
		}
		ctx := metadata.NewIncomingContext(context.Background(), metadata.Pairs(checkoutRootKey, stale))
		if _, err := svc.Search(ctx, &CodeSearchRequest{Query: "Only"}); err == nil {
			t.Fatalf("stale checkout selected ancestor (exists: %v)", exists)
		}
	}
	// Legacy requests must address the main checkout, independently of daemon cwd.
	scoped, release, err := svc.server.checkoutFor(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	syms, err := scoped.GetCodeStore().SearchSymbols("MainOnly", code.SearchOptions{})
	if err != nil || len(syms) != 1 {
		t.Fatalf("legacy main routing: %v %v", syms, err)
	}
}

func TestStoredFindingsAvailableDuringCheckoutStartup(t *testing.T) {
	root, wt := checkoutRoots(t)
	srv := newCodeServiceFixture(t, root).server
	started := make(chan struct{})
	unblock := make(chan struct{})
	var calls atomic.Int32
	if err := srv.EnableCheckouts(root, func(*Server, checkout.Info) (func(), error) {
		if calls.Add(1) == 1 {
			close(started)
		}
		<-unblock
		return nil, nil
	}); err != nil {
		t.Fatal(err)
	}
	defer srv.closeCheckouts()
	defer close(unblock)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	scoped, release, err := srv.AcquireStoredFindingsCheckout(ctx, wt)
	if err != nil {
		t.Fatal(err)
	}
	err = scoped.GetFindingsStore().AddFinding(&findings.Finding{Analyzer: "test", Title: "persisted finding"})
	release()
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	routed := metadata.NewIncomingContext(ctx, metadata.Pairs(checkoutRootKey, wt))
	list, err := (&findingsServiceImpl{server: srv}).List(routed, &FindingListRequest{})
	if err != nil || len(list.GetFindings()) != 1 || list.Findings[0].Title != "persisted finding" {
		t.Fatalf("list during startup: %v, %v", list, err)
	}
	cancelled, stop := context.WithCancel(ctx)
	stop()
	if _, release, err := srv.AcquireCheckout(cancelled, wt); err == nil {
		release()
		t.Fatal("code checkout became available before reconciliation")
	} else if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if calls.Load() != 1 {
		t.Fatalf("started %d reconciliations", calls.Load())
	}
}

// A session can be the first reader after a daemon restart, with the previous
// survey already on disk.
func seedCheckoutSurvey(t *testing.T, srv *Server, root string) string {
	t.Helper()
	info, err := store.CheckoutInfo(srv.dbPath, root)
	if err != nil {
		t.Fatal(err)
	}
	dir := store.CheckoutDir(srv.dbPath, info)
	ss, err := store.NewSurveyStore(filepath.Join(dir, "survey"))
	if err != nil {
		t.Fatal(err)
	}
	err = ss.AddEntry(&survey.Entry{Analyzer: survey.AnalyzerModules, Kind: survey.KindModule, Name: "stored module"})
	if closeErr := ss.Close(); err != nil || closeErr != nil {
		t.Fatalf("seed survey: %v, close: %v", err, closeErr)
	}
	return dir
}

func TestStoredSurveyWhileCodeStoreLocked(t *testing.T) {
	root, wt := checkoutRoots(t)
	srv := newCodeServiceFixture(t, root).server
	location := store.CheckoutCode(seedCheckoutSurvey(t, srv, wt))
	held, err := location.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if held != nil {
			held.Close()
		}
	}()
	if err := srv.EnableCheckouts(root, nil); err != nil {
		t.Fatal(err)
	}
	defer srv.closeCheckouts()

	ctx := metadata.NewIncomingContext(t.Context(), metadata.Pairs(checkoutRootKey, wt))
	list, err := (&surveyServiceImpl{server: srv}).List(ctx, &SurveyListRequest{Analyzer: survey.AnalyzerModules, Limit: 1000})
	if err != nil || len(list.GetEntries()) != 1 || list.Entries[0].Name != "stored module" {
		t.Fatalf("survey with locked code store: %v, %v", list, err)
	}
	if _, release, err := srv.AcquireCheckout(t.Context(), wt); err == nil {
		release()
		t.Fatal("code checkout succeeded with a locked code store")
	} else if !strings.Contains(err.Error(), "failed to open code db") {
		t.Fatal(err)
	}
	if err := held.Close(); err != nil {
		t.Fatal(err)
	}
	held = nil
	scoped, release, err := srv.AcquireCheckout(t.Context(), wt)
	if err != nil {
		t.Fatal(err)
	}
	if scoped.GetCodeStore() == nil {
		t.Error("retry returned a checkout without a code store")
	}
	release()
	srv.closeCheckouts()
	reopened, err := location.Open()
	if err != nil {
		t.Fatalf("code store after shutdown: %v", err)
	}
	if err := reopened.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestStoredSurveyAvailableDuringCheckoutStartup(t *testing.T) {
	root, wt := checkoutRoots(t)
	for _, tc := range []struct{ name, primary, requested string }{
		{"worktree requests main", wt, root},
		{"main requests worktree", root, wt},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := newCodeServiceFixture(t, root).server
			seedCheckoutSurvey(t, srv, tc.requested)

			unblock := make(chan struct{})
			if err := srv.EnableCheckouts(tc.primary, func(*Server, checkout.Info) (func(), error) {
				<-unblock
				return nil, nil
			}); err != nil {
				t.Fatal(err)
			}
			defer srv.closeCheckouts()
			defer close(unblock)
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			routed := metadata.NewIncomingContext(ctx, metadata.Pairs(checkoutRootKey, tc.requested))
			list, err := (&surveyServiceImpl{server: srv}).List(routed, &SurveyListRequest{Analyzer: survey.AnalyzerModules, Limit: 1000})
			if err != nil || len(list.GetEntries()) != 1 || list.Entries[0].Name != "stored module" {
				t.Fatalf("survey during startup: %v, %v", list, err)
			}
			cancel()
			if _, release, err := srv.AcquireCheckout(ctx, tc.requested); err == nil {
				release()
				t.Fatal("code checkout became available before reconciliation")
			} else if !errors.Is(err, context.Canceled) {
				t.Fatal(err)
			}
		})
	}
}

func TestCheckoutStartupRetriesFailures(t *testing.T) {
	root, wt := checkoutRoots(t)
	srv := newCodeServiceFixture(t, root).server
	var calls atomic.Int32
	var stopped atomic.Bool
	transient := errors.New("transient reconciliation error")
	if err := srv.EnableCheckouts(root, func(*Server, checkout.Info) (func(), error) {
		if calls.Add(1) == 1 {
			return nil, transient
		}
		return func() { stopped.Store(true) }, nil
	}); err != nil {
		t.Fatal(err)
	}
	defer srv.closeCheckouts()
	if _, release, err := srv.AcquireCheckout(t.Context(), wt); err == nil {
		release()
		t.Fatal("startup should have failed")
	} else if !errors.Is(err, transient) {
		t.Fatal(err)
	}
	_, release, err := srv.AcquireCheckout(t.Context(), wt)
	if err != nil {
		t.Fatal(err)
	}
	release()
	srv.closeCheckouts()
	if calls.Load() != 2 || !stopped.Load() {
		t.Fatal("expected retry and watcher shutdown")
	}
}

func TestStorageCheckoutFindingsSizes(t *testing.T) {
	root := t.TempDir()
	db := filepath.Join(root, ".aide", "memory", "memory.db")
	c := checkout.Info{ID: "test", Root: root}
	dir := filepath.Join(store.CheckoutDir(db, c), "findings")
	write := func(path, data string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(dir, "findings.db"), "retained")
	write(filepath.Join(dir, "search.bleve", "block"), "legacy")
	if sizes := getStoreSizes(db, &c); len(sizes) != 2 || sizes[0].Name != "findings.db" || sizes[0].Size != 8 || sizes[1].Name != "findings.bleve" || sizes[1].Size != 6 {
		t.Fatalf("legacy sizes: %+v", sizes)
	}
	write(filepath.Join(dir, "findings.storage.json"), `{"domain":"findings","backend":"indicis","version":1,"schema":1}`)
	active := store.DomainSearchPath(dir, "findings")
	if !filepath.IsAbs(active) {
		t.Fatalf("invalid active path %q", active)
	}
	write(filepath.Join(active, "block"), "live")
	if sizes := getStoreSizes(db, &c); len(sizes) != 1 || sizes[0].Name != "findings.db" || sizes[0].Size != 4 || !strings.HasSuffix(sizes[0].Path, filepath.Base(active)) {
		t.Fatalf("combined sizes: %+v", sizes)
	}
}

func TestStorageCheckoutSurveySizes(t *testing.T) {
	root := t.TempDir()
	db := filepath.Join(root, ".aide", "memory", "memory.db")
	c := checkout.Info{ID: "test", Root: root}
	dir := filepath.Join(store.CheckoutDir(db, c), "survey")
	for rel, data := range map[string]string{
		"survey.db":              "old",
		"search.indicis-v1/part": "search",
		"search.indicis-v2/part": "combined",
		"survey.storage.json":    `{"version":1,"domain":"survey","backend":"indicis","schema":1}`,
	} {
		path := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if sizes := getStoreSizes(db, &c); len(sizes) != 2 || sizes[0].Name != "survey.db" || sizes[0].Size != 3 || sizes[1].Name != "survey.bleve" || sizes[1].Size != 6 {
		t.Fatalf("search-only survey: %+v", sizes)
	}
	if err := os.WriteFile(filepath.Join(dir, "survey.storage.json"), []byte(`{"version":1,"domain":"survey","backend":"indicis","schema":2}`), 0600); err != nil {
		t.Fatal(err)
	}
	if sizes := getStoreSizes(db, &c); len(sizes) != 1 || sizes[0].Name != "survey.db" || sizes[0].Size != 8 || !strings.HasSuffix(sizes[0].Path, "search.indicis-v2") {
		t.Fatalf("combined survey: %+v", sizes)
	}
}
