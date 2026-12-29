//go:build indicis_backend

package store

import (
	"context"
	"errors"
	"fmt"
	"iter"
	"maps"
	"os"
	"slices"
	"strings"
	"sync"
	"unicode/utf8"

	indicis "github.com/jmylchreest/indicis/go"
)

// Each domain has its own durable collection. Keep the writer deferred so
// updates never materialise a second resident copy of the collection.
type indicisDomain struct {
	mu     sync.RWMutex
	domain string
	reader *indicis.CollectionReader
	writer *indicis.Database
	bulk   *indicis.BulkWriter
}

func domainClient(domain string) (indicis.NativeClient, error) {
	policy := map[string]any{
		"text": map[string]any{"kind": "text", "filter": true},
		"data": map[string]any{"kind": "bytes", "project": true},
	}
	weights := map[string]int{"text": 4}
	var filters []string
	switch domain {
	case "memory":
		// The literal field retains interior substrings and punctuation.
		// A lower-weight token match adds typo tolerance without winning
		// over the same exact identifier in a different record.
		policy["content"] = map[string]any{"kind": "text", "analyzer": "simple-1"}
		weights["content"] = 1
		policy["tags"] = map[string]any{"kind": "keywords", "filter": true}
		filters = []string{"category", "agent", "plan"}
	case "survey":
		policy["name"] = map[string]any{"kind": "text", "filter": true}
		weights["name"] = 6
		filters = []string{"analyzer", "kind", "file"}
	case "findings":
		filters = []string{"analyzer", "severity", "category", "file", "accepted"}
	default:
		return indicis.NativeClient{}, fmt.Errorf("unknown Indicis domain %q", domain)
	}
	if domain != "memory" {
		policy["detail"] = map[string]any{"kind": "text", "filter": true}
		weights["detail"] = 1
	}
	for _, field := range filters {
		policy[field] = map[string]any{"kind": "keyword", "filter": true}
	}
	return indicis.NativeClient{Weights: map[string]any{"policy": policy, "fields": weights}}, nil
}

func openIndicisDomain(dir, domain string) (domainIndex, error) {
	client, err := domainClient(domain)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	ctx := context.Background()
	if len(entries) == 0 {
		if err := indicis.ConfigureCompactColumns(ctx, dir, true); err != nil {
			return nil, err
		}
		seed, err := client.CreateWriter(ctx, dir)
		if err != nil {
			return nil, err
		}
		seed.Close()
		// Budgeted point lookups require v4 range routing. Upgrade the
		// empty generation before publishing any user documents.
		if _, err := indicis.CommitRanges(ctx, dir, 1, indicis.Changes{}); err != nil {
			return nil, err
		}
	}
	db, err := indicis.OpenWriter(ctx, dir)
	if err != nil {
		return nil, fmt.Errorf("open %s writer: %w", domain, err)
	}
	r, err := openDomainReader(dir, domain)
	if err != nil {
		db.Close()
		return nil, err
	}
	r.writer = db
	return r, nil
}

// Observers pin a generation without opening a writer or initializing a new
// collection. Refreshing the owner cannot change a page under these readers.
func openSurveyReader(path string) (primaryIndex, error) {
	if info, err := os.Lstat(path); err != nil {
		return nil, err
	} else if !info.IsDir() {
		return nil, fmt.Errorf("expected a survey collection directory at %s", path)
	}
	r, err := openDomainReader(path, "survey")
	if err != nil {
		return nil, err
	}
	return r, nil
}

func openDomainReader(dir, domain string) (*indicisDomain, error) {
	r, err := indicis.Open(context.Background(), dir, indicis.OpenOptions{
		ReadOnly: true, Residency: indicis.ResidencyBudgeted, Budget: 8 << 20, Workspace: 16 << 20,
	})
	if err != nil {
		return nil, fmt.Errorf("open %s reader: %w", domain, err)
	}
	return &indicisDomain{domain: domain, reader: r}, nil
}

func (d *indicisDomain) Close() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	var err error
	if d.bulk != nil {
		err = d.bulk.Discard()
		d.bulk = nil
	}
	if d.reader != nil {
		d.reader.Close()
		d.reader = nil
	}
	if d.writer != nil {
		d.writer.Close()
		d.writer = nil
	}
	return err
}

func (d *indicisDomain) record(doc domainDocument) indicis.Record {
	fields := maps.Clone(doc.Fields)
	r := indicis.Record{Namespace: d.domain, ID: doc.ID, Blobs: indicis.Blobs{"data": doc.Data}, Fields: fields}
	if d.domain == "memory" {
		r.Text = strings.ToLower(fields["content"])
		tags := doc.tags
		if tags == nil {
			tags = strings.Fields(fields["tags"])
		}
		if len(tags) > 0 {
			r.Tags = map[string][]string{"tags": tags}
		}
		delete(fields, "tags")
	} else {
		r.Text = strings.ToLower(fields["title"])
		delete(fields, "title")
		for _, key := range []string{"name", "detail"} {
			if v, ok := fields[key]; ok {
				fields[key] = strings.ToLower(v)
			}
		}
	}
	return r
}

func (d *indicisDomain) newWriter() (*indicis.BulkWriter, error) {
	if d.reader == nil {
		return nil, indicis.ErrClosed
	}
	if d.writer == nil {
		return nil, os.ErrPermission
	}
	gen, err := d.reader.Generation(context.Background())
	if err != nil {
		return nil, err
	}
	return d.writer.BulkWriter(gen, indicis.BulkOptions{})
}

// Stage many Bolt cursor pages in bounded SDK batches. No live readers
// use this directory. Closing an interrupted rebuild discards the tail.
func (d *indicisDomain) beginBulk() (func() error, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.bulk != nil {
		return nil, indicis.ErrBusy
	}
	w, err := d.newWriter()
	if err != nil {
		return nil, err
	}
	d.bulk = w
	return func() error {
		d.mu.Lock()
		defer d.mu.Unlock()
		if d.bulk != w {
			return indicis.ErrClosed
		}
		d.bulk = nil
		return d.publish(w)
	}, nil
}

func (d *indicisDomain) Apply(puts []domainDocument, deletes []string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.reader == nil {
		return indicis.ErrClosed
	}
	if len(puts) == 0 && len(deletes) == 0 {
		return nil
	}
	ctx := context.Background()
	w := d.bulk
	if w == nil {
		var err error
		w, err = d.newWriter()
		if err != nil {
			return err
		}
	}
	for _, id := range deletes {
		if err := w.Delete(ctx, indicis.Key{Namespace: d.domain, ID: id}); err != nil {
			return err
		}
	}
	for _, doc := range puts {
		if err := w.Upsert(ctx, d.record(doc)); err != nil {
			return err
		}
	}
	if d.bulk != nil {
		return nil
	}
	return d.publish(w)
}

// CommitRows replaces primary rows in one v4 commit. Unlike a derived
// index, a primary must never expose a prefix of a failed replacement, even
// when it exceeds the SDK's bulk thresholds. The native frame limit applies
// to the entire change set and an oversized request fails before publication.
func (d *indicisDomain) CommitRows(puts []domainDocument, deletes []string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.domain != "findings" && d.domain != "survey" {
		return indicis.ErrInvalid
	}
	if d.reader == nil {
		return indicis.ErrClosed
	}
	if d.writer == nil {
		return os.ErrPermission
	}
	if d.bulk != nil {
		return indicis.ErrBusy
	}
	if len(puts)+len(deletes) == 0 {
		return nil
	}
	// Native changes delete last. Coalesce first to preserve AIDE's
	// delete-then-put ordering and the final version of each replacement.
	seen := make(map[string]bool, len(puts)+len(deletes))
	var changes indicis.Changes
	for i := len(puts) - 1; i >= 0; i-- {
		doc := puts[i]
		if doc.ID == "" || len(doc.Data) == 0 {
			return indicis.ErrInvalid
		}
		if !seen[doc.ID] {
			seen[doc.ID] = true
			changes.Records = append(changes.Records, d.record(doc))
		}
	}
	slices.Reverse(changes.Records)
	for _, id := range deletes {
		if id == "" {
			return indicis.ErrInvalid
		}
		if !seen[id] {
			seen[id] = true
			changes.Delete = append(changes.Delete, indicis.Key{Namespace: d.domain, ID: id})
		}
	}

	ctx := context.Background()
	gen, err := d.reader.Generation(ctx)
	if err != nil {
		return err
	}
	st, err := d.writer.Commit(ctx, gen, changes)
	if err != nil {
		if errors.Is(err, indicis.ErrAmbiguous) || errors.Is(err, indicis.ErrStaleGeneration) {
			d.invalidate()
		}
		return fmt.Errorf("commit %s: %w", d.domain, err)
	}
	if err := d.finishCommit(st.Generation); err != nil {
		return fmt.Errorf("%s committed at generation %d: %w", d.domain, st.Generation, err)
	}
	return nil
}

// Invalidate the snapshot on an uncertain write or failed refresh. All
// operations check reader before use. Keep the writer lease until Close.
func (d *indicisDomain) invalidate() {
	d.reader.Close()
	d.reader = nil
}

func (d *indicisDomain) publish(w *indicis.BulkWriter) error {
	if err := w.Flush(context.Background()); err != nil {
		return fmt.Errorf("commit %s changes: %w", d.domain, err)
	}
	return d.finishCommit(w.Generation())
}

func (d *indicisDomain) finishCommit(gen uint64) error {
	ctx := context.Background()
	st, publishErr := d.writer.PublishPostings(ctx, gen)
	if publishErr == nil {
		gen = st.Generation
	} else {
		publishErr = fmt.Errorf("publish %s postings: %w", d.domain, publishErr)
	}
	// Postings are optional accelerators. Even if their publication fails,
	// bring the reader forward to the durable rows or stop serving queries.
	current, err := d.reader.Refresh(ctx)
	if err == nil && current != gen {
		err = indicis.ErrStaleGeneration
	}
	if err != nil || errors.Is(publishErr, indicis.ErrAmbiguous) {
		d.invalidate()
		return fmt.Errorf("reopen %s store: %w", d.domain, errors.Join(err, publishErr))
	}
	if publishErr != nil {
		return publishErr
	}
	// Another reader can pin an older generation. Retry reclamation after
	// the next publication without treating the committed change as failed.
	if _, err = d.writer.Collect(ctx, current, 1, true); err != nil && !errors.Is(err, indicis.ErrBusy) {
		if errors.Is(err, indicis.ErrAmbiguous) {
			d.invalidate()
		}
		return fmt.Errorf("collect %s generations: %w", d.domain, err)
	}
	return nil
}

func (d *indicisDomain) SortedIDs(ctx context.Context) ([]string, error) {
	return d.FilteredIDs(ctx, nil)
}

func (d *indicisDomain) FilteredIDs(ctx context.Context, filters map[string]string) ([]string, error) {
	req := d.query(domainQuery{Filters: filters})
	return d.collectIDs(ctx, slices.Values([]indicis.Query{req}))
}

func (d *indicisDomain) FileIDs(ctx context.Context, analyzer string, paths []string) ([]string, error) {
	if len(paths) == 0 {
		return nil, ctx.Err()
	}
	// Indicis 0.3 permits 128 predicate nodes per query. Reserve three for
	// All, analyzer equality, and Any. Deduplicate before splitting so the
	// same row cannot occur in two batches.
	const perQuery = 128 - 3
	keys := slices.Clone(paths)
	slices.Sort(keys)
	keys = slices.Compact(keys)
	return d.collectIDs(ctx, func(yield func(indicis.Query) bool) {
		for batch := range slices.Chunk(keys, perQuery) {
			files := make([]any, len(batch))
			for i, path := range batch {
				files[i] = map[string]any{"eq": []string{"file", path}}
			}
			filter := map[string]any{"all": []any{
				map[string]any{"eq": []string{"analyzer", analyzer}},
				map[string]any{"any": files},
			}}
			if !yield(indicis.Query{Namespaces: []string{d.domain}, Filter: filter}) {
				return
			}
		}
	})
}

// Pin one generation for every batch and page. Never drive a replacement
// from a truncated or duplicated set of IDs, regardless of ranking order.
func (d *indicisDomain) collectIDs(ctx context.Context, queries iter.Seq[indicis.Query]) ([]string, error) {
	d.mu.RLock()
	defer d.mu.RUnlock()
	if d.domain != "findings" && d.domain != "survey" {
		return nil, indicis.ErrInvalid
	}
	if d.reader == nil {
		return nil, indicis.ErrClosed
	}
	if d.bulk != nil {
		return nil, indicis.ErrBusy
	}
	gen, err := d.reader.Generation(ctx)
	if err != nil {
		return nil, err
	}
	var ids []string
	for req := range queries {
		req.Limit = 4096
		var total int
		for {
			page, st, err := d.reader.Search(ctx, req)
			if err != nil {
				return nil, err
			}
			if st.Generation != gen {
				return nil, indicis.ErrStaleGeneration
			}
			if req.Offset == 0 {
				total = page.Total
			}
			if page.Total != total || len(page.Hits) != min(req.Limit, total-req.Offset) {
				return nil, fmt.Errorf("incomplete %s page at offset %d: %w", d.domain, req.Offset, errProjectionDrift)
			}
			for _, h := range page.Hits {
				if h.Namespace != d.domain || h.ID == "" {
					return nil, errProjectionDrift
				}
				ids = append(ids, h.ID)
			}
			req.Offset += len(page.Hits)
			if req.Offset == total {
				break
			}
		}
	}
	slices.Sort(ids)
	if len(slices.Compact(ids)) != len(ids) {
		return nil, fmt.Errorf("duplicate %s ID during enumeration: %w", d.domain, errProjectionDrift)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return ids, nil
}

func (d *indicisDomain) Lookup(ids []string) ([][]byte, error) {
	d.mu.RLock()
	defer d.mu.RUnlock()
	if d.reader == nil {
		return nil, indicis.ErrClosed
	}
	if d.bulk != nil {
		return nil, indicis.ErrBusy
	}
	out := make([][]byte, len(ids))
	base, limit := 0, 128
	for base < len(ids) {
		batch := ids[base:min(len(ids), base+limit)]
		keys := make([]indicis.Key, len(batch))
		for i, id := range batch {
			keys[i] = indicis.Key{Namespace: d.domain, ID: id}
		}
		rows, _, err := d.reader.LookupBytes(context.Background(), keys, "data")
		// A page of valid evidence blobs can exceed the native response
		// budget. Retry a smaller page on the same snapshot without skipping
		// a key or masking errors on individual records.
		if errors.Is(err, indicis.ErrLimit) && len(batch) > 1 {
			limit = len(batch) / 2
			continue
		}
		if err != nil {
			return nil, err
		}
		if len(rows) != len(batch) {
			return nil, errProjectionDrift
		}
		for i, row := range rows {
			if !row.Found {
				continue
			}
			if !row.Present || row.Null {
				return nil, fmt.Errorf("%s row %q has no payload: %w", d.domain, batch[i], errProjectionDrift)
			}
			out[base+i] = row.Value
		}
		base += len(batch)
	}
	return out, nil
}

func (d *indicisDomain) Count() (uint64, error) {
	d.mu.RLock()
	defer d.mu.RUnlock()
	if d.reader == nil {
		return 0, indicis.ErrClosed
	}
	if d.bulk != nil {
		return 0, indicis.ErrBusy
	}
	result, _, err := d.reader.Search(context.Background(), indicis.Query{Namespaces: []string{d.domain}, Limit: 1})
	return uint64(result.Total), err
}

// Quote each user term before combining alternatives. Indicis also accepts
// exclusions, anchors and escapes, which have no special meaning here.
var escapeDomainText = strings.NewReplacer("\\", "\\\\", "\"", "\\\"")

func (d *indicisDomain) query(q domainQuery) indicis.Query {
	req := indicis.Query{Namespaces: []string{d.domain}, Offset: q.Offset}
	var predicates []any
	for _, field := range slices.Sorted(maps.Keys(q.Filters)) {
		predicates = append(predicates, map[string]any{"eq": []string{field, q.Filters[field]}})
	}
	text := strings.TrimSpace(q.Text)
	// A single explicit field term can be translated without passing the
	// legacy engine's query language through to the native syntax parser.
	if field, value, ok := strings.Cut(text, ":"); ok && value != "" && (!strings.ContainsAny(value, " \t\n") || strings.HasPrefix(value, "\"") && strings.HasSuffix(value, "\"")) {
		value = strings.Trim(value, "\"")
		switch field {
		case "title", "detail", "name", "content":
			if field == "title" || field == "content" {
				field = "text"
			}
			predicates = append(predicates, map[string]any{"contains": []string{field, strings.ToLower(value)}})
			text = ""
		case "analyzer", "severity", "file", "category", "kind", "accepted", "agent", "plan", "tags":
			predicates = append(predicates, map[string]any{"eq": []string{field, value}})
			text = ""
		}
	}
	if len(predicates) > 0 {
		req.Filter = map[string]any{"all": predicates}
	}
	var terms []string
	if len(text) >= 2 && text[0] == '"' && text[len(text)-1] == '"' && !strings.Contains(text[1:len(text)-1], "\"") {
		terms = []string{text[1 : len(text)-1]}
	} else {
		terms = strings.Fields(text)
	}
	fuzzy := d.domain == "memory"
	var quoted []string
	for _, word := range terms {
		if len(terms) > 1 && (word == "OR" || word == "|") {
			continue
		}
		fuzzy = fuzzy && utf8.RuneCountInString(word) >= 3
		quoted = append(quoted, "\""+escapeDomainText.Replace(strings.ToLower(word))+"\"")
	}
	if len(terms) == 1 && !strings.ContainsAny(terms[0], " \t\n") {
		// Plain literal queries can use the native posting shortcuts.
		req.Text = strings.ToLower(terms[0])
	} else if len(quoted) > 0 {
		req.Text = strings.Join(quoted, " | ")
		req.Syntax = true
	}
	if d.domain == "memory" && req.Text != "" {
		req.Fuzzy = fuzzy
		// Preserve recall for any single word, but prefer a contiguous
		// command when requested and a durable hit for repeated identifiers.
		phrase := map[string]any{"contains": []string{"text", strings.ToLower(strings.Join(terms, " "))}}
		durable := map[string]any{"not": map[string]any{"eq": []string{"category", "session"}}}
		req.Context = map[string]any{"preferences": []any{
			map[string]any{"filter": phrase, "weight": 2},
			map[string]any{"filter": map[string]any{"all": []any{phrase, durable}}, "weight": 8},
		}}
	}
	return req
}

func (d *indicisDomain) Search(q domainQuery) ([]domainHit, error) {
	d.mu.RLock()
	defer d.mu.RUnlock()
	if d.reader == nil {
		return nil, indicis.ErrClosed
	}
	if d.bulk != nil {
		return nil, indicis.ErrBusy
	}
	req := d.query(q)
	if q.Limit == 0 {
		q.Limit = 20
	}
	var out []domainHit
	// Native requests have a 10,000-hit window. Page on the same reader
	// for larger or unrestricted requests without dropping the tail.
	for {
		req.Limit = 1024
		if q.Limit > 0 {
			req.Limit = min(req.Limit, q.Limit-len(out))
		}
		result, _, err := d.reader.Search(context.Background(), req)
		if err != nil {
			return nil, fmt.Errorf("search %s: %w", d.domain, err)
		}
		for _, hit := range result.Hits {
			out = append(out, domainHit{ID: hit.ID, Score: hit.Score})
		}
		req.Offset += len(result.Hits)
		if len(out) == q.Limit || req.Offset >= result.Total || len(result.Hits) < req.Limit {
			return out, nil
		}
	}
}
