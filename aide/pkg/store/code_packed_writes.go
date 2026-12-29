//go:build indicis_backend

package store

import (
	"errors"
	"fmt"
	"slices"

	"github.com/jmylchreest/aide/aide/pkg/code"
)

func (d *packedData) stats() (*code.IndexStats, error) {
	s := &code.IndexStats{Files: len(d.files)}
	for _, info := range d.files {
		s.Symbols += info.S
		s.References += info.R
	}
	return s, nil
}

// The indexer supplies a barrier spanning a whole source update. Independent
// callers get a single-batch barrier and read their own writes on return.
func (d *packedData) indexFiles(files []code.FileBatch) error {
	d.owner.writeMu.Lock()
	defer d.owner.writeMu.Unlock()
	return d.writeLocked(files, false)
}

func (d *packedData) writeLocked(files []code.FileBatch, clearing bool) error {
	s := d.owner
	if d.closed || d.failed {
		return fmt.Errorf("packed code store unavailable")
	}
	if d.pending != nil {
		if clearing {
			return fmt.Errorf("cannot clear during a checkout update")
		}
		return s.stagePacked(d.pending, files)
	}
	next, err := s.beginPackedLocked()
	if err != nil {
		return err
	}
	next.clearing = clearing
	if err = s.stagePacked(next, files); err != nil {
		return errors.Join(err, s.abortPackedUpdate(next))
	}
	return s.finishPackedChanges(next)
}

func (d *packedData) clear() error {
	d.owner.writeMu.Lock()
	defer d.owner.writeMu.Unlock()
	// The empty catalog retains the allocation counter so a stale search
	// key can never identify an unrelated file after a clear.
	batch := make([]code.FileBatch, 0, len(d.files))
	for _, path := range d.paths() {
		batch = append(batch, code.FileBatch{Path: path, Removed: true})
	}
	return d.writeLocked(batch, true)
}

func (d *packedData) clearFile(path string) error {
	return d.indexFiles([]code.FileBatch{{Path: path, Removed: true}})
}

// Legacy row-level calls rewrite only the owning file. Invalidate the
// source hash because the changed rows no longer prove a complete parse.
func (d *packedData) editLocked(path string, edit func(*code.FileBatch)) error {
	if path == "" {
		return fmt.Errorf("file path is required")
	}
	if d.closed || d.failed || d.pending != nil {
		return fmt.Errorf("packed code store not ready for file edit")
	}
	b := code.FileBatch{Path: path}
	if v, ok := d.files[path]; ok {
		var err error
		b.ModTime, b.SizeBytes = v.Info.ModTime, v.Info.SizeBytes
		if b.Symbols, err = d.syms(path, v); err != nil {
			return err
		}
		if b.References, err = d.refs(path); err != nil {
			return err
		}
	}
	edit(&b)
	return d.writeLocked([]code.FileBatch{b}, false)
}

func (d *packedData) clearFileReferences(path string) error {
	d.owner.writeMu.Lock()
	defer d.owner.writeMu.Unlock()
	if _, ok := d.files[path]; !ok {
		return nil
	}
	return d.editLocked(path, func(b *code.FileBatch) { b.References = nil })
}

func (d *packedData) deleteSymbol(id string) error {
	d.owner.writeMu.Lock()
	defer d.owner.writeMu.Unlock()
	sym, err := d.getSymbol(id)
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	return d.editLocked(sym.FilePath, func(b *code.FileBatch) {
		b.Symbols = slices.DeleteFunc(b.Symbols, func(v *code.Symbol) bool { return v.ID == id })
	})
}

func (d *packedData) addSymbol(sym *code.Symbol) error {
	if sym == nil {
		return fmt.Errorf("nil symbol")
	}
	d.owner.writeMu.Lock()
	defer d.owner.writeMu.Unlock()
	return d.editLocked(sym.FilePath, func(b *code.FileBatch) {
		if sym.ID != "" {
			b.Symbols = slices.DeleteFunc(b.Symbols, func(v *code.Symbol) bool { return v.ID == sym.ID })
		}
		b.Symbols = append(b.Symbols, sym)
	})
}

func (d *packedData) addReference(ref *code.Reference) error {
	if ref == nil {
		return fmt.Errorf("nil reference")
	}
	d.owner.writeMu.Lock()
	defer d.owner.writeMu.Unlock()
	return d.editLocked(ref.FilePath, func(b *code.FileBatch) {
		if ref.ID != "" {
			b.References = slices.DeleteFunc(b.References, func(v *code.Reference) bool { return v.ID == ref.ID })
		}
		b.References = append(b.References, ref)
	})
}

func (d *packedData) setFileInfo(info *code.FileInfo) error {
	if info == nil {
		return fmt.Errorf("nil file metadata")
	}
	d.owner.writeMu.Lock()
	defer d.owner.writeMu.Unlock()
	return d.editLocked(info.Path, func(b *code.FileBatch) {
		b.ModTime, b.SizeBytes = info.ModTime, info.SizeBytes
		b.ContentHash, b.ParserFingerprint = info.ContentHash, info.ParserFingerprint
	})
}
