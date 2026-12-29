//go:build indicis_backend

package store

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jmylchreest/aide/aide/pkg/code"
	idx "github.com/jmylchreest/indicis/go"
)

func rangeScratch(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("TMPDIR", dir)
	t.Cleanup(func() {
		files, err := filepath.Glob(filepath.Join(dir, "aide-primary-*"))
		if err != nil || len(files) != 0 {
			t.Errorf("staging files left behind %v, err %v", files, err)
		}
	})
}

func TestPackedRangeQueue(t *testing.T) {
	rangeScratch(t)
	var d packedData
	defer func() { d.parts.close() }()
	// A shorter replacement queues the old trailing pages as deletes.
	n, err := d.put("references", "x#y.go", []string{"new"}, 3)
	if err != nil || n != 1 || d.parts != nil || len(d.buffered) != 3 {
		t.Fatalf("small replacement produced %d pages and %d buffered edits, err %v", n, len(d.buffered), err)
	}
	for i, edit := range d.buffered {
		if edit.Key != key5("references", "x#y.go", i) || (len(edit.Value) > 0) != (i == 0) {
			t.Fatalf("unexpected edit at %d: %+v", i, edit)
		}
	}

	// Retain the original sequence independently of the queue. Within
	// each routing root both inserts and deletes must stay in that order.
	want := slices.Clone(d.buffered)
	for i := 0; i < primaryBatchBytes/span+3; i++ {
		edit := primaryEdit{Key: key5("symbols", "a.go", i), Value: bytes.Repeat([]byte{byte(i)}, span)}
		if err := d.queuePage(edit.Key, edit.Value); err != nil {
			t.Fatal(err)
		}
		want = append(want, edit)
	}
	tail := key5("symbols", "old.go", 7)
	if err := d.queuePage(tail, nil); err != nil {
		t.Fatal(err)
	}
	want = append(want, primaryEdit{Key: tail})
	if len(d.buffered) != 0 || len(d.parts) < 2 {
		t.Fatalf("expected spill, got %d buffered and %d roots", len(d.buffered), len(d.parts))
	}
	var roots [32][]primaryEdit
	for _, edit := range want {
		root, err := idx.RangeRoot(edit.Key)
		if err != nil {
			t.Fatal(err)
		}
		roots[root] = append(roots[root], edit)
	}
	want = slices.Concat(roots[:]...)
	seen := 0
	err = d.parts.drain(func(got primaryEdit) error {
		if seen >= len(want) || got.Key != want[seen].Key || !bytes.Equal(got.Value, want[seen].Value) {
			return fmt.Errorf("out-of-order or damaged edit %d for %v", seen, got.Key)
		}
		seen++
		return nil
	})
	if err != nil || seen != len(want) || len(d.parts) != 0 {
		t.Fatalf("drained %d of %d edits, %d roots remain, err %v", seen, len(want), len(d.parts), err)
	}
}

func TestPackedRangeFailure(t *testing.T) {
	for _, fault := range []string{"emit", "truncate", "extend", "alter"} {
		t.Run(fault, func(t *testing.T) {
			rangeScratch(t)
			parts := make(rangeFiles)
			payload := []byte("intact-payload")
			for i := range 32 {
				if err := parts.append(primaryEdit{Key: key5("symbols", "f", i), Value: payload}); err != nil {
					t.Fatal(err)
				}
			}
			if len(parts) < 2 {
				t.Fatal("expected multiple roots for cleanup test")
			}
			if fault != "emit" {
				for _, p := range parts {
					if err := p.buf.Flush(); err != nil {
						t.Fatal(err)
					}
					data, err := os.ReadFile(p.file.Name())
					if err != nil {
						t.Fatal(err)
					}
					switch fault {
					case "truncate":
						err = p.file.Truncate(int64(len(data) - 1))
					case "extend":
						_, err = p.file.WriteAt([]byte{1}, int64(len(data)))
					case "alter":
						// Same length and valid Gob. The checksum must catch it.
						_, err = p.file.WriteAt([]byte{'X'}, int64(bytes.Index(data, payload)))
					}
					if err != nil {
						t.Fatal(err)
					}
					break
				}
			}
			injected := errors.New("injected submission failure")
			err := parts.drain(func(primaryEdit) error {
				if fault == "emit" {
					return injected
				}
				return nil
			})
			if err == nil || len(parts) != 0 {
				t.Fatalf("expected failed drain and cleanup, got err %v, %d roots", err, len(parts))
			}
			if fault == "emit" && !errors.Is(err, injected) {
				t.Fatalf("lost submission failure: %v", err)
			}
			if fault == "alter" && !strings.Contains(err.Error(), "changed during staging") {
				t.Fatalf("expected a checksum mismatch: %v", err)
			}
		})
	}
}

func TestPackedRangeShrink(t *testing.T) {
	open, cs := packedFixture(t)
	rangeScratch(t)
	defer func() { cs.Close() }()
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
	// Keep the compressed file over one submission with reproducible
	// high-entropy context. Reading it also spans multiple lookup batches.
	rng := rand.NewChaCha8([32]byte{1})
	buf := make([]byte, 18000)
	big := code.FileBatch{Path: "big.go"}
	for i := range 256 {
		if _, err := io.ReadFull(rng, buf); err != nil {
			t.Fatal(err)
		}
		big.References = append(big.References, &code.Reference{
			SymbolName: "Call", Line: i + 1, Kind: code.RefKindCall, Context: base64.StdEncoding.EncodeToString(buf),
		})
	}
	densityPublish(t, cs, []code.FileBatch{big})
	reopen()
	old := cs.pages().files[big.Path].RC
	if (old-1)*span <= primaryBatchBytes {
		t.Fatalf("fixture only produced %d pages", old)
	}
	refs, err := cs.GetFileReferences(big.Path)
	if err != nil || len(refs) != len(big.References) {
		t.Fatalf("got %d large-file references, err %v", len(refs), err)
	}
	for i, ref := range refs {
		if ref.Line != i+1 || ref.Context != big.References[i].Context {
			t.Fatalf("wrong reference %d after reopen", i)
		}
	}

	// Force the deletes through the spill path by writing another large
	// file in the same update. A catalog count alone cannot detect orphans.
	small := code.FileBatch{Path: big.Path, References: []*code.Reference{{SymbolName: "Only", Line: 9}}}
	big.Path = "other.go"
	densityPublish(t, cs, []code.FileBatch{small, big})
	reopen()
	refs, err = cs.GetFileReferences(small.Path)
	if err != nil || len(refs) != 1 || refs[0].SymbolName != "Only" || cs.pages().files[small.Path].RC != 1 {
		t.Fatalf("wrong replacement after reopen, %d references, err %v", len(refs), err)
	}
	var keys []idx.Key
	for i := 1; i < old; i++ {
		keys = append(keys, key5("references", small.Path, i))
	}
	for chunk := range slices.Chunk(keys, 64) {
		values, gen, err := cs.pages().reader.LookupBytes(packedContext, chunk, "data")
		if err != nil || gen != cs.pages().gen || len(values) != len(chunk) {
			t.Fatalf("checking tail pages at generation %d: %v", gen, err)
		}
		for i, value := range values {
			if value.Found {
				t.Fatalf("orphan page %v after shrink", chunk[i])
			}
		}
	}
}
