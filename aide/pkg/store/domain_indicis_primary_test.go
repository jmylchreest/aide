//go:build indicis_backend

package store

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"

	indicis "github.com/jmylchreest/indicis/go"
)

func TestIndicisPrimaryLifecycle(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	d := openTestIndicisDomain(t, dir, "findings").(*indicisDomain)
	check := func(want ...string) {
		t.Helper()
		ids, err := d.SortedIDs(ctx)
		if err != nil || !slices.Equal(ids, want) {
			t.Fatalf("got %v, %v; want %v", ids, err, want)
		}
	}
	doc := func(id, title string) domainDocument {
		return domainDocument{ID: id, Fields: map[string]string{"title": title}, Data: []byte(title)}
	}
	check()
	if err := d.CommitRows([]domainDocument{doc("z", "remove"), doc("b", "old"), doc("a", "first")}, nil); err != nil {
		t.Fatal(err)
	}
	check("a", "b", "z")
	if err := d.CommitRows([]domainDocument{doc("b", "temporary"), doc("x", "added"), doc("b", "replacement")}, []string{"b", "z", "z"}); err != nil {
		t.Fatal(err)
	}
	check("a", "b", "x")
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	if err := d.CommitRows(nil, []string{"x"}); !errors.Is(err, indicis.ErrClosed) {
		t.Fatal(err)
	}
	d = openTestIndicisDomain(t, dir, "findings").(*indicisDomain)
	check("a", "b", "x")
	checkDomainHits(t, d, domainQuery{Text: "replacement"}, "b")
	values, err := d.Lookup([]string{"x", "b", "z", "a"})
	if err != nil || len(values) != 4 || string(values[0]) != "added" || string(values[1]) != "replacement" || values[2] != nil || string(values[3]) != "first" {
		t.Fatalf("lookup: %q %v", values, err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if ids, err := d.SortedIDs(cancelled); !errors.Is(err, context.Canceled) || ids != nil {
		t.Fatalf("cancelled: %v %v", ids, err)
	}
	if err := d.CommitRows(nil, []string{"a", "b", "x"}); err != nil {
		t.Fatal(err)
	}
	check()
}

func TestIndicisPrimarySingleLargeCommit(t *testing.T) {
	dir := t.TempDir()
	d := openTestIndicisDomain(t, dir, "findings").(*indicisDomain)
	gen := func() uint64 {
		t.Helper()
		n, err := d.reader.Generation(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	// Exceed both the 16 MiB SDK bulk threshold and the 10,000-hit
	// search page limit. Reverse insertion and tied scores stress ordering.
	const count = 10011
	docs := make([]domainDocument, count)
	ids := make([]string, count)
	value := bytes.Repeat([]byte("payload"), 256)
	for i := range docs {
		ids[i] = fmt.Sprintf("key%05d", i)
		docs[count-i-1] = domainDocument{ID: ids[i], Fields: map[string]string{"title": "tied"}, Data: value}
	}
	before := gen()
	if err := d.CommitRows(docs, nil); err != nil {
		t.Fatal(err)
	}
	if n := gen() - before; n < 1 || n > 2 {
		t.Fatalf("one data commit plus at most one postings generation, got %d", n)
	}
	verify := func() {
		t.Helper()
		got, err := d.SortedIDs(t.Context())
		if err != nil || !slices.Equal(got, ids) {
			t.Fatalf("enumerated %d of %d in order: %v", len(got), len(ids), err)
		}
		values, err := d.Lookup([]string{ids[0], ids[count-1], "overflow"})
		if err != nil || len(values) != 3 || !bytes.Equal(values[0], value) || !bytes.Equal(values[1], value) || values[2] != nil {
			t.Fatalf("incorrect first, last or overflow row: %v", err)
		}
	}
	verify()
	// Invalid final record after a whole bulk writer's worth of edits.
	// An eager bulk flush would already have deleted and updated rows.
	before = gen()
	replacement := bytes.Repeat([]byte("changed"), 256)
	for i := range docs {
		docs[i].Data = replacement
	}
	docs[len(docs)-1] = domainDocument{ID: "overflow", Data: make([]byte, (1<<20)+1)}
	if err := d.CommitRows(docs, ids[:1]); !errors.Is(err, indicis.ErrLimit) {
		t.Fatalf("oversized final row: %v", err)
	}
	if gen() != before {
		t.Fatal("partial commit on invalid input")
	}
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	d = openTestIndicisDomain(t, dir, "findings").(*indicisDomain)
	verify()
}

func TestIndicisPrimaryPostingsFailureRefreshes(t *testing.T) {
	d := openTestIndicisDomain(t, t.TempDir(), "findings").(*indicisDomain)
	ctx := t.Context()
	gen, err := d.reader.Generation(ctx)
	if err != nil {
		t.Fatal(err)
	}
	doc := domainDocument{ID: "a", Fields: map[string]string{"title": "durable"}, Data: []byte("persisted")}
	st, err := d.writer.Commit(ctx, gen, indicis.Changes{Records: []indicis.Record{d.record(doc)}})
	if err != nil {
		t.Fatal(err)
	}
	// Fail postings after a successful commit, without disturbing the
	// independent reader. The previously pinned empty view must advance.
	d.writer.Close()
	if err = d.finishCommit(st.Generation); !errors.Is(err, indicis.ErrClosed) {
		t.Fatalf("postings error: %v", err)
	}
	values, err := d.Lookup([]string{"a"})
	if err != nil || len(values) != 1 || string(values[0]) != "persisted" {
		t.Fatalf("stale snapshot %q, %v", values, err)
	}
	checkDomainHits(t, d, domainQuery{Text: "durable"}, "a")
}

func TestIndicisPrimaryRejectsDerivedAndStaging(t *testing.T) {
	d := openTestIndicisDomain(t, t.TempDir(), "memory").(*indicisDomain)
	if err := d.CommitRows(nil, []string{"x"}); !errors.Is(err, indicis.ErrInvalid) {
		t.Fatal(err)
	}
	if _, err := d.SortedIDs(t.Context()); !errors.Is(err, indicis.ErrInvalid) {
		t.Fatal(err)
	}
	d = openTestIndicisDomain(t, t.TempDir(), "findings").(*indicisDomain)
	if _, err := d.beginBulk(); err != nil {
		t.Fatal(err)
	}
	if err := d.CommitRows(nil, []string{"x"}); !errors.Is(err, indicis.ErrBusy) {
		t.Fatal(err)
	}
	if _, err := d.SortedIDs(t.Context()); !errors.Is(err, indicis.ErrBusy) {
		t.Fatal(err)
	}
}

func TestIndicisPrimaryStaleSnapshotRequiresReopen(t *testing.T) {
	dir := t.TempDir()
	d := openTestIndicisDomain(t, dir, "findings").(*indicisDomain)
	gen, err := d.reader.Generation(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	// A durable head advanced without a matching reader refresh. Mutating
	// this snapshot must neither overwrite that commit nor keep serving it.
	doc := domainDocument{ID: "survivor", Fields: map[string]string{"title": "preserve"}, Data: []byte("survivor")}
	if _, err = d.writer.Commit(t.Context(), gen, indicis.Changes{Records: []indicis.Record{d.record(doc)}}); err != nil {
		t.Fatal(err)
	}
	if err = d.CommitRows(nil, []string{doc.ID}); !errors.Is(err, indicis.ErrStaleGeneration) {
		t.Fatalf("stale commit: %v", err)
	}
	if _, err = d.SortedIDs(t.Context()); !errors.Is(err, indicis.ErrClosed) {
		t.Fatalf("stale read: %v", err)
	}
	if err = d.CommitRows(nil, []string{doc.ID}); !errors.Is(err, indicis.ErrClosed) {
		t.Fatalf("unexpected write: %v", err)
	}
	if err = d.Close(); err != nil {
		t.Fatal(err)
	}
	d = openTestIndicisDomain(t, dir, "findings").(*indicisDomain)
	if ids, err := d.SortedIDs(t.Context()); err != nil || !slices.Equal(ids, []string{doc.ID}) {
		t.Fatalf("unexpected rows after reopen: %v %v", ids, err)
	}
}
