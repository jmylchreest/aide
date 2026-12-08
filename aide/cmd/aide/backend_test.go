package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jmylchreest/aide/aide/pkg/contextshare"
	"github.com/jmylchreest/aide/aide/pkg/grammar"
	"github.com/jmylchreest/aide/aide/pkg/grpcapi"
	"github.com/jmylchreest/aide/aide/pkg/instinct"
	"github.com/jmylchreest/aide/aide/pkg/memory"
	"github.com/jmylchreest/aide/aide/pkg/store"
)

// startDaemonForTest stands up a real gRPC server on the socket NewBackend
// derives from dbPath, so a Backend constructed afterwards routes through gRPC
// (daemon mode). Returns the dbPath the test should hand to NewBackend.
func startDaemonForTest(t *testing.T) string {
	t.Helper()
	return startDaemonWithStore(t, func(path string) (store.Store, error) { return store.NewBoltStore(path) })
}
func startDaemonWithStore(t *testing.T, open func(string) (store.Store, error), configure ...func(*grpcapi.Server, string)) string {
	t.Helper()
	root := t.TempDir()
	memDir := filepath.Join(root, ".aide", "memory")
	if err := os.MkdirAll(memDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	dbPath := filepath.Join(memDir, "memory.db")
	socketPath := grpcapi.SocketPathFromDB(dbPath)

	st, err := open(dbPath)
	if err != nil {
		t.Fatalf("NewBoltStore: %v", err)
	}
	t.Cleanup(func() { st.Close() })

	srv := grpcapi.NewServer(st, dbPath, socketPath, grammar.NewCompositeLoader())
	for _, setup := range configure {
		setup(srv, dbPath)
	}
	if ps, ok := st.(store.InstinctProposalStore); ok {
		srv.SetInstinctStore(ps)
	}
	if err := srv.EnableCheckouts(root, nil); err != nil {
		t.Fatal(err)
	}
	go func() { _ = srv.Start() }()
	t.Cleanup(srv.Stop)

	// Wait for the socket to appear so SocketExistsForDB sees it.
	deadline := time.Now().Add(2 * time.Second)
	for !grpcapi.SocketExistsForDB(dbPath) {
		if time.Now().After(deadline) {
			t.Fatal("daemon socket did not appear")
		}
		time.Sleep(10 * time.Millisecond)
	}
	return dbPath
}

// TestBackendTombstoneStore_DaemonMode asserts that in daemon mode (gRPC) the
// Backend exposes a non-nil TombstoneStore, and that it round-trips through
// gRPC. This is the regression guard for the bug where TombstoneStore() was nil
// mid-session, silently dropping tombstone propagation during share export.
func TestBackendTombstoneStore_DaemonMode(t *testing.T) {
	dbPath := startDaemonForTest(t)

	b, err := NewBackend(dbPath)
	if err != nil {
		t.Fatalf("NewBackend: %v", err)
	}
	t.Cleanup(func() { b.Close() })

	if !b.UsingGRPC() {
		t.Fatal("expected Backend to use gRPC (daemon mode)")
	}

	ts := b.TombstoneStore()
	if ts == nil {
		t.Fatal("TombstoneStore() = nil in daemon mode, want non-nil gRPC adapter")
	}

	deletedAt := time.Date(2025, 6, 15, 10, 30, 0, 0, time.UTC)
	tomb := &memory.Tombstone{
		ID:        "01ARZ3NDEKTSV4RRFFQ69G5FAV",
		Kind:      memory.TombstoneKindMemory,
		DeletedAt: deletedAt,
	}
	if err := ts.AddTombstone(tomb); err != nil {
		t.Fatalf("AddTombstone over gRPC: %v", err)
	}

	got, err := ts.GetTombstone(tomb.Kind, tomb.ID)
	if err != nil {
		t.Fatalf("GetTombstone over gRPC: %v", err)
	}
	if !got.DeletedAt.Equal(deletedAt) {
		t.Errorf("DeletedAt = %v, want %v", got.DeletedAt, deletedAt)
	}

	list, err := ts.ListTombstones()
	if err != nil {
		t.Fatalf("ListTombstones over gRPC: %v", err)
	}
	if len(list) != 1 {
		t.Errorf("ListTombstones len = %d, want 1", len(list))
	}
}

// TestBackendExportMaterialisesTombstone_DaemonMode is the end-to-end proof for
// the original bug: with the daemon holding the DB, a deletion recorded as a
// tombstone must still materialise a tombstones/*.md file when share export
// routes through gRPC. Before the TombstoneService existed, TombstoneStore() was
// nil here and the file was silently dropped.
func TestBackendExportMaterialisesTombstone_DaemonMode(t *testing.T) {
	dbPath := startDaemonForTest(t)

	b, err := NewBackend(dbPath)
	if err != nil {
		t.Fatalf("NewBackend: %v", err)
	}
	t.Cleanup(func() { b.Close() })

	if !b.UsingGRPC() {
		t.Fatal("expected Backend to use gRPC (daemon mode)")
	}

	tombs := b.TombstoneStore()
	if tombs == nil {
		t.Fatal("TombstoneStore() = nil in daemon mode")
	}

	tomb := &memory.Tombstone{
		ID:        "01ARZ3NDEKTSV4RRFFQ69G5FAV",
		Kind:      memory.TombstoneKindMemory,
		DeletedAt: time.Now(),
	}
	if err := tombs.AddTombstone(tomb); err != nil {
		t.Fatalf("AddTombstone over gRPC: %v", err)
	}

	outputDir := t.TempDir()
	stats, err := contextshare.Export(b.Store(), tombs, outputDir, contextshare.ExportOptions{
		Decisions: true,
		Memories:  true,
	})
	if err != nil {
		t.Fatalf("Export through daemon-routed store: %v", err)
	}
	if stats.Tombstones != 1 {
		t.Errorf("stats.Tombstones = %d, want 1", stats.Tombstones)
	}

	entries, err := os.ReadDir(filepath.Join(outputDir, "tombstones"))
	if err != nil {
		t.Fatalf("read tombstones dir: %v", err)
	}
	var mdCount int
	for _, e := range entries {
		if filepath.Ext(e.Name()) == ".md" {
			mdCount++
		}
	}
	if mdCount != 1 {
		t.Errorf("tombstone .md files = %d, want 1", mdCount)
	}
}

func TestMemorySearchParity(t *testing.T) {
	var direct *store.CombinedStore
	path := startDaemonWithStore(t, func(path string) (store.Store, error) {
		st, err := store.NewCombinedStore(path)
		direct = st
		return st, err
	})
	for _, m := range []*memory.Memory{
		{ID: "01", Content: "kestrel", Tags: []string{"forget"}},
		{ID: "02", Content: "kestrel", Tags: []string{"current"}},
	} {
		if err := direct.AddMemory(m); err != nil {
			t.Fatal(err)
		}
	}
	remote, err := NewBackend(path)
	if err != nil {
		t.Fatal(err)
	}
	defer remote.Close()
	if !remote.UsingGRPC() {
		t.Fatal("expected daemon")
	}
	var expected float64
	for _, backend := range []*Backend{{store: direct, combined: direct}, remote} {
		hits, err := backend.SearchMemoriesWithScore("kestrel", 1, 0, nil)
		if err != nil || len(hits) != 1 || hits[0].Memory.ID != "02" || hits[0].Score <= 0 {
			t.Fatalf("default: %+v, %v", hits, err)
		}
		if expected != 0 && hits[0].Score != expected {
			t.Errorf("got score %v, want %v", hits[0].Score, expected)
		}
		expected = hits[0].Score
		hits, err = backend.SearchMemoriesWithScore("kestrel", 1, expected+1, nil)
		if err != nil || len(hits) != 0 {
			t.Fatalf("threshold: %+v, %v", hits, err)
		}
		for _, tags := range [][]string{{}, {"current"}} {
			hits, err = backend.SearchMemoriesWithScore("kestrel", 1, 0, tags)
			if err != nil || len(hits) != 1 || hits[0].Memory.ID != "01" {
				t.Fatalf("exclude %v: %+v, %v", tags, hits, err)
			}
		}
	}
}

func TestMemorySearchCategory(t *testing.T) {
	for _, daemon := range []bool{false, true} {
		path := filepath.Join(t.TempDir(), "memory.db")
		if daemon {
			path = startDaemonWithStore(t, func(path string) (store.Store, error) { return store.NewCombinedStore(path) })
		}
		b, err := NewBackend(path)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range []*memory.Memory{
			{ID: "01", Category: memory.CategorySession, Content: "kestrel"},
			{ID: "02", Category: memory.CategoryGotcha, Content: "kestrel", Tags: []string{"forget"}},
			{ID: "03", Category: memory.CategoryGotcha, Content: "a distant kestrel sighting"},
		} {
			if err := b.Store().AddMemory(m); err != nil {
				t.Fatal(err)
			}
		}
		if err := b.Close(); err != nil {
			t.Fatal(err)
		}
		for _, tc := range []struct {
			args []string
			want string
		}{
			{[]string{"--category=gotcha", "kestrel", "--limit=1"}, "03:"},
			{[]string{"kestrel", "--category=learning"}, "No matching memories"},
			{[]string{"kestrel", "--category=gotcha", "--all", "--limit=1"}, "02:"},
		} {
			out := captureStdout(t, func() {
				if err := cmdSearch(path, tc.args); err != nil {
					t.Error(err)
				}
			})
			if !strings.Contains(out, tc.want) || strings.Count(out, "\n") != 1 {
				t.Fatalf("daemon=%v %v: got %q, want %q", daemon, tc.args, out, tc.want)
			}
		}
	}
}

func TestReflectAcceptDaemonRetry(t *testing.T) {
	path := startDaemonWithStore(t, func(path string) (store.Store, error) { return store.NewCombinedStore(path) })
	b, err := NewBackend(path)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	if !b.UsingGRPC() {
		t.Fatal("expected daemon")
	}
	ps := b.InstinctStore()
	p := &instinct.Proposal{Shape: "repetition", ProposedInstinct: instinct.ProposedMemory{Category: "instinct", Content: "[DRAFT] rewrite", Tags: []string{"draft", "instinct_key:repeat"}}}
	if err := ps.AddInstinctProposal(p); err != nil {
		t.Fatal(err)
	}
	if err := reflectAccept(path, []string{p.ID}); err == nil {
		t.Fatal("accepted raw draft")
	}
	if err := reflectAccept(path, []string{p.ID, "--content=Use the cached result"}); err != nil {
		t.Fatal(err)
	}
	receipt, err := ps.GetInstinctProposal(p.ID)
	if err != nil || receipt.AcceptedMemoryID == "" {
		t.Fatal(receipt, err)
	}
	if err := reflectAccept(path, []string{p.ID}); err != nil {
		t.Fatal(err)
	}
	hits, err := b.SearchMemories("cached", 5)
	if err != nil || len(hits) != 1 || hits[0].ID != receipt.AcceptedMemoryID {
		t.Fatal(hits, err)
	}
}

func TestReindexThroughLiveDaemon(t *testing.T) {
	var st *store.CombinedStore
	path := startDaemonWithStore(t, func(path string) (store.Store, error) {
		var err error
		st, err = store.NewCombinedStore(path)
		return st, err
	})
	if err := st.Bolt().AddMemory(&memory.Memory{ID: "missing", Content: "kestrel"}); err != nil {
		t.Fatal(err)
	}
	b, err := NewBackend(path)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	if !b.UsingGRPC() {
		t.Fatal("expected daemon")
	}
	if err := cmdReindex(path); err != nil {
		t.Fatal(err)
	}
	hits, err := b.SearchMemoriesWithScore("kestrel", 1, 0, nil)
	if err != nil || len(hits) != 1 || hits[0].Memory.ID != "missing" {
		t.Fatalf("got %v, %v", hits, err)
	}
}

func TestMemoryGetByID(t *testing.T) {
	for _, mode := range []string{"direct", "daemon"} {
		t.Run(mode, func(t *testing.T) {
			var path string
			if mode == "daemon" {
				path = startDaemonForTest(t)
			} else {
				path = filepath.Join(t.TempDir(), "memory.db")
			}
			b, err := NewBackend(path)
			if err != nil {
				t.Fatal(err)
			}
			want := &memory.Memory{ID: "read-by-id", Content: strings.Repeat("long record ", 40), Category: memory.CategoryLearning, Tags: []string{"example"}}
			if err := b.Store().AddMemory(want); err != nil {
				t.Fatal(err)
			}
			if err := b.Close(); err != nil {
				t.Fatal(err)
			}
			out := captureStdout(t, func() {
				if err := cmdMemoryDispatcher(path, []string{"get", want.ID}); err != nil {
					t.Error(err)
				}
			})
			var got memory.Memory
			if err := json.Unmarshal([]byte(out), &got); err != nil {
				t.Fatal(err)
			}
			if got.ID != want.ID || got.Content != want.Content || got.Category != want.Category || len(got.Tags) != 1 || got.Tags[0] != "example" {
				t.Fatalf("unexpected record: %+v", got)
			}
			for _, args := range [][]string{{"get"}, {"get", "absent"}, {"get", "first", "second"}} {
				if err := cmdMemoryDispatcher(path, args); err == nil {
					t.Errorf("expected failure for %v", args)
				}
			}
		})
	}
}
