package codeindex

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/jmylchreest/aide/aide/pkg/code"
	"github.com/jmylchreest/aide/aide/pkg/grammar"
)

func TestWatcherChangeSet(t *testing.T) {
	root := t.TempDir()
	cs := openStore(t)
	parser := code.NewParser(grammar.NewCompositeLoader())
	defer parser.Close()
	ctx := context.Background()
	var paths []string
	for i := 0; i < 70; i++ {
		name := fmt.Sprintf("f%d.go", i)
		paths = append(paths, name)
		put(t, root, name, fmt.Sprintf("package p\nfunc Stable%d(){ retained() }\nfunc Old%d(){ old() }\n", i, i))
	}
	apply := func(paths []string) Result {
		r, e := ApplyChanges(ctx, cs, parser, root, paths)
		if e != nil {
			t.Fatal(e)
		}
		return r
	}
	if r := apply(paths); r.Indexed != 70 {
		t.Fatal(r)
	}
	before, e := cs.GetFileInfo("f0.go")
	if e != nil || len(before.SymbolIDs) != 2 {
		t.Fatal(before, e)
	}
	refs, e := cs.GetFileReferences("f0.go")
	if e != nil || len(refs) != 2 {
		t.Fatal(refs, e)
	}
	var keep string
	for _, ref := range refs {
		if ref.SymbolName == "retained" {
			keep = ref.ID
		}
	}
	if keep == "" {
		t.Fatal(refs)
	}
	if e = os.Remove(filepath.Join(root, "f1.go")); e != nil {
		t.Fatal(e)
	}
	if e = os.Rename(filepath.Join(root, "f2.go"), filepath.Join(root, "new.go")); e != nil {
		t.Fatal(e)
	}
	put(t, root, "f0.go", "package p\nfunc Stable0(){ retained() }\nfunc NewZero(){ fresh() }\n")
	paths = append(paths, "f0.go", "new.go")
	if r := apply(paths); r.Indexed != 2 || r.Removed != 2 || r.Skipped != 67 {
		t.Fatal(r)
	}
	after, e := cs.GetFileInfo("f0.go")
	if e != nil || len(after.SymbolIDs) != 2 || after.SymbolIDs[0] != before.SymbolIDs[0] || after.SymbolIDs[1] == before.SymbolIDs[1] {
		t.Fatal(after, e)
	}
	if _, e = cs.GetReference(keep); e != nil {
		t.Fatal(e)
	}
	for _, name := range []string{"f1.go", "f2.go"} {
		if _, e = cs.GetFileInfo(name); e == nil {
			t.Fatal(name)
		}
		if refs, e = cs.GetFileReferences(name); e != nil || len(refs) != 0 {
			t.Fatal(name, refs, e)
		}
	}
	for q, n := range map[string]int{"NewZero": 1, "Old0": 0} {
		hits, e := cs.SearchSymbols(q, code.SearchOptions{Limit: 10})
		if e != nil || len(hits) != n {
			t.Fatal(q, hits, e)
		}
	}
	if r := apply([]string{"f0.go", "new.go"}); r.Skipped != 2 || r.Indexed != 0 {
		t.Fatal(r)
	}
}

func TestWatcherRuleChanges(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, ".git"), 0700); err != nil {
		t.Fatal(err)
	}
	cs := openStore(t)
	parser := code.NewParser(grammar.NewCompositeLoader())
	defer parser.Close()
	apply := func(paths ...string) {
		t.Helper()
		if _, err := ApplyChanges(context.Background(), cs, parser, root, paths); err != nil {
			t.Fatal(err)
		}
	}
	rule := "sub/.gitignore"
	source := filepath.FromSlash("sub/hidden/file.go")
	if err := os.MkdirAll(filepath.Dir(filepath.Join(root, source)), 0700); err != nil {
		t.Fatal(err)
	}
	put(t, root, source, "package p\nfunc Visible(){}")
	put(t, root, rule, "hidden/\n!hidden/file.go\n")
	apply(rule, source)
	if f, _ := cs.GetFileInfo(source); f != nil {
		t.Fatal("indexed below a pruned directory")
	}
	put(t, root, rule, "")
	apply(rule)
	if f, e := cs.GetFileInfo(source); e != nil || f == nil {
		t.Fatal("newly visible file missing", e)
	}
	put(t, root, rule, "hidden/\n")
	apply(rule)
	if f, _ := cs.GetFileInfo(source); f != nil {
		t.Fatal("stale file after ignore change")
	}
}

func TestWatcherFinalStateAfterAtomicSave(t *testing.T) {
	root := t.TempDir()
	cs := openStore(t)
	parser := code.NewParser(grammar.NewCompositeLoader())
	defer parser.Close()
	apply := func(wantIndexed, wantRemoved int) {
		t.Helper()
		r, err := ApplyChanges(t.Context(), cs, parser, root, []string{"item.go", filepath.Join(root, "item.go")})
		if err != nil || r.Indexed != wantIndexed || r.Removed != wantRemoved {
			t.Fatalf("apply = %+v, %v", r, err)
		}
	}
	put(t, root, "item.go", "package p\nfunc Before(){ oldCall() }\n")
	apply(1, 0)
	if err := os.Remove(filepath.Join(root, "item.go")); err != nil {
		t.Fatal(err)
	}
	const after = "package p\nfunc After(){ newCall() }\n"
	put(t, root, "item.go", after)
	apply(1, 0)
	info, err := cs.GetFileInfo("item.go")
	if err != nil || info.ContentHash != code.ContentHash([]byte(after)) || info.ParserFingerprint == "" || info.SizeBytes != int64(len(after)) || len(info.SymbolIDs) != 1 {
		t.Fatalf("stale metadata %+v, %v", info, err)
	}
	if refs, err := cs.GetFileReferences("item.go"); err != nil || len(refs) != 1 || refs[0].SymbolName != "newCall" {
		t.Fatalf("replacement references %v, %v", refs, err)
	}
	if err := os.Remove(filepath.Join(root, "item.go")); err != nil {
		t.Fatal(err)
	}
	apply(0, 1)
	if info, err := cs.GetFileInfo("item.go"); info != nil || err == nil {
		t.Fatalf("deleted metadata %+v, %v", info, err)
	}
	if refs, err := cs.GetFileReferences("item.go"); err != nil || len(refs) != 0 {
		t.Fatalf("stale references %v, %v", refs, err)
	}
	for _, q := range []string{"Before", "After"} {
		if hits, err := cs.SearchSymbols(q, code.SearchOptions{}); err != nil || len(hits) != 0 {
			t.Fatalf("stale search %q returned %v, %v", q, hits, err)
		}
	}
}

func TestAliasToRootDoesNotSweepCheckout(t *testing.T) {
	root := t.TempDir()
	if err := os.Symlink(".", filepath.Join(root, "alias")); err != nil {
		t.Skip(err)
	}
	s := &recordingStore{old: []string{"unrelated.go"}}
	r, err := Run(t.Context(), s, nil, root, []string{"alias"}, false, nil, nil)
	if err != nil || r.Removed != 0 || s.began != 0 {
		t.Fatalf("partial walk swept checkout %+v, %v", r, err)
	}
}
