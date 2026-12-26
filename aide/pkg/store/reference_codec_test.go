package store

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jmylchreest/aide/aide/pkg/code"
	bolt "go.etcd.io/bbolt"
)

func TestCompactReferenceRoundTrip(t *testing.T) {
	want := code.Reference{ID: "key", FilePath: "日本語/a.go", Kind: "custom", Line: -12, Column: 123456, Context: strings.Repeat("a\x00", 140), Language: "go", SymbolName: "λ", CreatedAt: time.Date(2025, 7, 1, 3, 2, 1, 987654321, time.FixedZone("test", 19800))}
	data, err := encodeReference(&want)
	if err != nil {
		t.Fatal(err)
	}
	var got code.Reference
	for n := 0; n < len(data); n++ {
		if decodeReference(want.ID, data[:n], &got) == nil {
			t.Fatalf("accepted prefix length %d", n)
		}
	}
	if err := decodeReference(want.ID, data, &got); err != nil {
		t.Fatal(err)
	}
	clear(data)
	if !got.CreatedAt.Equal(want.CreatedAt) || got.CreatedAt.Format(time.RFC3339Nano) != want.CreatedAt.Format(time.RFC3339Nano) {
		t.Fatal("timestamp changed")
	}
	got.CreatedAt = want.CreatedAt
	if got != want {
		t.Fatalf("round trip %+v", got)
	}
}

func TestMixedReferenceStore(t *testing.T) {
	root := t.TempDir()
	open := func() *CodeStore {
		s, err := NewCodeStore(filepath.Join(root, "index.db"), filepath.Join(root, "search.bleve"))
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	s := open()
	batch := code.FileBatch{Path: "a.go", ContentHash: "hash", ParserFingerprint: "fp", References: []*code.Reference{
		{ID: "a", SymbolName: "call", Kind: "call", Line: 1}, {ID: "b", SymbolName: "call", Kind: "call", Line: 2},
	}}
	if err := s.IndexFiles([]code.FileBatch{batch}); err != nil {
		t.Fatal(err)
	}
	legacy, err := json.Marshal(batch.References[0])
	if err != nil {
		t.Fatal(err)
	}
	if err := s.db.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket(BucketReferences)
		if b.Get([]byte("b"))[0] != compactReference {
			t.Fatal("missing compact row")
		}
		return b.Put([]byte("a"), legacy)
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s = open()
	defer s.Close()
	for _, r := range batch.References {
		got, err := s.GetReference(r.ID)
		if err != nil || got.ID != r.ID || got.Line != r.Line || !got.CreatedAt.Equal(r.CreatedAt) {
			t.Fatalf("get %v %v", got, err)
		}
	}
	check := func(rows []*code.Reference, err error) {
		t.Helper()
		if err != nil || len(rows) != 2 || rows[0].ID != "a" || rows[1].ID != "b" {
			t.Fatalf("rows %v %v", rows, err)
		}
	}
	check(s.ListAllReferences(-1))
	check(s.GetFileReferences("a.go"))
	check(s.SearchReferences(code.ReferenceSearchOptions{SymbolName: "call", Kind: "call"}))
	seed, err := s.SeedFile("a.go", "hash", "fp")
	if err != nil || len(seed.References) != 2 || seed.References[0].ID != "" || seed.References[1].ID != "" {
		t.Fatalf("seed %+v %v", seed, err)
	}
	batch.References = nil
	if err := s.IndexFiles([]code.FileBatch{batch}); err != nil {
		t.Fatal(err)
	}
	if refs, err := s.SearchReferences(code.ReferenceSearchOptions{SymbolName: "call"}); err != nil || len(refs) != 0 {
		t.Fatalf("stale references %v %v", refs, err)
	}
}

func BenchmarkReferenceCodec(b *testing.B) {
	r := code.Reference{ID: "01MASJJP9SXAZ83GFTBN9CVPS7", FilePath: "drivers/net/example.c", Kind: "call", SymbolName: "schedule", Line: 1452, Column: 8, Context: "schedule();", Language: "c", CreatedAt: time.Now()}
	for _, format := range []string{"json", "compact"} {
		encode := func() ([]byte, error) {
			if format == "json" {
				return json.Marshal(&r)
			}
			return encodeReference(&r)
		}
		data, err := encode()
		if err != nil {
			b.Fatal(err)
		}
		b.Run(format+"/encode", func(b *testing.B) {
			for b.Loop() {
				if _, err := encode(); err != nil {
					b.Fatal(err)
				}
			}
			b.ReportMetric(float64(len(data)), "bytes/row")
		})
		b.Run(format+"/decode", func(b *testing.B) {
			for b.Loop() {
				var out code.Reference
				if err := decodeReference(r.ID, data, &out); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
