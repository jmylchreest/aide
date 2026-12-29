//go:build indicis_backend

package store

import (
	"bytes"
	"fmt"
	"path/filepath"
	"slices"
	"testing"

	"github.com/jmylchreest/aide/aide/pkg/memory"
)

func openTestIndicisDomain(t *testing.T, dir, name string) domainIndex {
	t.Helper()
	index, err := openIndicisDomain(dir, name)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := index.Close(); err != nil {
			t.Error(err)
		}
	})
	return index
}

func checkDomainHits(t *testing.T, index domainIndex, q domainQuery, want ...string) {
	t.Helper()
	hits, err := index.Search(q)
	if err != nil {
		t.Fatalf("search %+v: %v", q, err)
	}
	var ids []string
	for _, hit := range hits {
		ids = append(ids, hit.ID)
	}
	if !slices.Equal(ids, want) {
		t.Fatalf("search %+v: got %v, want %v", q, hits, want)
	}
}

func TestIndicisDomainFindingsLifecycle(t *testing.T) {
	dir := t.TempDir()
	index := openTestIndicisDomain(t, dir, "findings")
	if n, err := index.Count(); err != nil || n != 0 {
		t.Fatalf("empty count %d %v", n, err)
	}
	raw := []byte("{ \"id\":\"A\", \"title\":\"Stale pointer\", \"severity\":\"critical\", \"extra\": [3,2,1] }")
	doc, err := projectedDocument("findings", "A", raw, true)
	if err != nil {
		t.Fatal(err)
	}
	other := domainDocument{ID: "B", Fields: map[string]string{"title": "Stale description", "severity": "warning", "file": "a.go", "accepted": "true"}, Data: []byte("other")}
	if err := index.Apply([]domainDocument{doc, other}, nil); err != nil {
		t.Fatal(err)
	}
	if n, err := index.Count(); err != nil || n != 2 {
		t.Fatalf("after insert %d %v", n, err)
	}
	checkDomainHits(t, index, domainQuery{Text: "stale", Filters: map[string]string{"severity": "critical"}}, "A")
	checkDomainHits(t, index, domainQuery{Filters: map[string]string{"file": "a.go", "accepted": "true"}}, "B")
	checkDomainHits(t, index, domainQuery{Text: "stale", Filters: map[string]string{"severity": "warn"}})
	rows, err := index.Lookup([]string{"B", "missing", "A", "A"})
	if err != nil || len(rows) != 4 || !bytes.Equal(rows[0], other.Data) || rows[1] != nil || !bytes.Equal(rows[2], raw) || !bytes.Equal(rows[3], raw) {
		t.Fatalf("projections %q %v", rows, err)
	}
	rows[2][0] ^= 1
	if !bytes.Equal(rows[3], raw) {
		t.Fatal("duplicate lookups alias")
	}
	replacement := domainDocument{ID: "A", Fields: map[string]string{"title": "Updated report"}, Data: []byte{0, 255, 127, 0}}
	if err := index.Apply([]domainDocument{replacement}, []string{"A", "B"}); err != nil {
		t.Fatal(err)
	}
	if err := index.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := index.Count(); err == nil {
		t.Fatal("count on closed index succeeded")
	}
	index = openTestIndicisDomain(t, dir, "findings")
	if n, err := index.Count(); err != nil || n != 1 {
		t.Fatalf("after reopen %d %v", n, err)
	}
	checkDomainHits(t, index, domainQuery{Text: "stale"})
	checkDomainHits(t, index, domainQuery{Text: "UPDATED"}, "A")
	rows, err = index.Lookup([]string{"B", "A"})
	if err != nil || len(rows) != 2 || rows[0] != nil || !bytes.Equal(rows[1], replacement.Data) {
		t.Fatalf("reopened rows %v %v", rows, err)
	}
	if err := index.Apply(nil, []string{"A"}); err != nil {
		t.Fatal(err)
	}
	checkDomainHits(t, index, domainQuery{})
}

func TestIndicisDomainMemory(t *testing.T) {
	dir := t.TempDir()
	index := openTestIndicisDomain(t, dir, "memory")
	rows := []domainDocument{
		{ID: "a", Fields: map[string]string{"category": "session", "content": "acquire battery"}, Data: []byte("a")},
		{ID: "b", Fields: map[string]string{"category": "learning", "content": "acquire battery", "tags": "one two"}, tags: []string{"one", "two"}, Data: []byte("b")},
		{ID: "c", Fields: map[string]string{"category": "issue", "content": "Filesystem checks"}, Data: []byte("c")},
	}
	if err := index.Apply(rows, nil); err != nil {
		t.Fatal(err)
	}
	if err := index.Close(); err != nil {
		t.Fatal(err)
	}
	index = openTestIndicisDomain(t, dir, "memory")
	checkDomainHits(t, index, domainQuery{Text: "acquire battery"}, "b", "a")
	checkDomainHits(t, index, domainQuery{Text: "acquire", Limit: 1, Offset: 1}, "a")
	checkDomainHits(t, index, domainQuery{Text: "acquire", Filters: map[string]string{"category": "session"}}, "a")
	checkDomainHits(t, index, domainQuery{Filters: map[string]string{"tags": "two"}}, "b")
	for _, query := range []string{"Filesy", "esyste", "filesystm", "unknown Filesystem", "unknown OR filesystem"} {
		checkDomainHits(t, index, domainQuery{Text: query}, "c")
	}
}

func TestIndicisDomainSurvey(t *testing.T) {
	index := openTestIndicisDomain(t, t.TempDir(), "survey")
	rows := []domainDocument{
		{ID: "b", Fields: map[string]string{"name": "Serve", "title": "Main entry", "detail": "start the web server", "analyzer": "entrypoints", "kind": "http", "file": "web.go"}, Data: []byte("b")},
		{ID: "a", Fields: map[string]string{"name": "Serve", "title": "CLI entry", "detail": "start a command server", "analyzer": "entrypoints", "kind": "cli", "file": "cli.go"}, Data: []byte("a")},
	}
	if err := index.Apply(rows, nil); err != nil {
		t.Fatal(err)
	}
	checkDomainHits(t, index, domainQuery{Text: "Serve"}, "a", "b")
	checkDomainHits(t, index, domainQuery{Text: "entry", Filters: map[string]string{"kind": "cli", "analyzer": "entrypoints"}}, "a")
	checkDomainHits(t, index, domainQuery{Text: "title:\"Main entry\""}, "b")
	checkDomainHits(t, index, domainQuery{Text: "file:web.go"}, "b")
	checkDomainHits(t, index, domainQuery{Text: "\"web server\""}, "b")
	checkDomainHits(t, index, domainQuery{Text: "\"start server\""})
	checkDomainHits(t, index, domainQuery{Text: "-web"})
}

func TestIndicisDomainPagination(t *testing.T) {
	index := openTestIndicisDomain(t, t.TempDir(), "survey")
	docs := make([]domainDocument, 1031)
	for i := range docs {
		id := fmt.Sprintf("id-%04d", len(docs)-i)
		docs[i] = domainDocument{ID: id, Fields: map[string]string{"title": "common"}, Data: []byte(id)}
	}
	if err := index.Apply(docs, nil); err != nil {
		t.Fatal(err)
	}
	hits, err := index.Search(domainQuery{Limit: -1, Offset: 3})
	if err != nil || len(hits) != len(docs)-3 {
		t.Fatalf("wide page %d %v", len(hits), err)
	}
	ids := make([]string, len(hits))
	for i, h := range hits {
		if h.ID != docs[len(docs)-4-i].ID {
			t.Fatalf("hit %d: %q", i, h.ID)
		}
		ids[i] = h.ID
	}
	values, err := index.Lookup(ids)
	if err != nil || len(values) != len(ids) {
		t.Fatalf("large lookup %d %v", len(values), err)
	}
	for i, value := range values {
		if string(value) != ids[i] {
			t.Fatalf("row %d: %q, want %s", i, value, ids[i])
		}
	}
}

func TestIndicisDomainIncremental(t *testing.T) {
	dir := t.TempDir()
	index := openTestIndicisDomain(t, dir, "survey")
	stable := domainDocument{ID: "stable", Fields: map[string]string{"title": "unchanged"}, Data: []byte("stable")}
	if err := index.Apply([]domainDocument{stable}, nil); err != nil {
		t.Fatal(err)
	}
	for i := range 5 {
		title := fmt.Sprintf("revision%d", i)
		edit := domainDocument{ID: "edit", Fields: map[string]string{"title": title}, Data: []byte(title)}
		if err := index.Apply([]domainDocument{edit}, nil); err != nil {
			t.Fatal(err)
		}
		if n, err := index.Count(); err != nil || n != 2 {
			t.Fatalf("count %d %v", n, err)
		}
		checkDomainHits(t, index, domainQuery{Text: "unchanged"}, "stable")
		checkDomainHits(t, index, domainQuery{Text: title}, "edit")
	}
	if err := index.Close(); err != nil {
		t.Fatal(err)
	}
	heads, err := filepath.Glob(filepath.Join(dir, "commit-*"))
	if err != nil || len(heads) != 1 {
		t.Fatalf("retained generations %v %v", heads, err)
	}
}

func TestIndicisDomainStagedImport(t *testing.T) {
	dir := t.TempDir()
	index := openTestIndicisDomain(t, dir, "survey").(*indicisDomain)
	finish, err := index.beginBulk()
	if err != nil {
		t.Fatal(err)
	}
	before, err := index.reader.Generation(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for i := range 5 {
		id := fmt.Sprint(i)
		if err := index.Apply([]domainDocument{{ID: id, Fields: map[string]string{"title": "batch"}, Data: []byte(id)}}, nil); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := index.Count(); err == nil {
		t.Fatal("staging exposed partial results")
	}
	stats, err := index.writer.Stats(t.Context())
	if err != nil || stats.Generation != before {
		t.Fatalf("per-page publication: %+v %v", stats, err)
	}
	if err := finish(); err != nil {
		t.Fatal(err)
	}
	checkDomainHits(t, index, domainQuery{Text: "batch"}, "0", "1", "2", "3", "4")
	if err := index.Close(); err != nil {
		t.Fatal(err)
	}
	next := openTestIndicisDomain(t, dir, "survey")
	if got, err := next.Count(); err != nil || got != 5 {
		t.Fatalf("after reopen %d %v", got, err)
	}
}

func TestIndicisDomainMemoryMigrationRecall(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "memory.db")
	bolt, err := NewBoltStore(path)
	if err != nil {
		t.Fatal(err)
	}
	for i := range 20 {
		m := &memory.Memory{ID: fmt.Sprintf("%02d", i), Content: "kestrel"}
		if i < 19 {
			m.Tags = []string{"forget"}
		}
		if err := bolt.AddMemory(m); err != nil {
			t.Fatal(err)
		}
	}
	for _, m := range []*memory.Memory{
		{ID: "a", Category: memory.CategoryDiscovery, Content: "hook-utils.ts duplicates helpers from the client"},
		{ID: "b", Category: memory.CategorySession, Content: "Ran command: cat hook-utils.ts"},
		{ID: "c", Category: memory.CategorySession, Content: "Ran command: cat hook-utils.ts"},
	} {
		if err := bolt.AddMemory(m); err != nil {
			t.Fatal(err)
		}
	}
	if err := bolt.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := MigrateStorage(t.Context(), path, dir, []string{"memory"}, false); err != nil {
		t.Fatal(err)
	}
	cs, err := NewCombinedStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	if _, ok := cs.search.idx.(*indicisDomain); !ok || cs.search.searchDirty {
		t.Fatal("expected a verified native memory index")
	}
	for _, tc := range []struct {
		query        string
		limit, count int
		first        string
	}{
		{"hook-utils.ts", 3, 2, "a"},
		{"Ran command: cat hook-utils.ts", 3, 2, "b"},
		{"kestrel missingword", 1, 1, "19"},
	} {
		hits, err := cs.SearchMemoriesWithScore(tc.query, tc.limit, nil)
		if err != nil || len(hits) != tc.count || hits[0].ID != tc.first || hits[0].Score <= 0 || hits[0].Memory == nil {
			t.Fatalf("search %q: %+v %v", tc.query, hits, err)
		}
	}
}

func TestIndicisDomainEmptyAndAbortedStage(t *testing.T) {
	dir := t.TempDir()
	index := openTestIndicisDomain(t, dir, "memory").(*indicisDomain)
	finish, err := index.beginBulk()
	if err != nil {
		t.Fatal(err)
	}
	if err = finish(); err != nil {
		t.Fatal(err)
	}
	if got, err := index.Count(); err != nil || got != 0 {
		t.Fatalf("empty import %d %v", got, err)
	}
	finish, err = index.beginBulk()
	if err != nil {
		t.Fatal(err)
	}
	if err := index.Apply([]domainDocument{{ID: "tail", Fields: map[string]string{"content": "discard"}}}, nil); err != nil {
		t.Fatal(err)
	}
	if err = index.Close(); err != nil {
		t.Fatal(err)
	}
	if err = finish(); err == nil {
		t.Fatal("published after abort")
	}
	next := openTestIndicisDomain(t, dir, "memory")
	checkDomainHits(t, next, domainQuery{})
}
