//go:build indicis_backend

package store

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/jmylchreest/aide/aide/pkg/memory"
	bolt "go.etcd.io/bbolt"
)

func TestIndicisMemoryRankingAcrossPages(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "memory.db")
	b, err := NewBoltStore(path)
	if err != nil {
		t.Fatal(err)
	}
	put := func(m *memory.Memory) {
		t.Helper()
		if err := b.AddMemory(m); err != nil {
			t.Fatal(err)
		}
	}
	// These longer completions all match the prefix at one edit. Put
	// the closer whole token after a full native fuzzy page.
	// Seed the background rows in one transaction to avoid 1,030 fsyncs.
	if err := b.db.Update(func(tx *bolt.Tx) error {
		bucket := tx.Bucket(BucketMemories)
		for i := range 1030 {
			m := memory.Memory{ID: fmt.Sprintf("a%04d", i), Content: fmt.Sprintf("filesystemhelper %d", i), Category: memory.CategorySession}
			raw, e := json.Marshal(m)
			if e != nil {
				return e
			}
			if e = bucket.Put([]byte(m.ID), raw); e != nil {
				return e
			}
		}
		return markSearchPending(tx, BucketMeta)
	}); err != nil {
		t.Fatal(err)
	}
	for _, m := range []*memory.Memory{
		{ID: "b", Content: "filesystem", Category: memory.CategorySession},
		{ID: "c", Content: "filesystem", Category: memory.CategorySession},
		{ID: "d", Content: "filesystm", Category: memory.CategoryLearning, Tags: []string{"forget"}},
		{ID: "e", Content: "the cobalt service uses zircon", Category: memory.CategoryLearning},
		{ID: "f", Content: "cobalt", Category: memory.CategoryLearning},
		{ID: "g", Content: "zircon cobalt", Category: memory.CategorySession},
	} {
		put(m)
	}
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err = MigrateStorage(t.Context(), path, dir, []string{"memory"}, false); err != nil {
		t.Fatal(err)
	}
	c, err := NewCombinedStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	hits, err := c.SearchMemoriesWithScore("filesystm", 3, nil)
	if err != nil || len(hits) != 3 || hits[0].Content != "filesystem" || hits[1].Content == "filesystem" || hits[0].Score <= hits[1].Score {
		t.Fatalf("whole-token recovery: %+v %v", hits, err)
	}
	for _, tc := range []struct {
		q, category, first string
		exclude            []string
		count              int
	}{
		{"filesystm", "", "d", []string{}, 2},
		{"zircon cobalt", "", "g", nil, 3},
		{"zircon cobalt", "learning", "e", nil, 2},
		{"category:session", "session", "", nil, 2},
		{"content:cobalt", "learning", "", nil, 2},
		{"zircon OR cobalt", "learning", "", nil, 2},
	} {
		hits, err := c.SearchMemoriesInCategory(tc.q, tc.count, tc.exclude, tc.category)
		if err != nil || len(hits) != tc.count || tc.first != "" && hits[0].ID != tc.first {
			t.Errorf("query %+v: %+v %v", tc, hits, err)
		}
		for _, hit := range hits {
			if tc.category != "" && hit.Category != tc.category {
				t.Fatal("leaked another category")
			}
		}
	}
}

func TestNearMemoryToken(t *testing.T) {
	for _, tc := range []struct {
		q, content string
		want       bool
	}{
		{"thread", "new threads", true}, {"threads", "new thread", true}, {"cafe", "run café!", true},
		{"café", "src/cafè.go", true}, {"thread", "archive: threading", false}, {"thread", "threats", false}, {"cafe", "caféine", false},
	} {
		if got := nearMemoryToken([]rune(tc.q), tc.content); got != tc.want {
			t.Errorf("nearMemoryToken(%q,%q)=%v", tc.q, tc.content, got)
		}
	}
}
