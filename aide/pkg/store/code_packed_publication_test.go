//go:build indicis_backend

package store

import (
	"errors"
	"fmt"
	"os"

	"testing"
	"time"

	"github.com/jmylchreest/aide/aide/pkg/code"
)

func packedFixture(t *testing.T) (func() (*CodeStore, error), *CodeStore) {
	t.Helper()
	root := t.TempDir()

	t.Setenv("AIDE_INDICIS_POSTINGS", "1")
	t.Setenv("AIDE_INDICIS_PIPELINE", "1")

	open := func() (*CodeStore, error) {
		return codeLocation(root, false, packedIndicis).Open()
	}
	cs, err := open()
	if err != nil {
		t.Fatal(err)
	}
	if err = cs.IndexFiles(packedBatch("BeforeChange", 1)); err != nil {
		t.Fatal(err)
	}
	if err = cs.Close(); err != nil {
		t.Fatal(err)
	}
	cs, err = open()
	if err != nil {
		t.Fatal(err)
	}
	return open, cs
}

func packedBatch(name string, line int) []code.FileBatch {
	return []code.FileBatch{{Path: "file.go", ContentHash: fmt.Sprint(line), Symbols: []*code.Symbol{
		{Name: name, Kind: "function", StartLine: line, EndLine: line + 2},
		{Name: "Stationary", Kind: "function", StartLine: line + 3, EndLine: line + 4},
	}, References: []*code.Reference{{SymbolName: name, Kind: "call", Line: line + 1}}}}
}

func packedCheck(cs *CodeStore, name, absent string, line int) error {
	for query, want := range map[string]int{name: line, "Stationary": line + 3, absent: 0} {
		got, err := cs.SearchSymbols(query, code.SearchOptions{Limit: 10})
		if err != nil {
			return err
		}
		if want == 0 && len(got) == 0 {
			continue
		}
		if want == 0 || len(got) != 1 || got[0].Symbol.Name != query || got[0].Symbol.StartLine != want {
			return fmt.Errorf("%s at %d expected, got %v", query, want, got)
		}
	}
	refs, err := cs.GetFileReferences("file.go")
	if err != nil || len(refs) != 1 || refs[0].SymbolName != name || refs[0].Line != line+1 {
		return fmt.Errorf("wrong references for %s: %v %v", name, refs, err)
	}
	rows, err := cs.GetFileSymbols("file.go")
	if err != nil || len(rows) != 2 || rows[0].StartLine != line || rows[1].StartLine != line+3 {
		return fmt.Errorf("wrong primary for %s: %v %v", name, rows, err)
	}
	return nil
}

func TestPackedPairedPublication(t *testing.T) {
	open, cs := packedFixture(t)
	unlock := cs.LockIndex()
	finish, err := cs.BeginChanges()
	if err != nil {
		t.Fatal(err)
	}
	if err = cs.IndexFiles(packedBatch("AfterChange", 7)); err != nil {
		t.Fatal(err)
	}
	if err = packedCheck(cs, "BeforeChange", "AfterChange", 1); err != nil {
		t.Fatal(err)
	}
	phases := make(chan string, 2)
	cs.pages().checkpoint = func(phase string) error {
		phases <- phase
		done := make(chan error, 1)
		go func() {
			if phase == "prepared" {
				done <- packedCheck(cs, "BeforeChange", "AfterChange", 1)
			} else {
				done <- packedCheck(cs, "AfterChange", "BeforeChange", 7)
			}
		}()
		select {
		case err := <-done:
			return err
		case <-time.After(30 * time.Second):
			return fmt.Errorf("search blocked at %s", phase)
		}
	}
	err = finish()
	unlock()
	if err != nil {
		t.Fatal(err)
	}
	if len(phases) != 2 || <-phases != "prepared" || <-phases != "swapped" {
		t.Fatal("missed barrier")
	}
	if err = cs.Close(); err != nil {
		t.Fatal(err)
	}
	cs, err = open()
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	if err = packedCheck(cs, "AfterChange", "BeforeChange", 7); err != nil {
		t.Fatal(err)
	}
}

func TestPackedPrimaryOnly(t *testing.T) {
	open, cs := packedFixture(t)
	unlock := cs.LockIndex()
	finish, err := cs.BeginChanges()
	if err != nil {
		t.Fatal(err)
	}
	reader := cs.nativeSearch().reader
	old, err := cs.GetFileSymbols("file.go")
	if err != nil {
		t.Fatal(err)
	}
	if err = cs.IndexFiles(packedBatch("BeforeChange", 56)); err != nil {
		t.Fatal(err)
	}
	if err = packedCheck(cs, "BeforeChange", "AfterChange", 1); err != nil {
		t.Fatal(err)
	}
	if cs.nativeSearch().dirty || cs.nativeSearch().changes != 0 {
		t.Fatal("line move rewrote search")
	}
	err = finish()
	unlock()
	if err != nil {
		t.Fatal(err)
	}
	if reader == nil || cs.nativeSearch().reader != reader {
		t.Fatal("replaced identical search index")
	}
	if err = packedCheck(cs, "BeforeChange", "AfterChange", 56); err != nil {
		t.Fatal(err)
	}
	if err = cs.Close(); err != nil {
		t.Fatal(err)
	}
	cs, err = open()
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	a, err := cs.GetFileSymbols("file.go")
	if err != nil || len(a) != len(old) || a[0].ID != old[0].ID || a[0].StartLine != 56 {
		t.Fatal(a, err)
	}
}

func TestPackedPreparationFailure(t *testing.T) {
	open, cs := packedFixture(t)
	unlock := cs.LockIndex()
	finish, err := cs.BeginChanges()
	if err != nil {
		t.Fatal(err)
	}
	if err = cs.IndexFiles(packedBatch("AfterChange", 7)); err != nil {
		t.Fatal(err)
	}
	failed := errors.New("injected pre-swap failure")
	cs.pages().checkpoint = func(string) error { return failed }
	err = finish()
	unlock()
	if !errors.Is(err, failed) {
		t.Fatal(err)
	}
	if err = packedCheck(cs, "BeforeChange", "AfterChange", 1); err != nil {
		t.Fatal(err)
	}
	if _, err = cs.BeginChanges(); err == nil {
		t.Fatal("allowed another update through a failed writer")
	}
	if err = cs.Close(); err == nil {
		t.Fatal("silently closed partial publication")
	}
	if _, err = os.Stat(cs.pages().dir + ".incomplete"); err != nil {
		t.Fatal(err)
	}
	if _, err = open(); err == nil {
		t.Fatal("reopened incomplete pair")
	}
}

func TestPackedDelta(t *testing.T) {
	for _, tt := range []struct {
		name                string
		old, now            []code.Symbol
		reused, remove, add int
	}{
		{"moved", []code.Symbol{{StartLine: 3}}, []code.Symbol{{StartLine: 8, Complexity: 3}}, 1, 0, 0},
		{"type definition", []code.Symbol{{Kind: code.KindType, StartLine: 1, EndLine: 1}}, []code.Symbol{{Kind: code.KindType, StartLine: 2, EndLine: 3}}, 0, 1, 1},
		{"signature", []code.Symbol{{Signature: "old"}}, []code.Symbol{{Signature: "new"}}, 0, 1, 1},
		{"duplicate old", []code.Symbol{{StartLine: 1}, {StartLine: 3}}, []code.Symbol{{StartLine: 7}}, 0, 2, 1},
		{"duplicate new", []code.Symbol{{StartLine: 1}}, []code.Symbol{{StartLine: 2}, {StartLine: 3}}, 0, 1, 2},
		{"exact first", []code.Symbol{{StartLine: 1}, {StartLine: 3}}, []code.Symbol{{StartLine: 7}, {StartLine: 1}}, 1, 0, 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var prev, cur, upserts []*code.Symbol
			var del []string
			for i, s := range tt.old {
				s.FilePath = "a"
				s.ID = fmt.Sprint(i)
				prev = append(prev, &s)
			}
			for _, s := range tt.now {
				cur = append(cur, &s)
			}
			n := packedSearchDelta("a", prev, cur, &del, &upserts)
			if n != tt.reused || len(del) != tt.remove || len(upserts) != tt.add {
				t.Fatal(n, del, upserts)
			}
			if tt.name == "exact first" && (cur[0].ID != "1" || cur[1].ID != "0") {
				t.Fatal("exact match lost")
			}
			if tt.name == "moved" && (cur[0].ID != "0" || cur[0].StartLine != 8 || cur[0].Complexity != 3) {
				t.Fatal("stale symbol")
			}
		})
	}
}

func TestPackedReadersAcrossUpdates(t *testing.T) {
	_, cs := packedFixture(t)
	defer cs.Close()
	stop := make(chan struct{})
	done := make(chan error, 1)
	ready := make(chan struct{})
	go func() {
		defer close(done)
		first := true
		for {
			select {
			case <-stop:
				return
			default:
			}
			hits, err := cs.SearchSymbols("Stationary", code.SearchOptions{Limit: 10})
			if err != nil || len(hits) != 1 || hits[0].Symbol.Name != "Stationary" || hits[0].Symbol.StartLine%10 != 4 {
				done <- fmt.Errorf("search crossed generations: %v %v", hits, err)
				return
			}
			rows, err := cs.ListAllSymbols(-1)
			// Public lists use stable ID order. A renamed row may get a new
			// ID after the retained Stationary row in a later generation.
			if len(rows) == 2 && rows[0].Name == "Stationary" {
				rows[0], rows[1] = rows[1], rows[0]
			}
			if err != nil || len(rows) != 2 || rows[1].Name != "Stationary" || rows[1].StartLine != rows[0].StartLine+3 || rows[0].StartLine%10 != 1 {
				done <- fmt.Errorf("primary crossed generations: %v %v", rows, err)
				return
			}
			if first {
				close(ready)
				first = false
			}
		}
	}()
	defer func() {
		close(stop)
		if err := <-done; err != nil {
			t.Error(err)
		}
	}()
	select {
	case <-ready:
	case err := <-done:
		t.Fatal(err)
	}
	for i, name := range []string{"BeforeChange", "AfterChange", "BeforeChange"} {
		unlock := cs.LockIndex()
		finish, err := cs.BeginChanges()
		if err == nil {
			err = cs.IndexFiles(packedBatch(name, 11+10*i))
			err = errors.Join(err, finish())
		}
		unlock()
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := packedCheck(cs, "BeforeChange", "AfterChange", 31); err != nil {
		t.Fatal(err)
	}
}
