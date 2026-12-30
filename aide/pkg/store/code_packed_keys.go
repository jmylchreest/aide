//go:build indicis_backend

package store

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/jmylchreest/aide/aide/pkg/code"
	idx "github.com/jmylchreest/indicis/go"
)

// Length prefixes keep integer order at base-36 boundaries. Indicis uses
// namespace and ID to break ties before AIDE gets its navigation window.
func packedToken(n uint64) string {
	b := strconv.FormatUint(n, 36)
	return string(rune('a'+len(b)-1)) + b
}

func (d *packedData) restorePaths() error {
	if d.files == nil {
		return fmt.Errorf("missing file catalog")
	}
	paths := make(map[string]string, len(d.files))
	for path, info := range d.files {
		key := packedToken(info.FileID)
		if path == "" || path != info.Info.Path || info.FileID == 0 || info.FileID >= d.nextFile || paths[key] != "" {
			return fmt.Errorf("invalid file key %q for %q", key, path)
		}
		paths[key] = path
	}
	d.byID = paths
	return nil
}

// Push the file restriction into the native candidate set. Filtering a
// truncated result in Go can hide the only hit in the requested file.
func (d *packedData) namespaces(fragment string) []string {
	var matches []string
	for key, path := range d.byID {
		if strings.Contains(path, fragment) {
			matches = append(matches, key)
		}
	}
	slices.Sort(matches)
	return matches
}

// The file page owns the path. Slots identify live search records within
// that file, independently of the public ULID and current line number.
type storedSymbol struct {
	code.Symbol
	Slot uint64 `json:"slot"`
}

func (d *packedData) storedSyms(path string, info pageInfo) ([]storedSymbol, error) {
	var rows []storedSymbol
	if info.S > 0 {
		// Bound speculative allocation from persisted metadata. Larger
		// pages grow during decode, and the full count is checked below.
		rows = make([]storedSymbol, 0, min(info.S, 128))
	}
	if err := d.read("symbols", path, info.SC, &rows); err != nil {
		return nil, err
	}
	if len(rows) != info.S {
		return nil, fmt.Errorf("wrong symbols %s", path)
	}
	seen := make(map[uint64]bool, len(rows))
	for i := range rows {
		r := &rows[i]
		if r.FilePath != "" || r.Slot == 0 || r.ID == "" || seen[r.Slot] {
			return nil, fmt.Errorf("invalid symbol slot %d for %q", r.Slot, path)
		}
		seen[r.Slot] = true
		r.FilePath = path
	}
	return rows, nil
}

func symbolsOf(rows []storedSymbol) []*code.Symbol {
	if len(rows) == 0 {
		return nil
	}
	syms := make([]*code.Symbol, len(rows))
	for i := range rows {
		syms[i] = &rows[i].Symbol
	}
	return syms
}

func (d *packedData) stageSymbols(path string, info pageInfo, current []*code.Symbol, del *[]idx.Key, add *[]idx.Record) ([]storedSymbol, error) {
	prev, err := d.storedSyms(path, info)
	if err != nil {
		return nil, err
	}
	var deleted []string
	var added []*code.Symbol
	d.moved += packedSearchDelta(path, symbolsOf(prev), current, &deleted, &added)
	ns := packedToken(info.FileID)
	slots := make(map[string]uint64, len(prev))
	var last uint64
	for _, row := range prev {
		if slots[row.ID] != 0 {
			return nil, fmt.Errorf("duplicate stored symbol %q in %q", row.ID, path)
		}
		slots[row.ID] = row.Slot
		last = max(last, row.Slot)
	}
	for _, id := range deleted {
		*del = append(*del, idx.Key{Namespace: ns, ID: packedToken(slots[id])})
		delete(slots, id)
	}
	// Keep surviving slots across reordering and line shifts. Never assign
	// a slot that the same bulk write deletes, even if a ULID was supplied.
	for _, s := range added {
		if last == ^uint64(0) || slots[s.ID] != 0 {
			return nil, fmt.Errorf("cannot allocate slot for %q in %q", s.ID, path)
		}
		last++
		slots[s.ID] = last
		*add = append(*add, packedRecord(ns, packedToken(last), s))
	}
	rows := make([]storedSymbol, len(current))
	for i, s := range current {
		slot := slots[s.ID]
		if slot == 0 {
			return nil, fmt.Errorf("missing or duplicate symbol %q in %q", s.ID, path)
		}
		rows[i] = storedSymbol{Symbol: *s, Slot: slot}
		rows[i].FilePath = ""
		delete(slots, s.ID)
	}
	return rows, nil
}

func packedRecord(namespace, id string, s *code.Symbol) idx.Record {
	name := strings.ToLower(s.Name)
	fields := map[string]string{"kind": s.Kind, "lang": s.Language}
	if name != "" && hasDefinitionBody(s) {
		fields["definition"] = name
	}
	if s.Signature != "" {
		fields["signature"] = strings.ToLower(s.Signature)
	}
	if s.DocComment != "" {
		fields["doc"] = strings.ToLower(s.DocComment)
	}
	return idx.Record{Namespace: namespace, ID: id, Text: name, Fields: fields}
}
