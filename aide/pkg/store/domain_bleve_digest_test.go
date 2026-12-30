package store

import (
	"bytes"
	"path/filepath"
	"testing"

	"github.com/blevesearch/bleve/v2"
)

func TestBleveSourceFingerprint(t *testing.T) {
	// Start with the old layout and update just one document.
	path := filepath.Join(t.TempDir(), "search.bleve")
	mapping, err := domainMapping("memory")
	if err != nil {
		t.Fatal(err)
	}
	idx, err := bleve.New(path, mapping)
	if err != nil {
		t.Fatal(err)
	}
	b := &bleveDomain{index: idx, domain: "memory"}
	defer func() {
		if b.index != nil {
			_ = b.Close()
		}
	}()
	legacy := idx.NewBatch()
	for _, id := range []string{"keep", "replace"} {
		if err := legacy.Index(id, map[string]string{"content": "original"}); err != nil {
			t.Fatal(err)
		}
		legacy.SetInternal(digestKey(id), []byte("old"))
	}
	if err := idx.Batch(legacy); err != nil {
		t.Fatal(err)
	}
	binary := bytes.Repeat([]byte{0x00, 0xff, 0x41, 0x80}, 8)
	if err := b.Apply([]domainDocument{
		{ID: "replace", Fields: map[string]string{"content": "updated"}, Data: binary},
		{ID: "add", Fields: map[string]string{"content": "created"}, Data: []byte("hiddenfingerprint")},
	}, nil); err != nil {
		t.Fatal(err)
	}
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	b.index, err = bleve.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"replace", "add"} {
		if got, err := b.index.GetInternal(digestKey(id)); err != nil || got != nil {
			t.Fatalf("old internal key %q: %x, %v", id, got, err)
		}
	}
	got, err := b.Lookup([]string{"keep", "replace", "missing", "add"})
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range [][]byte{[]byte("old"), binary, nil, []byte("hiddenfingerprint")} {
		if !bytes.Equal(got[i], want) {
			t.Fatalf("fingerprint %d: got %x, want %x", i, got[i], want)
		}
	}
	for _, field := range []string{"", digestField} {
		q := bleve.NewTermQuery("hiddenfingerprint")
		q.SetField(field)
		result, err := b.index.Search(bleve.NewSearchRequest(q))
		if err != nil {
			t.Fatal(err)
		}
		if result.Total != 0 {
			t.Fatalf("fingerprint searchable via field %q", field)
		}
	}
	if err := b.Apply(nil, []string{"keep", "add"}); err != nil {
		t.Fatal(err)
	}
	got, err = b.Lookup([]string{"keep", "add"})
	if err != nil || got[0] != nil || got[1] != nil {
		t.Fatalf("deleted fingerprints: %x, %v", got, err)
	}
}
