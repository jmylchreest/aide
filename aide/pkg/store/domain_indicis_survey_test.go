//go:build indicis_backend

package store

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func surveyTestDocument(id, analyzer, kind, path string) domainDocument {
	return domainDocument{
		ID:     id,
		Fields: map[string]string{"analyzer": analyzer, "kind": kind, "file": path, "title": "sample"},
		Data:   []byte(id),
	}
}

func TestIndicisSurveyPrimarySnapshot(t *testing.T) {
	dir := t.TempDir()
	owner := openTestIndicisDomain(t, dir, "survey").(*indicisDomain)
	docs := []domainDocument{
		surveyTestDocument("z", "entrypoints", "http", "src/API.go"),
		surveyTestDocument("x", "entrypoints", "cli", "src/API.go"),
		surveyTestDocument("a", "entrypoints", "cli", "src/api.go"),
		surveyTestDocument("b", "entrypoints", "cli", "src/API.go.gen"),
		surveyTestDocument("d", "modules", "cli", "src/API.go"),
		surveyTestDocument("g", "modules", "module", ""),
		surveyTestDocument("s", "churn", "hotspot", "pkg/𝚡 \"[]:.go"),
	}
	if err := owner.CommitRows(docs, nil); err != nil {
		t.Fatal(err)
	}
	reader, err := openSurveyReader(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	observer := reader.(*indicisDomain)
	if observer.writer != nil {
		t.Fatal("read-only observer acquired a writer")
	}
	check := func(idx primaryIndex, filters map[string]string, want ...string) {
		t.Helper()
		ids, err := idx.FilteredIDs(t.Context(), filters)
		if err != nil || !slices.Equal(ids, want) {
			t.Fatalf("filters %v: got %v %v, wanted %v", filters, ids, err, want)
		}
	}
	group := map[string]string{"file": "src/API.go", "analyzer": "entrypoints"}
	check(observer, group, "x", "z")
	check(observer, map[string]string{"file": "src/api.go"}, "a")
	check(observer, map[string]string{"file": "SRC/api.go"})
	check(observer, map[string]string{"analyzer": "ENTRYPOINTS"})
	check(observer, map[string]string{"kind": "CLI"})
	check(observer, map[string]string{"kind": "cli", "analyzer": "entrypoints"}, "a", "b", "x")
	check(observer, map[string]string{"file": ""}, "g")
	check(observer, map[string]string{"file": "pkg/𝚡 \"[]:.go"}, "s")
	if err := observer.CommitRows(nil, []string{"z"}); !errors.Is(err, os.ErrPermission) {
		t.Fatalf("primary write to observer: %v", err)
	}
	if err := observer.Apply(nil, []string{"z"}); !errors.Is(err, os.ErrPermission) {
		t.Fatalf("secondary write to observer: %v", err)
	}
	if _, err := observer.beginBulk(); !errors.Is(err, os.ErrPermission) {
		t.Fatalf("bulk write to observer: %v", err)
	}
	if err := owner.CommitRows([]domainDocument{surveyTestDocument("n", "entrypoints", "new", "src/API.go")}, []string{"x", "z"}); err != nil {
		t.Fatal(err)
	}
	check(owner, group, "n")
	// The old observer sees the original generation even after collection.
	check(observer, group, "x", "z")
	raw, err := observer.Lookup([]string{"x", "n"})
	if err != nil || len(raw) != 2 || string(raw[0]) != "x" || raw[1] != nil {
		t.Fatalf("mixed generation %q %v", raw, err)
	}
	if err = owner.Close(); err != nil {
		t.Fatal(err)
	}
	later, err := openSurveyReader(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer later.Close()
	check(later, group, "n")
}

func TestIndicisSurveyFilteredIDsAcrossPages(t *testing.T) {
	owner := openTestIndicisDomain(t, t.TempDir(), "survey").(*indicisDomain)
	const count = 10003
	var docs []domainDocument
	var want []string
	for i := range count {
		id := fmt.Sprintf("entry%05d", i)
		docs = append(docs, surveyTestDocument(id, "entrypoints", "library", "pkg.go"))
		want = append(want, id)
		if i%2 == 0 {
			docs = append(docs, surveyTestDocument("other"+id, "topology", "library", "pkg.go"))
		}
	}
	slices.Reverse(docs)
	if err := owner.CommitRows(docs, nil); err != nil {
		t.Fatal(err)
	}
	ids, err := owner.FilteredIDs(t.Context(), map[string]string{"analyzer": "entrypoints", "file": "pkg.go"})
	if err != nil || !slices.Equal(ids, want) {
		t.Fatalf("got %d of %d sorted entries: %v", len(ids), count, err)
	}
	// Span the native predicate budget multiple times. Mix a multi-page
	// match and a final partial batch with absent, duplicated and empty keys.
	docs = nil
	paths := []string{"pkg.go", "pkg.go", "", "PKG.GO"}
	for i := range 252 {
		path := fmt.Sprintf("a%03d.go", i)
		paths = append(paths, path)
		if i%7 == 0 {
			id := "part" + path
			want = append(want, id)
			docs = append(docs, surveyTestDocument(id, "entrypoints", "cli", path))
		}
	}
	extra := []domainDocument{
		surveyTestDocument("repository", "entrypoints", "cli", ""),
		surveyTestDocument("skip", "entrypoints", "cli", "pkg.go.gen"),
		surveyTestDocument("other", "modules", "cli", ""),
	}
	if err := owner.CommitRows(append(docs, extra...), nil); err != nil {
		t.Fatal(err)
	}
	want = append(want, "repository")
	slices.Sort(want)
	original := slices.Clone(paths)
	ids, err = owner.FileIDs(t.Context(), "entrypoints", paths)
	if err != nil || !slices.Equal(ids, want) {
		t.Fatalf("batched file lookup returned %d of %d matching entries: %v", len(ids), len(want), err)
	}
	if !slices.Equal(paths, original) {
		t.Fatal("FileIDs altered caller's paths")
	}
	if err := owner.Close(); err != nil {
		t.Fatal(err)
	}
	if ids, err := owner.FileIDs(t.Context(), "entrypoints", nil); err != nil || len(ids) != 0 {
		t.Fatalf("empty path list reached the closed collection: %q %v", ids, err)
	}
}

func TestIndicisSurveyReaderDoesNotInitializeMissingPath(t *testing.T) {
	path := filepath.Join(t.TempDir(), "missing")
	if reader, err := openSurveyReader(path); err == nil {
		reader.Close()
		t.Fatal("opened missing collection")
	}
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatalf("unexpected reader path %v", err)
	}
}
