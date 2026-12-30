//go:build indicis_backend

package store

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jmylchreest/aide/aide/pkg/memory"
)

// TestMemorySnapshot uses AIDE terminology and never logs source text. Derive
// the expected eligible hits independently from the primary, including the
// correctly spelled target for each one-edit query.
func TestMemorySnapshot(t *testing.T) {
	dir := copyBenchmarkSnapshot(t, "memory")
	path := filepath.Join(dir, "store.db")
	if _, err := os.Stat(path); os.IsNotExist(err) {
		path = filepath.Join(dir, "memory.db")
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal("missing memory database")
	}
	start := time.Now()
	c, err := NewCombinedStore(path)
	if err != nil {
		t.Fatal("open failed")
	}
	defer c.Close()
	if c.search.idx == nil || c.search.searchDirty {
		t.Fatal("search index unavailable")
	}
	t.Logf("backend=%s open=%v", c.search.backend, time.Since(start))
	start = time.Now()
	if err = c.CheckMemorySearch(t.Context()); err != nil {
		t.Fatal("memory projection verification failed")
	}
	t.Logf("verification=%v", time.Since(start))
	rows, err := c.ListMemories(memory.SearchOptions{ExcludeTags: []string{}})
	if err != nil {
		t.Fatal("memory list failed")
	}
	type label struct{ query, target string }
	var exact []label
	for _, q := range []string{"hook-utils.ts", "indicis", "compaction", "grammars", "search", "bleve", "GetMemory", "search.bleve", "mcp", "anchor", "code index", "store.db", "code_search", "tree-sitter", "decision get", "aide web", "index.db", "settings.json", "survey run", "code search"} {
		exact = append(exact, label{q, q})
	}
	for _, group := range []struct {
		name   string
		labels []label
	}{
		{"literal", exact},
		{"scattered", []label{{"search code", "search code"}, {"store memory", "store memory"}, {"bolt index", "bolt index"}, {"utils hook", "utils hook"}, {"memory aide", "memory aide"}}},
		{"typo", []label{{"indiciss", "indicis"}, {"grammrs", "grammars"}, {"compacion", "compaction"}, {"serch", "search"}, {"blevee", "bleve"}}},
	} {
		type expected struct {
			ids     map[string]bool
			durable bool
			count   int
		}
		targets := make([]expected, len(group.labels))
		for i, lab := range group.labels {
			e := expected{ids: map[string]bool{}}
			terms := []string{strings.ToLower(lab.target)}
			if group.name == "scattered" {
				terms = strings.Fields(terms[0])
			}
			sessions := map[string]bool{}
			for _, row := range rows {
				if memory.HasAnyTag(row.Tags, memory.DefaultExcludeTags) {
					continue
				}
				content := strings.ToLower(row.Content)
				if slices.ContainsFunc(terms, func(word string) bool { return !strings.Contains(content, word) }) {
					continue
				}
				e.ids[row.ID] = true
				if row.Category != memory.CategorySession {
					e.durable = true
				} else {
					if sessions[row.Content] {
						continue
					}
					sessions[row.Content] = true
				}
				e.count++
			}
			targets[i] = e
		}
		var times []time.Duration
		var top, anywhere, total, hits, possible, durable, available int
		for pass := 0; pass < 3; pass++ {
			for i, lab := range group.labels {
				e := targets[i]
				if e.count == 0 {
					continue
				}
				start := time.Now()
				found, err := c.SearchMemoriesWithScore(lab.query, 10, nil)
				times = append(times, time.Since(start))
				if err != nil {
					t.Fatal("memory search failed")
				}
				if pass != 0 {
					continue
				}
				total++
				possible += min(10, e.count)
				if e.durable {
					available++
				}
				matched := false
				sessions := map[string]bool{}
				for j, r := range found {
					if r.Memory == nil || memory.HasAnyTag(r.Memory.Tags, memory.DefaultExcludeTags) {
						t.Fatal("unexpected excluded result")
					}
					if r.Memory.Category == memory.CategorySession {
						if sessions[r.Content] {
							t.Fatal("duplicate session")
						}
						sessions[r.Content] = true
					}
					if e.ids[r.ID] {
						matched = true
						hits++
						if j == 0 {
							top++
							if r.Memory.Category != memory.CategorySession {
								durable++
							}
						}
					}
				}
				if matched {
					anywhere++
				}
			}
		}
		if len(times) == 0 {
			continue
		}
		slices.Sort(times)
		t.Logf("%s rank1=%d/%d hit@10=%d eligible@10=%d/%d durableFirst=%d/%d p50=%v p95=%v", group.name, top, total, anywhere, hits, possible, durable, available, times[(len(times)-1)/2], times[(95*len(times)-1)/100])
	}
}
