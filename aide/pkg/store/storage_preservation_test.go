//go:build indicis_backend

package store

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jmylchreest/aide/aide/pkg/config"
	"github.com/jmylchreest/aide/aide/pkg/findings"
	"github.com/jmylchreest/aide/aide/pkg/memory"
	indicis "github.com/jmylchreest/indicis/go"
	bolt "go.etcd.io/bbolt"
)

const futureReviewJSON = `{ "id":"future","title":"catalyst","analyzer":"review","metadata":{"owner":"team"},"extension":{"cases":[1,2],"limit":9007199254740993} }`

func findingsFileDigest(t *testing.T, path string) string {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	hash := sha256.New()
	if _, err = io.Copy(hash, f); err != nil {
		t.Fatal(err)
	}
	return string(hash.Sum(nil))
}

func requireOfflineFindingsBolt(t *testing.T, dir string) {
	t.Helper()
	info, err := os.Lstat(filepath.Join(dir, "findings.db"))
	if !os.IsNotExist(err) && (err != nil || !info.IsDir()) {
		t.Fatalf("expected an absent or guarded Bolt path, got %v (%v)", info, err)
	}
}

// Compare the actual keys and bytes before reopening either owner. Opening a
// checkout can restore missing disposition rows, masking loss during migration.
func preservationRows(t *testing.T, dbPath, findingsDir, backend string) map[string]string {
	t.Helper()
	rows := make(map[string]string)
	read := func(path string, buckets ...[]byte) {
		t.Helper()
		owner, err := NewReadOnlyBoltStore(path)
		if err != nil {
			t.Fatal(err)
		}
		defer func() {
			if err := owner.Close(); err != nil {
				t.Error(err)
			}
		}()
		if err := owner.db.View(func(tx *bolt.Tx) error {
			for _, name := range buckets {
				bucket := tx.Bucket(name)
				if bucket == nil {
					t.Fatalf("missing bucket %s in %s", name, path)
				}
				if err := bucket.ForEach(func(k, v []byte) error {
					rows[string(name)+"/"+string(k)] = string(v)
					return nil
				}); err != nil {
					return err
				}
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	read(dbPath, BucketMemories, BucketDecisions, BucketTombstones, bucketFindingDispositions)
	if backend == "bleve" {
		read(filepath.Join(findingsDir, "findings.db"), BucketFindings)
		return rows
	}
	requireOfflineFindingsBolt(t, findingsDir)
	if got := FindingsDataPath(findingsDir); got != DomainSearchPath(findingsDir, "findings") {
		t.Fatalf("findings primary and search disagree: %q", got)
	}
	// Read the published primary directly. Neither AIDE's migration nor its
	// normal owner should get a chance to repair records from a stale copy.
	ctx := t.Context()
	reader, err := indicis.Open(ctx, DomainSearchPath(findingsDir, "findings"), indicis.OpenOptions{ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	hits, _, err := reader.Search(ctx, indicis.Query{Namespaces: []string{"findings"}, Limit: 16})
	if err != nil || len(hits.Hits) != hits.Total {
		t.Fatalf("incomplete native findings: %+v %v", hits, err)
	}
	keys := make([]indicis.Key, len(hits.Hits))
	for i, h := range hits.Hits {
		keys[i] = indicis.Key{Namespace: "findings", ID: h.ID}
	}
	data, _, err := reader.LookupBytes(ctx, keys, "data")
	if err != nil || len(data) != len(keys) {
		t.Fatalf("native finding payloads: %d/%d, %v", len(data), len(keys), err)
	}
	for i, v := range data {
		if !v.Found || !v.Present || v.Null {
			t.Fatalf("missing payload for %s", keys[i].ID)
		}
		rows[string(BucketFindings)+"/"+keys[i].ID] = string(v.Value)
	}
	return rows
}

func TestManualStorageMigrationPreservesUserRecords(t *testing.T) {
	prior := config.Get()
	t.Cleanup(func() { config.Set(prior) })
	config.Set(&config.Config{Storage: config.StorageConfig{AutoMigrate: false}})
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	root := t.TempDir()
	dir := filepath.Join(root, ".aide", "memory")
	dbPath := filepath.Join(dir, "memory.db")
	must(os.MkdirAll(dir, 0700))
	c, err := CheckoutInfo(dbPath, root)
	must(err)
	must(RegisterCheckout(dbPath, c))
	findingsDir := filepath.Join(CheckoutDir(dbPath, c), "findings")
	withStores := func(backend string, run func(*CombinedStore, *FindingsStoreImpl)) {
		t.Helper()
		st, err := NewCombinedStore(dbPath)
		must(err)
		defer func() { must(st.Close()) }()
		fs, err := NewCheckoutFindingsStore(findingsDir, st, c)
		must(err)
		defer func() { must(fs.Close()) }()
		if st.search.backend != backend || fs.backend != backend {
			t.Fatalf("expected %s, opened memory=%s findings=%s", backend, st.search.backend, fs.backend)
		}
		if backend == "indicis" {
			requireOfflineFindingsBolt(t, findingsDir)
			if fs.db != nil {
				t.Fatalf("native findings still own a Bolt database at %q", fs.db.Path())
			}
		}
		run(st, fs)
	}

	// Keep scanner and memory IDs identical across stores and edit both in place.
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	m := &memory.Memory{ID: "shared", Category: memory.CategoryLearning,
		Content: "marigold", Tags: []string{"garden", "annual"},
		Priority: 0.8, Namespace: "project", AccessCount: 7, CreatedAt: at, LastAccessed: at}
	f := &findings.Finding{ID: "shared", Analyzer: findings.AnalyzerComplexity,
		FilePath: "pkg/app.go", Line: 4, Title: "pineapple", Severity: findings.SevWarning,
		Metadata: map[string]string{"score": "23"}}
	review := &findings.Finding{ID: "review", Analyzer: findings.AnalyzerReview, FilePath: "pkg/app.go",
		Line: 9, EndLine: 14, Title: "turnstile", Detail: "Handle cancellation", Severity: findings.SevCritical,
		Metadata: map[string]string{"owner": "reviewer"}}
	d := &memory.Decision{Topic: "limits", Decision: "Bound retries", Rationale: "Limit contention",
		References: []string{"pkg/app.go"}, DecidedBy: "operator", CreatedAt: at}
	added := &findings.Finding{ID: "new-review", Analyzer: findings.AnalyzerReview, FilePath: "pkg/retry.go",
		Title: "glacier", Detail: "Check shutdown", Line: 8, Metadata: map[string]string{"owner": "platform"}}
	withStores("bleve", func(st *CombinedStore, fs *FindingsStoreImpl) {
		must(st.AddMemory(m))
		must(st.AddMemory(&memory.Memory{ID: "obsolete", Content: "woodpecker", Category: memory.CategoryLearning}))
		must(st.SetDecision(d))
		must(st.SetDecision(&memory.Decision{Topic: "obsolete", Decision: "Retire this option"}))
		must(fs.AddFinding(f))
		must(fs.AddFinding(review))
		must(fs.AddFinding(&findings.Finding{ID: "obsolete", Analyzer: findings.AnalyzerReview, Title: "pomegranate"}))
		if n, err := fs.AcceptFindings([]string{review.ID}); err != nil || n != 1 {
			t.Fatalf("accept review: %d, %v", n, err)
		}
		// A newer writer left unrecognized values in this manual review.
		// Migration must copy the original evidence bytes without re-encoding.
		must(fs.db.Update(func(tx *bolt.Tx) error {
			return tx.Bucket(BucketFindings).Put([]byte("future"), []byte(futureReviewJSON))
		}))
	})

	domains := []string{"memory", "findings"}
	dirs := map[string]string{"memory": dir, "findings": findingsDir}
	migrate := func(rollback bool) {
		t.Helper()
		from, to := "bleve", "indicis"
		if rollback {
			from, to = to, from
		}
		before := preservationRows(t, dbPath, findingsDir, from)
		if before[string(BucketFindings)+"/future"] != futureReviewJSON {
			t.Fatal("unknown fields changed before migration")
		}
		plan, err := PlanStorage(dbPath, root, domains, rollback)
		must(err)
		if len(plan) != len(domains) {
			t.Fatalf("plan: %+v", plan)
		}
		for _, p := range plan {
			if p.Current != from || p.Target != to || p.Path != DomainSearchPath(dirs[p.Domain], p.Domain) {
				t.Fatalf("unexpected plan: %+v", p)
			}
		}
		done, err := MigrateStorage(t.Context(), dbPath, root, domains, rollback)
		must(err)
		if len(done) != len(domains) {
			t.Fatalf("incomplete migration: %+v", done)
		}
		for i, domain := range domains {
			path := DomainSearchPath(dirs[domain], domain)
			if done[i].Path != path || plan[i].Path == path {
				t.Fatalf("%s did not switch from %q to %q: %+v", domain, plan[i].Path, path, done[i])
			}
			_, err := os.Stat(path)
			must(err)
		}
		if after := preservationRows(t, dbPath, findingsDir, to); !maps.Equal(before, after) {
			t.Fatalf("user records changed moving to %s: before %v, after %v", to, before, after)
		}
	}
	verify := func(st *CombinedStore, fs *FindingsStoreImpl, accepted bool) {
		t.Helper()
		memories, err := st.SearchMemories(m.Content, 10)
		must(err)
		if len(memories) != 1 || memories[0].ID != m.ID || memories[0].Content != m.Content {
			t.Fatalf("memory not indexed: %+v", memories)
		}
		hits, err := fs.SearchFindings(f.Title, findings.SearchOptions{IncludeAccepted: true})
		must(err)
		if len(hits) != 1 || hits[0].Finding.ID != f.ID || hits[0].Finding.Title != f.Title || hits[0].Finding.Accepted != accepted {
			t.Fatalf("finding not indexed: %+v", hits)
		}
		got, err := fs.GetFinding(review.ID)
		must(err)
		if !got.Accepted || got.Analyzer != findings.AnalyzerReview || got.Metadata["owner"] != "reviewer" {
			t.Fatalf("manual review changed: %+v", got)
		}
		hidden, err := fs.SearchFindings(review.Title, findings.SearchOptions{})
		must(err)
		if len(hidden) != 0 {
			t.Fatal("accepted review appeared in open findings")
		}
	}

	original := findingsFileDigest(t, filepath.Join(findingsDir, "findings.db"))
	migrate(false)
	snapshots, err := filepath.Glob(filepath.Join(findingsDir, ".aide-retired-*", "findings.db"))
	must(err)
	if len(snapshots) != 1 || findingsFileDigest(t, snapshots[0]) != original {
		t.Fatalf("expected one intact offline Bolt snapshot, found %v", snapshots)
	}
	withStores("indicis", func(st *CombinedStore, fs *FindingsStoreImpl) {
		verify(st, fs, false)
		m.Content = "moonstone"
		must(st.UpdateMemory(m))
		must(st.DeleteMemory("obsolete"))
		d.CreatedAt = at.Add(time.Second)
		d.Decision = "Bound retries with backoff"
		must(st.SetDecision(d))
		if n, err := st.DeleteDecision("obsolete"); err != nil || n != 1 {
			t.Fatalf("delete topic: %d, %v", n, err)
		}
		f.Title = "lighthouse"
		must(fs.AddFinding(f))
		if n, err := fs.AcceptFindings([]string{f.ID}); err != nil || n != 1 {
			t.Fatalf("accept scanner finding: %d, %v", n, err)
		}
		must(fs.DeleteFinding("obsolete"))
		must(fs.AddFinding(added))
		verify(st, fs, true)
	})

	// A new manual review replaces the deleted row, so both stores have
	// the original row count. A stale snapshot must fail this check.
	checkCurrent := func(fs *FindingsStoreImpl) {
		t.Helper()
		got, err := fs.GetFinding(added.ID)
		must(err)
		if got.Title != added.Title || got.Metadata["owner"] != "platform" || !got.CreatedAt.Equal(added.CreatedAt) {
			t.Fatalf("new review changed: %+v", got)
		}
		if _, err := fs.GetFinding("obsolete"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("deleted review: %v", err)
		}
		hits, err := fs.SearchFindings(added.Title, findings.SearchOptions{Analyzer: findings.AnalyzerReview})
		if err != nil || len(hits) != 1 || hits[0].Finding.ID != added.ID {
			t.Fatalf("new review missing in search: %v, %v", hits, err)
		}
	}
	withStores("indicis", func(_ *CombinedStore, fs *FindingsStoreImpl) { checkCurrent(fs) })
	migrate(true)
	if findingsFileDigest(t, snapshots[0]) != original {
		t.Fatal("offline Bolt snapshot changed during native writes or rollback")
	}
	withStores("bleve", func(st *CombinedStore, fs *FindingsStoreImpl) {
		verify(st, fs, true)
		history, err := st.GetDecisionHistory(d.Topic)
		must(err)
		if len(history) != 2 || history[0].Decision != "Bound retries" || history[1].Decision != d.Decision {
			t.Fatalf("decision history: %+v", history)
		}
		if _, err := st.GetMemory("obsolete"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("deleted memory: %v", err)
		}
		if _, err := st.GetDecision("obsolete"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("deleted decision: %v", err)
		}
		for _, kind := range []string{memory.TombstoneKindMemory, memory.TombstoneKindDecisionTopic} {
			if _, err := st.GetTombstone(kind, "obsolete"); err != nil {
				t.Fatalf("missing %s deletion marker: %v", kind, err)
			}
		}
		checkCurrent(fs)
		if old, err := st.SearchMemories("marigold", 10); err != nil || len(old) != 0 {
			t.Fatalf("old memory hit: %v, %v", old, err)
		}
		if old, err := fs.SearchFindings("pineapple", findings.SearchOptions{IncludeAccepted: true}); err != nil || len(old) != 0 {
			t.Fatalf("old finding hit: %v, %v", old, err)
		}
		// Scanner IDs change on rescan. The acceptance is keyed by evidence.
		rescanned := *f
		rescanned.ID = "fresh"
		rescanned.Accepted = false
		must(fs.AddFinding(&rescanned))
		if !rescanned.Accepted {
			t.Fatal("scanner acceptance lost on rollback")
		}
	})
}

func TestMissingIndicisFindingsPrimaryRefusesFallback(t *testing.T) {
	root, db, checkout := migrationProject(t)
	dir := filepath.Join(checkout, "findings")
	domains := []string{"findings"}
	write := func(title string) {
		t.Helper()
		fs, err := NewFindingsStore(dir)
		if err != nil {
			t.Fatal(err)
		}
		if err = fs.AddFinding(&findings.Finding{ID: "same", Analyzer: findings.AnalyzerComplexity, Title: title}); err != nil {
			t.Error(err)
		}
		if err = fs.Close(); err != nil {
			t.Fatal(err)
		}
	}
	write("snapshot")
	if _, err := MigrateStorage(t.Context(), db, root, domains, false); err != nil {
		t.Fatal(err)
	}
	write("current")
	requireOfflineFindingsBolt(t, dir)
	path := DomainSearchPath(dir, "findings")
	if err := os.Rename(path, path+".held"); err != nil {
		t.Fatal(err)
	}
	for _, auto := range []bool{false, true} {
		autoMigrateForTest(auto)
		if fs, err := NewFindingsStore(dir); err == nil {
			fs.Close()
			t.Fatalf("auto=%v: missing primary reopened", auto)
		}
	}
	for _, rollback := range []bool{false, true} {
		if _, err := MigrateStorage(t.Context(), db, root, domains, rollback); err == nil {
			t.Fatalf("rollback=%v: migrated with missing primary", rollback)
		}
	}
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatalf("missing primary reinitialized: %v", err)
	}
	if got := DomainSearchPath(dir, "findings"); got != path {
		t.Fatalf("profile changed from %q to %q", path, got)
	}
	requireOfflineFindingsBolt(t, dir)
	if err := os.Rename(path+".held", path); err != nil {
		t.Fatal(err)
	}
	fs, err := NewFindingsStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer fs.Close()
	if got, err := fs.GetFinding("same"); err != nil || got.Title != "current" {
		t.Fatalf("restored primary: %+v %v", got, err)
	}
}

func TestRetireIndicisFindingsArchivesLatestEvidence(t *testing.T) {
	root, db, dir := migrationProject(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	shared, err := NewBoltStore(db)
	must(err)
	defer shared.Close()
	c, err := CheckoutInfo(db, root)
	must(err)
	fdir := filepath.Join(dir, "findings")
	fs, err := NewFindingsStore(fdir)
	must(err)
	must(fs.AddFinding(&findings.Finding{ID: "old", Analyzer: findings.AnalyzerComplexity, Title: "snapshot"}))
	must(fs.db.Update(func(tx *bolt.Tx) error {
		return tx.Bucket(BucketFindings).Put([]byte("future"), []byte(futureReviewJSON))
	}))
	must(fs.Close())
	_, err = MigrateStorage(t.Context(), db, root, []string{"findings"}, false)
	must(err)
	fs, err = NewFindingsStore(fdir)
	must(err)
	if n, err := fs.AcceptFindings([]string{"future"}); n != 1 || err != nil {
		t.Fatalf("accept review: %d, %v", n, err)
	}
	must(fs.ReplaceFindingsForAnalyzer(findings.AnalyzerComplexity, []*findings.Finding{
		{ID: "new", Analyzer: findings.AnalyzerComplexity, Title: "current"},
	}))
	must(fs.Close())

	// A removed checkout must be retained if its current evidence cannot be read.
	c.Root, c.GitDir = filepath.Join(root, "gone"), filepath.Join(root, "gone.git")
	now := time.Now()
	if ok, err := pruneCheckout(dir, c, shared, now, nil); ok || err != nil {
		t.Fatalf("mark: %t, %v", ok, err)
	}
	expired := now.Add(CheckoutGracePeriod + time.Hour)
	primary := FindingsDataPath(fdir)
	held := filepath.Join(root, "held")
	must(os.Rename(primary, held))
	if ok, err := pruneCheckout(dir, c, shared, expired, nil); ok || err == nil {
		t.Fatalf("retired with missing primary: %t, %v", ok, err)
	}
	must(os.Rename(held, primary))
	if ok, err := pruneCheckout(dir, c, shared, expired, nil); !ok || err != nil {
		t.Fatalf("retire: %t, %v", ok, err)
	}

	seen := map[string]int{}
	must(visitArchivedFindings(shared, func(row ArchivedFinding) error {
		var f struct {
			findings.Finding
			Extension struct{ Limit int64 }
		}
		if err := json.Unmarshal(row.Finding, &f); err != nil {
			return err
		}
		if row.Checkout != c {
			t.Fatalf("wrong checkout: %+v", row.Checkout)
		}
		if f.ID == "future" && (!f.Accepted || f.Metadata["owner"] != "team" || f.Extension.Limit != 9007199254740993) {
			t.Fatalf("accepted review lost evidence: %s", row.Finding)
		}
		seen[f.ID]++
		return nil
	}))
	if !maps.Equal(seen, map[string]int{"future": 1, "new": 1}) {
		t.Fatalf("archived findings: %v", seen)
	}
}
