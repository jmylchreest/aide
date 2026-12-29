//go:build indicis_backend

package codeindex

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/jmylchreest/aide/aide/pkg/code"
	"github.com/jmylchreest/aide/aide/pkg/config"
	"github.com/jmylchreest/aide/aide/pkg/grammar"
	"github.com/jmylchreest/aide/aide/pkg/store"
)

// Use the same checkout and real parser across all modes. Each profile
// must start empty, handle removals, reopen and survive switching back.
func TestIndicisCheckoutLifecycle(t *testing.T) {
	root, dir := t.TempDir(), t.TempDir()
	old := config.Get()
	defer config.Set(old)
	ctx := context.Background()
	parser := code.NewParser(grammar.NewCompositeLoader())
	defer parser.Close()
	selectStore := func(mode string) store.CodeLocation {
		t.Helper()
		cfg := *old
		cfg.Code.ExperimentalBackend = mode
		cfg.Code.ExperimentalCompactRefs = false
		config.Set(&cfg)
		return store.CheckoutCode(dir)
	}
	open := func(loc store.CodeLocation) *store.CodeStore {
		t.Helper()
		s, err := loc.Open()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = s.Close() })
		return s
	}
	check := func(s *store.CodeStore, name string, n int) {
		t.Helper()
		got, err := s.SearchSymbols(name, code.SearchOptions{Limit: 10})
		if err != nil || len(got) != n || (n > 0 && got[0].Symbol.Name != name) {
			t.Fatalf("search %s: %v %v", name, got, err)
		}
	}
	for i, mode := range []string{"", "bolt-indicis", "indicis"} {
		loc := selectStore(mode)
		cs := open(loc)
		if stats, err := cs.Stats(); err != nil || stats.Files != 0 {
			t.Fatalf("initial %q stats %+v %v", mode, stats, err)
		}
		for n := range 40 {
			put(t, root, fmt.Sprintf("f%d.go", n), fmt.Sprintf("package p\nfunc Entry%d(){ shared() }\n", n))
		}
		res, err := Run(ctx, cs, parser, root, nil, false, nil, nil)
		if err != nil || res.Indexed != 40 {
			t.Fatalf("build %q: %+v %v", mode, res, err)
		}
		check(cs, "Entry39", 1)
		if err := os.Remove(filepath.Join(root, "f39.go")); err != nil {
			t.Fatal(err)
		}
		updated := fmt.Sprintf("Revised%d", i)
		put(t, root, "f2.go", fmt.Sprintf("package p\nfunc %s(){ changed() }\n", updated))
		res, err = ApplyChanges(ctx, cs, parser, root, []string{"f39.go", "f2.go", "f2.go", "f3.go"})
		if err != nil || res.Removed != 1 || res.Indexed != 1 {
			t.Fatalf("apply %q: %+v %v", mode, res, err)
		}
		if err = cs.Close(); err != nil {
			t.Fatal(err)
		}
		cs = open(loc)
		check(cs, "Entry39", 0)
		check(cs, updated, 1)
		if err = cs.CheckSearchIndex(); err != nil {
			t.Fatal(err)
		}
		res, err = Run(ctx, cs, parser, root, nil, false, nil, nil)
		if err != nil || res.Skipped != 39 || res.Indexed != 0 {
			t.Fatalf("reopen %q: %+v %v", mode, res, err)
		}
		if err = cs.Close(); err != nil {
			t.Fatal(err)
		}
	}
	for i, mode := range []string{"", "bolt-indicis", "indicis"} {
		cs := open(selectStore(mode))
		check(cs, fmt.Sprintf("Revised%d", i), 1)
		if err := cs.Clear(); err != nil {
			t.Fatal(err)
		}
		if err := cs.Close(); err != nil {
			t.Fatal(err)
		}
		cs = open(selectStore(mode))
		if stats, err := cs.Stats(); err != nil || stats.Files != 0 || stats.Symbols != 0 || stats.References != 0 {
			t.Fatalf("clear %q: %+v %v", mode, stats, err)
		}
		check(cs, fmt.Sprintf("Revised%d", i), 0)
	}
}
