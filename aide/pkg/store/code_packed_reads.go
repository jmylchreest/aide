//go:build indicis_backend

package store

import (
	"cmp"
	"container/heap"
	"fmt"
	"slices"
	"strings"

	"github.com/jmylchreest/aide/aide/pkg/code"
)

// The caller holds the view read lock across each operation, including
// multi-file reads. No method here calls back into the locking facade.
func (d *packedData) getFileSymbols(path string) ([]*code.Symbol, error) {
	info, ok := d.files[path]
	if !ok {
		return nil, ErrNotFound
	}
	return d.syms(path, info)
}

func (d *packedData) getFileInfo(path string) (*code.FileInfo, error) {
	info, ok := d.files[path]
	if !ok {
		return nil, ErrNotFound
	}
	rows, err := d.storedSyms(path, info)
	if err != nil {
		return nil, err
	}
	f := info.Info
	f.SymbolIDs = make([]string, len(rows))
	for i := range rows {
		f.SymbolIDs[i] = rows[i].ID
	}
	return &f, nil
}

// Catalog enumeration is metadata-only. Callers needing IDs for a file
// use getFileInfo. The survey checks the catalog's per-file symbol count.
func (d *packedData) listAllFileInfo() ([]*code.FileInfo, error) {
	out := make([]*code.FileInfo, 0, len(d.files))
	for _, path := range d.paths() {
		f := d.files[path].Info
		f.SymbolIDs = nil
		out = append(out, &f)
	}
	return out, nil
}

func (d *packedData) seedFile(path, hash, parser string) (code.FileBatch, error) {
	f := code.FileBatch{Path: path, ContentHash: hash, ParserFingerprint: parser}
	info, ok := d.files[path]
	if !ok || hash == "" || parser == "" || info.Info.ContentHash != hash || info.Info.ParserFingerprint != parser {
		return f, ErrNotFound
	}
	syms, err := d.syms(path, info)
	if err != nil {
		return f, err
	}
	refs, err := d.fileReferenceCandidates(path, nil)
	if err != nil {
		return f, err
	}
	// The decoded pages belong to this call. The destination assigns its
	// own public IDs, even when the source and destination share a parser.
	for _, sym := range syms {
		sym.ID = ""
	}
	for _, ref := range refs {
		ref.ID = ""
	}
	f.ModTime, f.SizeBytes = info.Info.ModTime, info.Info.SizeBytes
	f.Symbols, f.References = syms, refs
	return f, nil
}

// The primary locator maps file chunks, not public IDs. Scan one file at
// a time for reverse lookups and return a detached record on the first hit.
func (d *packedData) getSymbol(id string) (*code.Symbol, error) {
	for path, info := range d.files {
		if info.S == 0 {
			continue
		}
		rows, err := d.storedSyms(path, info)
		if err != nil {
			return nil, err
		}
		for i := range rows {
			if rows[i].ID == id {
				sym := rows[i].Symbol
				return &sym, nil
			}
		}
	}
	return nil, ErrNotFound
}

func (d *packedData) getReference(id string) (*code.Reference, error) {
	for path, info := range d.files {
		if info.R == 0 {
			continue
		}
		refs, err := d.refs(path)
		if err != nil {
			return nil, err
		}
		for _, ref := range refs {
			if ref.ID == id {
				return ref, nil
			}
		}
	}
	return nil, ErrNotFound
}

func referenceIDOrder(a, b *code.Reference) int { return strings.Compare(a.ID, b.ID) }

func (d *packedData) fileReferenceCandidates(path string, names []string) ([]*code.Reference, error) {
	if names != nil && len(names) == 0 {
		return nil, nil
	}
	refs, err := d.refs(path)
	if err != nil {
		return nil, err
	}
	if names != nil {
		refs = slices.DeleteFunc(refs, func(r *code.Reference) bool {
			for _, name := range names {
				if strings.Contains(r.SymbolName, name) {
					return false
				}
			}
			return true
		})
	}
	if len(refs) == 0 {
		return nil, nil
	}
	slices.SortFunc(refs, referenceIDOrder)
	return refs, nil
}

// Bolt enumerates IDs in byte order. Packed pages are in file order and
// surviving IDs can predate their neighbours after a partial reindex.
// Keep the worst selected result at the root so a limit bounds memory
// without changing which records survive. A negative limit requests all.
type packedSelection[T any] struct {
	rows  []*T
	limit int
	order func(*T, *T) int
}

func (s *packedSelection[T]) Len() int           { return len(s.rows) }
func (s *packedSelection[T]) Less(i, j int) bool { return s.order(s.rows[i], s.rows[j]) > 0 }
func (s *packedSelection[T]) Swap(i, j int)      { s.rows[i], s.rows[j] = s.rows[j], s.rows[i] }
func (s *packedSelection[T]) Push(x any)         { s.rows = append(s.rows, x.(*T)) }
func (s *packedSelection[T]) Pop() any {
	i := len(s.rows) - 1
	x := s.rows[i]
	s.rows[i] = nil
	s.rows = s.rows[:i]
	return x
}

func (s *packedSelection[T]) offer(row *T) {
	if s.limit < 0 {
		s.rows = append(s.rows, row)
	} else if len(s.rows) < s.limit {
		// Pointers into a []storedSymbol would retain the whole decoded page.
		saved := *row
		heap.Push(s, &saved)
	} else if s.order(row, s.rows[0]) < 0 {
		*s.rows[0] = *row
		heap.Fix(s, 0)
	}
}

func (s *packedSelection[T]) sorted() []*T {
	slices.SortFunc(s.rows, s.order)
	return s.rows
}

func (d *packedData) listAllSymbols(limit int) ([]*code.Symbol, error) {
	if limit == 0 {
		limit = 1000
	}
	out := packedSelection[code.Symbol]{limit: limit, order: func(a, b *code.Symbol) int {
		return strings.Compare(a.ID, b.ID)
	}}
	for path, info := range d.files {
		if info.S == 0 {
			continue
		}
		rows, err := d.storedSyms(path, info)
		if err != nil {
			return nil, err
		}
		for i := range rows {
			out.offer(&rows[i].Symbol)
		}
	}
	return out.sorted(), nil
}

func (d *packedData) listAllReferences(limit int) ([]*code.Reference, error) {
	if limit == 0 {
		limit = 1000
	}
	return d.selectReferences(nil, limit)
}

func (d *packedData) searchReferences(opts code.ReferenceSearchOptions) ([]*code.Reference, error) {
	limit := opts.Limit
	if limit <= 0 {
		limit = 100
	}
	return d.selectReferences(&opts, limit)
}

func (d *packedData) selectReferences(opts *code.ReferenceSearchOptions, limit int) ([]*code.Reference, error) {
	out := packedSelection[code.Reference]{limit: limit, order: referenceIDOrder}
	for path, info := range d.files {
		if info.R == 0 || opts != nil && !strings.Contains(path, opts.FilePath) {
			continue
		}
		refs, err := d.refs(path)
		if err != nil {
			return nil, fmt.Errorf("read references for %q: %w", path, err)
		}
		for _, ref := range refs {
			if opts != nil && (ref.SymbolName != opts.SymbolName || opts.Kind != "" && ref.Kind != opts.Kind) {
				continue
			}
			out.offer(ref)
		}
	}
	return out.sorted(), nil
}

func (d *packedData) topReferencedSymbols(limit int, kind string) ([]*code.SymbolRefCount, error) {
	if limit <= 0 {
		limit = 25
	}
	// Only names and counts survive the first pass. A single pass over
	// definitions resolves exact names without recursive search or locking.
	type tally struct {
		count      int
		file, kind string
		definition bool
	}
	counts := make(map[string]tally)
	for path, info := range d.files {
		if info.R == 0 {
			continue
		}
		refs, err := d.moduleReferences(path)
		if err != nil {
			return nil, err
		}
		for _, ref := range refs {
			if ref.Name == "" {
				continue
			}
			v := counts[ref.Name]
			v.count++
			counts[ref.Name] = v
		}
	}
	if len(counts) == 0 {
		return nil, nil
	}
	for _, path := range d.paths() {
		info := d.files[path]
		if info.S == 0 {
			continue
		}
		rows, err := d.storedSyms(path, info)
		if err != nil {
			return nil, err
		}
		for i := range rows {
			sym := &rows[i].Symbol
			v, ok := counts[sym.Name]
			if !ok || kind != "" && sym.Kind != kind {
				continue
			}
			def := hasDefinitionBody(sym)
			// Paths are already lexical. Prefer definitions, then shallower paths.
			if v.file != "" && (v.definition && !def || v.definition == def && strings.Count(v.file, "/") <= strings.Count(path, "/")) {
				continue
			}
			v.file, v.kind, v.definition = path, sym.Kind, def
			counts[sym.Name] = v
		}
	}
	out := packedSelection[code.SymbolRefCount]{limit: limit, order: func(a, b *code.SymbolRefCount) int {
		return cmp.Or(cmp.Compare(b.Count, a.Count), strings.Compare(a.Symbol, b.Symbol))
	}}
	var candidate code.SymbolRefCount
	for name, v := range counts {
		if kind != "" && v.kind != kind {
			continue
		}
		candidate = code.SymbolRefCount{Symbol: name, Count: v.count, File: v.file, Kind: v.kind}
		out.offer(&candidate)
	}
	return out.sorted(), nil
}
