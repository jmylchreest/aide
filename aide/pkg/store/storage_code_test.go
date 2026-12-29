//go:build indicis_backend

package store

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jmylchreest/aide/aide/pkg/code"
	"github.com/jmylchreest/aide/aide/pkg/config"
	bolt "go.etcd.io/bbolt"
)

func migrationCodeFixture(t *testing.T, cfg *config.Config) (string, string, string) {
	t.Helper()
	original := config.Get()
	t.Cleanup(func() { config.Set(original) })
	config.Set(cfg)
	t.Setenv("AIDE_CODE_EXPERIMENTAL_BACKEND", "")
	t.Setenv("AIDE_CODE_EXPERIMENTAL_COMPACT_REFS", "")
	root := t.TempDir()
	db := filepath.Join(root, ".aide", "memory", "memory.db")
	c, err := CheckoutInfo(db, root)
	if err != nil {
		t.Fatal(err)
	}
	if err = RegisterCheckout(db, c); err != nil {
		t.Fatal(err)
	}
	return db, root, CheckoutDir(db, c)
}

func openMigrationCode(t *testing.T, dir string) *CodeStore {
	t.Helper()
	s, err := CheckoutCode(dir).Open()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func TestStorageCodeRoundTrip(t *testing.T) {
	for _, variant := range []config.CodeConfig{{}, {ExperimentalCompactRefs: true}, {ExperimentalBackend: boltIndicis, ExperimentalCompactRefs: true}} {
		t.Run(fmt.Sprintf("%s/compact=%t", variant.ExperimentalBackend, variant.ExperimentalCompactRefs), func(t *testing.T) {
			cfg := &config.Config{Code: variant}
			db, root, dir := migrationCodeFixture(t, cfg)
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			original := CheckoutCode(dir)
			src := openMigrationCode(t, dir)
			batch := []code.FileBatch{{Path: "empty.go"}}
			when := time.Date(2024, 1, 3, 0, 0, 0, 4, time.UTC)
			for i := range 35 {
				batch = append(batch, code.FileBatch{Path: fmt.Sprintf("src/file-%d.go", i), SizeBytes: 376, ContentHash: "fingerprint", ParserFingerprint: "parser", ModTime: when,
					Symbols:    []*code.Symbol{{Name: fmt.Sprintf("Function%d", i), Kind: "function", StartLine: 10}},
					References: []*code.Reference{{SymbolName: "Called", Line: 17, Kind: "call"}}})
			}
			must(src.IndexFiles(batch))
			if !variant.ExperimentalCompactRefs {
				// Earlier AIDE builds stored the name without an import tag.
				r := batch[1].References[0]
				must(src.db.Update(func(tx *bolt.Tx) error {
					return tx.Bucket(BucketReferencesByFile).Put(composeFileKey(r.FilePath, r.ID), []byte(r.SymbolName))
				}))
			}
			must(src.Close())
			before, err := os.ReadFile(original.Index)
			must(err)
			migrate := func(back bool) {
				t.Helper()
				rows, err := MigrateStorage(t.Context(), db, root, []string{"code"}, back)
				must(err)
				if len(rows) != 1 || rows[0].Path != filepath.Dir(CheckoutCode(dir).Index) {
					t.Fatalf("wrong active path: %+v", rows)
				}
			}
			migrate(false)
			after, err := os.ReadFile(original.Index)
			must(err)
			if !bytes.Equal(before, after) {
				t.Fatal("source Bolt changed on migration")
			}
			// Retrying promotion must keep the rollback destination.
			migrate(false)
			verify := func(packed bool, want string) *CodeStore {
				t.Helper()
				cs := openMigrationCode(t, dir)
				if cs.PackedCode() != packed {
					t.Fatal("wrong backend")
				}
				stats, err := cs.Stats()
				must(err)
				if *stats != (code.IndexStats{Files: 36, Symbols: 35, References: 35}) {
					t.Fatalf("stats %+v", stats)
				}
				f := batch[1]
				info, err := cs.GetFileInfo(f.Path)
				must(err)
				if info.ContentHash != f.ContentHash || info.ParserFingerprint != "parser" || !info.ModTime.Equal(when) || info.SizeBytes != 376 || len(info.SymbolIDs) != 1 || info.SymbolIDs[0] != f.Symbols[0].ID {
					t.Fatalf("metadata %+v", info)
				}
				hits, err := cs.SearchSymbols(want, code.SearchOptions{})
				must(err)
				if len(hits) != 1 || hits[0].Symbol.ID != f.Symbols[0].ID || hits[0].Symbol.Name != want {
					t.Fatalf("search %s: %v", want, hits)
				}
				refs, err := cs.GetFileReferences(f.Path)
				must(err)
				if len(refs) != 1 || refs[0].ID != f.References[0].ID || refs[0].Line != 17 {
					t.Fatalf("refs %+v", refs)
				}
				return cs
			}
			active := verify(true, "Function0")
			batch[1].Symbols[0].Name = "UpdatedDefinition"
			batch[1].ContentHash = "updated"
			must(active.IndexFiles(batch[1:2]))
			must(active.Close())
			migrate(true)
			if loc := CheckoutCode(dir); loc.Index != original.Index {
				t.Fatalf("rollback to %s, expected %s", loc.Index, original.Index)
			}
			cfg.Storage.AutoMigrate = true
			restored := verify(false, "UpdatedDefinition")
			if hits, err := restored.SearchSymbols("Function0", code.SearchOptions{}); err != nil || len(hits) != 0 {
				t.Fatalf("stale search after rollback %v %v", hits, err)
			}
			must(restored.Close())
		})
	}
}

func TestStorageCodeFailureKeepsSelection(t *testing.T) {
	_, _, dir := migrationCodeFixture(t, &config.Config{})
	source := openMigrationCode(t, dir)
	if err := migrateCodeProfile(t.Context(), dir, packedIndicis); err == nil || !strings.Contains(err.Error(), "in use") {
		t.Fatalf("active writer: %v", err)
	}
	// An unlinked row must prevent a partial copy replacing an earlier index.
	if err := source.AddSymbol(&code.Symbol{Name: "Orphan", FilePath: "absent.go"}); err != nil {
		t.Fatal(err)
	}
	if err := source.Close(); err != nil {
		t.Fatal(err)
	}
	dst := codeLocation(dir, false, packedIndicis)
	inactive := filepath.Join(filepath.Dir(dst.Index), "kept")
	if err := os.MkdirAll(filepath.Dir(inactive), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(inactive, []byte("retained"), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := migrateCodeProfile(ctx, dir, packedIndicis); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if err := migrateCodeProfile(t.Context(), dir, packedIndicis); err == nil || !strings.Contains(err.Error(), "incomplete code scan") {
		t.Fatalf("orphan copy: %v", err)
	}
	if b, err := os.ReadFile(inactive); err != nil || string(b) != "retained" {
		t.Fatalf("inactive destination changed: %v %q", err, b)
	}
	if _, err := os.Stat(profileFile(dir, "code")); !os.IsNotExist(err) {
		t.Fatalf("activated a failed copy: %v", err)
	}
}

func TestStorageCodeAutoAndOverrides(t *testing.T) {
	cfg := &config.Config{}
	db, root, dir := migrationCodeFixture(t, cfg)
	source := openMigrationCode(t, dir)
	if err := source.IndexFiles([]code.FileBatch{{Path: "x.go", ContentHash: "bytes", ParserFingerprint: "parser", Symbols: []*code.Symbol{{Name: "Copied"}}}}); err != nil {
		t.Fatal(err)
	}
	if err := source.Close(); err != nil {
		t.Fatal(err)
	}
	cfg.Storage.AutoMigrate = true
	if rows, err := PlanStorage(db, root, []string{"code"}, false); err != nil || len(rows) != 1 || rows[0].Current != "bleve" {
		t.Fatalf("plan %+v %v", rows, err)
	}
	if _, err := os.Stat(profileFile(dir, "code")); !os.IsNotExist(err) {
		t.Fatal("plan triggered migration")
	}
	s := openMigrationCode(t, dir)
	if rows, err := s.GetFileSymbols("x.go"); !s.PackedCode() || err != nil || len(rows) != 1 || rows[0].Name != "Copied" {
		t.Fatalf("automatic copy: %v %v", rows, err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if !CheckoutCode(dir).IsPacked() {
		t.Fatal("new owner cannot see migrated profile")
	}
	t.Setenv("AIDE_CODE_EXPERIMENTAL_BACKEND", "bleve")
	cfg.Code.ExperimentalBackend = "bleve"
	if CheckoutCode(dir).IsPacked() {
		t.Fatal("experimental override ignored")
	}
	if err := migrateCodeProfile(t.Context(), dir, "bleve"); err == nil {
		t.Fatal("migration allowed under temporary override")
	}
}

func TestStorageCodeSeedDoesNotMigrate(t *testing.T) {
	cfg := &config.Config{}
	db, root, dir := migrationCodeFixture(t, cfg)
	donor := filepath.Join(filepath.Dir(dir), "donor")
	source := openMigrationCode(t, donor)
	if err := source.IndexFiles([]code.FileBatch{{Path: "x.go", ContentHash: "bytes", ParserFingerprint: "parser", Symbols: []*code.Symbol{{Name: "Donor"}}}}); err != nil {
		t.Fatal(err)
	}
	if err := source.Close(); err != nil {
		t.Fatal(err)
	}
	cfg.Storage.AutoMigrate = true
	seed, closeSeed := CheckoutSeed(db, root)
	defer closeSeed()
	if seed == nil {
		t.Fatal("no candidate")
	}
	batch, err := seed("x.go", "bytes", "parser")
	if err != nil || len(batch.Symbols) != 1 || batch.Symbols[0].Name != "Donor" {
		t.Fatalf("seed %+v %v", batch, err)
	}
	if _, err := os.Stat(profileFile(donor, "code")); !os.IsNotExist(err) {
		t.Fatal("seed migrated another checkout")
	}
	if err := migrateCodeProfile(t.Context(), donor, packedIndicis); err == nil || !strings.Contains(err.Error(), "in use") {
		t.Fatalf("seed checkout switched while reading: %v", err)
	}
}

func TestStorageCodeEmptyRoundTrip(t *testing.T) {
	db, root, dir := migrationCodeFixture(t, &config.Config{})
	src := openMigrationCode(t, dir)
	if err := src.Close(); err != nil {
		t.Fatal(err)
	}
	for _, back := range []bool{false, true} {
		if _, err := MigrateStorage(t.Context(), db, root, []string{"code"}, back); err != nil {
			t.Fatal(err)
		}
		s := openMigrationCode(t, dir)
		if stats, err := s.Stats(); err != nil || *stats != (code.IndexStats{}) || s.PackedCode() == back {
			t.Fatalf("empty back=%v: %v %v", back, stats, err)
		}
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestStorageCodeLockScope(t *testing.T) {
	_, _, dir := migrationCodeFixture(t, &config.Config{})
	other := filepath.Join(filepath.Dir(dir), "other")
	cs := openMigrationCode(t, other)
	if err := migrateCodeProfile(t.Context(), dir, packedIndicis); err != nil {
		t.Fatal(err)
	}
	if !CheckoutCode(dir).IsPacked() || CheckoutCode(other).IsPacked() {
		t.Fatal("changed wrong checkout")
	}
	if _, err := cs.Stats(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(profileFile(other, "code")); !os.IsNotExist(err) {
		t.Fatalf("changed other profile: %v", err)
	}
}

func TestStorageCodeBusyLegacyDestination(t *testing.T) {
	_, _, dir := migrationCodeFixture(t, &config.Config{})
	original := CheckoutCode(dir)
	source := openMigrationCode(t, dir)
	ref := &code.Reference{SymbolName: "pkg", Kind: code.RefKindImport, Column: 5, Line: 11, Context: "import pkg", Language: "go"}
	if err := source.IndexFiles([]code.FileBatch{{Path: "x.go", Symbols: []*code.Symbol{{Name: "FeaturePoint", Kind: code.KindFunction}}, References: []*code.Reference{ref}}}); err != nil {
		t.Fatal(err)
	}
	if err := source.Close(); err != nil {
		t.Fatal(err)
	}
	// Legacy owners have no profile lock on either side of a migration.
	owner, err := NewCodeStore(original.Index, original.Search)
	if err != nil {
		t.Fatal(err)
	}
	busy := migrateCodeProfile(t.Context(), dir, packedIndicis)
	if err = owner.Close(); err != nil {
		t.Fatal(err)
	}
	if busy == nil || !strings.Contains(busy.Error(), "stop its owner") || CheckoutCode(dir).IsPacked() {
		t.Fatalf("read a busy legacy source: %v", busy)
	}
	if err := migrateCodeProfile(t.Context(), dir, packedIndicis); err != nil {
		t.Fatal(err)
	}
	if stale, err := original.Open(); err == nil {
		_ = stale.Close()
		t.Fatal("reused location after checkout storage switched")
	}
	// Simulate an older binary, which knows only the Bolt file lock.
	legacy, err := NewCodeStore(original.Index, original.Search)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = legacy.Close() })
	if err := migrateCodeProfile(t.Context(), dir, "bleve"); err == nil || !strings.Contains(err.Error(), "stop its owner") {
		t.Fatalf("replaced a busy legacy store: %v", err)
	}
	if !CheckoutCode(dir).IsPacked() {
		t.Fatal("failed rollback changed selection")
	}
	if retired, err := filepath.Glob(filepath.Join(dir, ".aide-retired-*")); err != nil || len(retired) > 0 {
		t.Fatalf("legacy destination was moved: %v %v", retired, err)
	}
	if err := legacy.Close(); err != nil {
		t.Fatal(err)
	}
	if err := migrateCodeProfile(t.Context(), dir, "bleve"); err != nil {
		t.Fatal(err)
	}
	restored := openMigrationCode(t, dir)
	refs, err := restored.GetFileReferences("x.go")
	if err != nil || len(refs) != 1 {
		t.Fatalf("missing reference %v %v", refs, err)
	}
	got := refs[0]
	if got.ID != ref.ID || got.FilePath != "x.go" || got.Kind != code.RefKindImport || got.Column != 5 || got.Line != 11 || got.Context != "import pkg" || got.Language != "go" || got.SymbolName != "pkg" || !got.CreatedAt.Equal(ref.CreatedAt) {
		t.Fatalf("changed reference: got %+v, want %+v", got, ref)
	}
}

func TestStorageCodeIncorrectReferenceFlags(t *testing.T) {
	_, _, dir := migrationCodeFixture(t, &config.Config{})
	source := openMigrationCode(t, dir)
	ref := &code.Reference{Kind: code.RefKindImport, SymbolName: "pkg"}
	if err := source.IndexFiles([]code.FileBatch{{Path: "x.go", References: []*code.Reference{ref}}}); err != nil {
		t.Fatal(err)
	}
	if err := source.db.Update(func(tx *bolt.Tx) error {
		return tx.Bucket(BucketReferencesByFile).Put(composeFileKey("x.go", ref.ID), encodeFileReference(&code.Reference{Kind: code.RefKindCall, SymbolName: "pkg"}))
	}); err != nil {
		t.Fatal(err)
	}
	if err := source.Close(); err != nil {
		t.Fatal(err)
	}
	if err := migrateCodeProfile(t.Context(), dir, packedIndicis); err == nil || !strings.Contains(err.Error(), "mismatched reference") {
		t.Fatalf("import mismatch: %v", err)
	}
	if CheckoutCode(dir).IsPacked() {
		t.Fatal("activated inconsistent copy")
	}
}
