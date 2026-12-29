//go:build indicis_backend

package store

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/jmylchreest/aide/aide/pkg/code"
	idx "github.com/jmylchreest/indicis/go"
	"github.com/oklog/ulid/v2"
)

func densityPublish(t *testing.T, cs *CodeStore, batch []code.FileBatch) {
	t.Helper()
	unlock := cs.LockIndex()
	defer unlock()
	finish, err := cs.BeginChanges()
	if err != nil {
		t.Fatal(err)
	}
	err = cs.IndexFiles(batch)
	if err = errors.Join(err, finish()); err != nil {
		t.Fatal(err)
	}
}

func densitySearch(t *testing.T, cs *CodeStore, query string, opts code.SearchOptions, want int) []*CodeSearchResult {
	t.Helper()
	hits, err := cs.SearchSymbols(query, opts)
	if err != nil || len(hits) != want {
		t.Fatalf("search %q with %+v returned %d hits, want %d, err %v", query, opts, len(hits), want, err)
	}
	return hits
}

func TestPackedDensityPathBeforeTopK(t *testing.T) {
	_, cs := packedFixture(t)
	defer cs.Close()
	// More than both the normal 20-hit window and the 256-entry limit
	// on ranking boosts. Source selection must use Query.Namespaces.
	const count = 260
	batch := make([]code.FileBatch, count)
	for i := range batch {
		batch[i] = code.FileBatch{
			Path:    fmt.Sprintf("src/Group/item%03d.go", i),
			Symbols: []*code.Symbol{{Name: "Tie", Kind: code.KindMethod, Language: "go", StartLine: i + 1, EndLine: i + 1}},
		}
	}
	densityPublish(t, cs, batch)
	window := make(map[string]bool)
	for _, h := range densitySearch(t, cs, "Tie", code.SearchOptions{}, 20) {
		window[h.Symbol.FilePath] = true
	}
	// Pick an actual loser, independent of native tie ordering. Filtering
	// the first 20 hits after hydration would drop this result.
	for i, f := range batch {
		if window[f.Path] {
			continue
		}
		opts := code.SearchOptions{FilePath: fmt.Sprintf("oup/item%03d.", i), Kind: code.KindMethod, Language: "go", Limit: 1}
		h := densitySearch(t, cs, "Tie", opts, 1)[0]
		if h.Symbol.FilePath != f.Path || h.Symbol.StartLine != i+1 {
			t.Fatalf("wrong file for %+v: %+v", opts, h.Symbol)
		}
		break
	}
	opts := code.SearchOptions{FilePath: "oup/it", Limit: count}
	seen := make(map[string]bool)
	for _, h := range densitySearch(t, cs, "Tie", opts, count) {
		if seen[h.Symbol.FilePath] {
			t.Fatalf("duplicate file %q", h.Symbol.FilePath)
		}
		seen[h.Symbol.FilePath] = true
	}
	for _, f := range batch {
		if !seen[f.Path] {
			t.Fatalf("missing file %q", f.Path)
		}
	}
	densitySearch(t, cs, "BeforeChange", opts, 0)
	densitySearch(t, cs, "Tie", code.SearchOptions{FilePath: "group/"}, 0)
	densitySearch(t, cs, "Tie", code.SearchOptions{FilePath: "Group/", Kind: code.KindFunction}, 0)
	densitySearch(t, cs, "Tie", code.SearchOptions{FilePath: "Group/", Language: "c"}, 0)
}

func TestPackedDensitySparseWeights(t *testing.T) {
	record := packedRecord("file", "slot", &code.Symbol{Name: "Bare", FilePath: "weights.go"})
	for _, field := range []string{"path", "definition", "signature", "doc"} {
		if _, ok := record.Fields[field]; ok {
			t.Fatalf("unexpected stored field %q on a bare declaration", field)
		}
	}
	_, cs := packedFixture(t)
	defer cs.Close()
	densityPublish(t, cs, []code.FileBatch{{Path: "weights.go", Symbols: []*code.Symbol{
		{Name: "DocOnly", DocComment: "Needle", StartLine: 1},
		{Name: "SignatureOnly", Signature: "Needle", StartLine: 2},
		{Name: "Needle", Kind: code.KindFunction, StartLine: 3},
		{Name: "Needle", Kind: code.KindFunction, StartLine: 4, BodyStartLine: 5, EndLine: 6},
	}}})
	hits := densitySearch(t, cs, "NEEDLE", code.SearchOptions{}, 4)
	for i, h := range hits {
		if h.Symbol.StartLine != 4-i || h.Score <= 0 || (i > 0 && hits[i-1].Score != 2*h.Score) {
			t.Fatalf("rank %d returned line %d with score %g, want definition/name/signature/doc weights 8:4:2:1", i+1, h.Symbol.StartLine, h.Score)
		}
	}
}

func TestPackedDensitySlotIdentity(t *testing.T) {
	open, cs := packedFixture(t)
	reopen := func() {
		t.Helper()
		if err := cs.Close(); err != nil {
			t.Fatal(err)
		}
		next, err := open()
		if err != nil {
			t.Fatal(err)
		}
		cs = next
	}
	defer func() { cs.Close() }()
	const side = "other/side.go"
	other := packedBatch("BeforeChange", 21)
	other[0].Path = side
	densityPublish(t, cs, other)
	reopen()
	first := func(path string) storedSymbol {
		t.Helper()
		rows, err := cs.pages().storedSyms(path, cs.pages().files[path])
		if err != nil || len(rows) != 2 {
			t.Fatalf("reading %s returned %d symbols, err %v", path, len(rows), err)
		}
		return rows[0]
	}
	a, b := first("file.go"), first(side)
	if a.Slot != b.Slot || a.ID == b.ID {
		t.Fatalf("expected independent identities in a shared local slot, got %+v and %+v", a, b)
	}
	for _, s := range []storedSymbol{a, b} {
		if _, err := ulid.ParseStrict(s.ID); err != nil {
			t.Fatalf("invalid public ID %q: %v", s.ID, err)
		}
	}
	check := func(path, id string, line int) {
		t.Helper()
		s := densitySearch(t, cs, "BeforeChange", code.SearchOptions{FilePath: path}, 1)[0].Symbol
		if s.ID != id || s.FilePath != path || s.StartLine != line {
			t.Fatalf("want %q at %s:%d, got %+v", id, path, line, s)
		}
	}
	check("file.go", a.ID, 1)
	check(side, b.ID, 21)
	oldFile := cs.pages().files[side].FileID
	moved := packedBatch("BeforeChange", 31)
	moved[0].Symbols[0], moved[0].Symbols[1] = moved[0].Symbols[1], moved[0].Symbols[0]
	densityPublish(t, cs, append(moved, code.FileBatch{Path: side, Removed: true}))
	check("file.go", a.ID, 31)
	densitySearch(t, cs, "BeforeChange", code.SearchOptions{FilePath: side}, 0)
	reopen()
	check("file.go", a.ID, 31)
	replacement := packedBatch("BeforeChange", 41)
	replacement[0].Path = side
	densityPublish(t, cs, replacement)
	reopen()
	c := first(side)
	if cs.pages().files[side].FileID <= oldFile || c.ID == b.ID {
		t.Fatal("reinserted file reused a deleted identity")
	}
	if _, err := cs.packedHits([]idx.Hit{{Namespace: packedToken(oldFile), ID: packedToken(b.Slot)}}); err == nil {
		t.Fatal("stale hit unexpectedly resolved to the replacement")
	}
	check("file.go", a.ID, 31)
	check(side, c.ID, 41)
	densitySearch(t, cs, "BeforeChange", code.SearchOptions{}, 2)
}

func TestPackedDensityCatalog(t *testing.T) {
	var prev string
	for _, n := range []uint64{1, 35, 36, 37, 1295, 1296, 1 << 32, 1 << 63, ^uint64(0)} {
		token := packedToken(n)
		if token <= prev {
			t.Fatalf("key for %d sorts out of order: %q after %q", n, token, prev)
		}
		prev = token
	}
	d := packedData{files: map[string]pageInfo{
		"a": {Info: code.FileInfo{Path: "a"}, FileID: 1},
		"b": {Info: code.FileInfo{Path: "b"}, FileID: 2},
	}, nextFile: 3}
	if err := d.restorePaths(); err != nil {
		t.Fatal(err)
	}
	for _, id := range []uint64{0, 1, 3} {
		d.files["b"] = pageInfo{Info: code.FileInfo{Path: "b"}, FileID: id}
		if err := d.restorePaths(); err == nil {
			t.Fatalf("accepted invalid file ID %d", id)
		}
	}
}

// Keep independent pairs under one test directory so a test can exchange closed
// search directories without changing the open-time configuration.
func densityOpener(t *testing.T) func(string) (*CodeStore, error) {
	t.Helper()
	root := t.TempDir()

	t.Setenv("AIDE_INDICIS_POSTINGS", "1")
	t.Setenv("AIDE_INDICIS_PIPELINE", "1")

	return func(dir string) (*CodeStore, error) {
		return codeLocation(filepath.Join(root, dir), false, packedIndicis).Open()
	}
}

func TestPackedDensityPairIntegrity(t *testing.T) {
	for _, fault := range []string{"missing search", "missing primary", "foreign search"} {
		t.Run(fault, func(t *testing.T) {
			open := densityOpener(t)
			build := func(dir, name string) *CodeStore {
				t.Helper()
				cs, err := open(dir)
				if err != nil {
					t.Fatal(err)
				}
				if err = errors.Join(cs.IndexFiles(packedBatch(name, 1)), cs.Close()); err != nil {
					t.Fatal(err)
				}
				return cs
			}
			cs := build("left", "LeftName")
			dir := cs.nativeSearch().dir
			if fault == "missing primary" {
				dir = cs.pages().dir
			}
			if err := os.Rename(dir, dir+".aside"); err != nil {
				t.Fatal(err)
			}
			if fault == "foreign search" {
				// Both indexes have identical counts, local slots, namespaces
				// and generations. Only the indexed values differ.
				other := build("right", "PeerName")
				if cs.nativeSearch().gen == 0 || cs.nativeSearch().gen != other.nativeSearch().gen {
					t.Fatalf("expected equal search generations, got %d and %d", cs.nativeSearch().gen, other.nativeSearch().gen)
				}
				if err := os.Rename(other.nativeSearch().dir, dir); err != nil {
					t.Fatal(err)
				}
			}
			if reopened, err := open("left"); err == nil {
				reopened.Close()
				t.Fatalf("accepted pair with %s", fault)
			}
		})
	}
}

func TestPackedDensityEmptyStore(t *testing.T) {
	open := densityOpener(t)
	for _, dir := range []string{"untouched", "symbol-free"} {
		t.Run(dir, func(t *testing.T) {
			cs, err := open(dir)
			if err != nil {
				t.Fatal(err)
			}
			if dir == "symbol-free" {
				err = cs.IndexFiles([]code.FileBatch{{Path: "empty.go"}})
			}
			if err = errors.Join(err, cs.Close()); err != nil {
				t.Fatal(err)
			}
			cs, err = open(dir)
			if err != nil {
				t.Fatal(err)
			}
			defer cs.Close()
			if err = cs.CheckSearchIndex(); err != nil {
				t.Fatal(err)
			}
			densitySearch(t, cs, "missing", code.SearchOptions{}, 0)
		})
	}
}

func TestPackedDensityUnpublishedReads(t *testing.T) {
	open := densityOpener(t)
	cs, err := open("build")
	if err != nil {
		t.Fatal(err)
	}
	finish, err := cs.BeginChanges()
	if err != nil {
		t.Fatal(err)
	}
	if err = cs.IndexFiles(packedBatch("Fresh", 1)); err != nil {
		t.Fatal(err)
	}
	densitySearch(t, cs, "Fresh", code.SearchOptions{}, 0)
	if err = finish(); err != nil {
		t.Fatal(err)
	}
	densitySearch(t, cs, "Fresh", code.SearchOptions{}, 1)
	if err = cs.Close(); err != nil {
		t.Fatal(err)
	}
	cs, err = open("build")
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	densitySearch(t, cs, "Fresh", code.SearchOptions{}, 1)
}

func TestPackedDensityDuplicateCleanFile(t *testing.T) {
	open := densityOpener(t)
	cs, err := open("build")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = cs.BeginChanges(); err != nil {
		t.Fatal(err)
	}
	if err = cs.IndexFiles(packedBatch("First", 1)); err != nil {
		cs.Close()
		t.Fatal(err)
	}
	if err = cs.IndexFiles(packedBatch("Second", 7)); err == nil {
		t.Error("accepted the same file twice in an unpublished build")
	}
	if err = cs.Close(); err == nil {
		t.Error("published a failed build")
	}
	if reopened, err := open("build"); err == nil {
		reopened.Close()
		t.Fatal("reopened a failed build")
	}
}

func TestPackedDensityReusedPublicID(t *testing.T) {
	open, cs := packedFixture(t)
	before := densitySearch(t, cs, "BeforeChange", code.SearchOptions{}, 1)[0].Symbol
	batch := packedBatch("Renamed", 8)
	batch[0].Symbols[0].ID = before.ID
	densityPublish(t, cs, batch)
	if err := cs.Close(); err != nil {
		t.Fatal(err)
	}
	cs, err := open()
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	densitySearch(t, cs, "BeforeChange", code.SearchOptions{}, 0)
	after := densitySearch(t, cs, "Renamed", code.SearchOptions{}, 1)[0].Symbol
	if after.ID != before.ID || after.StartLine != 8 || after.FilePath != "file.go" {
		t.Fatalf("replacement lost public identity or coordinates: %+v", after)
	}
	refs, err := cs.GetFileReferences("file.go")
	if err != nil || len(refs) != 1 || refs[0].FilePath != "file.go" || batch[0].References[0].FilePath != "file.go" {
		t.Fatalf("reference lost its path: %+v, %v", refs, err)
	}
}

func TestPackedDensityInterleavedHits(t *testing.T) {
	_, cs := packedFixture(t)
	defer cs.Close()
	other := packedBatch("Elsewhere", 20)
	other[0].Path = "other.go"
	densityPublish(t, cs, other)
	a := packedToken(cs.pages().files["file.go"].FileID)
	b := packedToken(cs.pages().files["other.go"].FileID)
	hits := []idx.Hit{{Namespace: a, ID: "a2"}, {Namespace: b, ID: "a1"}, {Namespace: a, ID: "a1"}}
	got, err := cs.packedHits(hits)
	if err != nil || len(got) != 3 || got[0].Name != "Stationary" || got[1].Name != "Elsewhere" || got[2].Name != "BeforeChange" {
		t.Fatalf("interleaved native hits changed order: %v, %v", got, err)
	}
	for _, bad := range []string{"", "a0", "b1", "a01", "a2", "a3"} {
		hits[2].ID = bad
		if got, err := cs.packedHits(hits); err == nil || len(got) > 0 {
			t.Fatalf("accepted missing, invalid or duplicate key %q: %v, %v", bad, got, err)
		}
	}
}
