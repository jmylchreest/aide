//go:build indicis_backend

package store

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strconv"
	"time"

	idx "github.com/jmylchreest/indicis/go"
)

// The Indicis commit manifest identifies the search blocks and postings.
// Generation numbers alone can coincide across unrelated clean builds.
type packedPin struct {
	Generation uint64 `json:"generation"`
	Manifest   string `json:"manifest"`
}

func searchPin(dir string, gen uint64) (packedPin, error) {
	if gen == 0 {
		return packedPin{}, nil
	}
	data, err := os.ReadFile(filepath.Join(dir, "commit-"+strconv.FormatUint(gen, 10)))
	if err != nil {
		return packedPin{}, err
	}
	return packedPin{Generation: gen, Manifest: fmt.Sprintf("%x", sha256.Sum256(data))}, nil
}

func (s *CodeStore) checkPackedPair() error {
	d, e := s.pages(), s.nativeSearch()
	if d.closed || d.failed {
		return fmt.Errorf("packed index unavailable, rebuild the derived code index")
	}
	if d.writer != nil || d.pending != nil {
		return fmt.Errorf("unfinished code index update")
	}
	entries, err := os.ReadDir(e.dir)
	if err != nil {
		return err
	}
	if d.pin.Generation == 0 {
		if len(entries) != 0 || d.pin.Manifest != "" {
			return fmt.Errorf("unpaired search data, rebuild the derived code index")
		}
		for _, info := range d.files {
			if info.S > 0 {
				return fmt.Errorf("missing search pin for indexed symbols")
			}
		}
		return nil
	}
	if len(entries) == 0 {
		return fmt.Errorf("missing pinned search store")
	}
	if err := e.ensureReader(packedContext); err != nil {
		return err
	}
	gen, err := e.reader.Generation(packedContext)
	if err != nil {
		return err
	}
	pin, err := searchPin(e.dir, gen)
	if err != nil {
		return err
	}
	if pin != d.pin {
		return fmt.Errorf("mismatched search and primary stores, rebuild the derived code index")
	}
	return nil
}

// packedChanges runs under LockIndex. Keep the published catalog immutable
// until both candidate readers can resolve the same set of symbol IDs.
func (s *CodeStore) packedChanges() (func() error, error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	next, err := s.beginPackedLocked()
	if err != nil {
		return nil, err
	}
	return func() error {
		s.writeMu.Lock()
		defer s.writeMu.Unlock()
		return s.finishPackedChanges(next)
	}, nil
}

func (s *CodeStore) beginPackedLocked() (*packedData, error) {
	live, e := s.pages(), s.nativeSearch()
	if live.closed || live.failed || live.pending != nil || live.writer != nil || e.holding || e.dirty {
		return nil, fmt.Errorf("packed code store is not ready for an update")
	}
	next := &packedData{
		dir: live.dir, gen: live.gen, reader: live.reader, cat: live.cat,
		files: maps.Clone(live.files), byID: maps.Clone(live.byID), nextFile: live.nextFile, pin: live.pin,
	}
	s.viewMu.Lock()
	defer s.viewMu.Unlock()
	if e.reader == nil {
		entries, err := os.ReadDir(e.dir)
		if err != nil {
			return nil, err
		}
		if len(entries) > 0 {
			if err = e.ensureReader(packedContext); err != nil {
				return nil, err
			}
		}
	}
	live.pending = next
	e.holding = true
	s.retainPrevious = true
	return next, nil
}

// A submitted journal group can already be durable. Discard unsubmitted
// search edits, leave the incomplete marker and serve only the last pair.
func (s *CodeStore) abortPackedUpdate(next *packedData) error {
	live, e := s.pages(), s.nativeSearch()
	live.failed = true
	live.pending = nil
	var err error
	if e.writer != nil {
		err = e.writer.Discard()
		e.writer = nil
	}
	e.dirty = false
	if e.db != nil {
		e.db.Close()
		e.db = nil
	}
	if next.writer != nil {
		err = errors.Join(err, next.writer.Close())
		next.writer = nil
	}
	err = errors.Join(err, next.parts.close())
	next.parts, next.buffered = nil, nil
	next.delta = idx.Changes{}
	if next.reader != nil && next.reader != live.reader {
		next.reader.Close()
		next.reader = nil
	}
	return err
}

func (s *CodeStore) finishPackedChanges(next *packedData) (err error) {
	live, e := s.pages(), s.nativeSearch()
	if next != live.pending {
		return fmt.Errorf("packed update already finished")
	}
	candidate := extCodeSearch{dir: e.dir, pool: e.pool}
	defer func() {
		if live.pending == next {
			if candidate.reader != nil {
				candidate.reader.Close()
			}
			err = errors.Join(err, s.abortPackedUpdate(next))
		}
	}()
	if next.failed {
		return fmt.Errorf("failed packed batch")
	}
	changed := e.dirty
	wrote := next.writer != nil
	if changed {
		if err = e.flushGeneration(packedContext); err != nil {
			return err
		}
		if next.pin, err = searchPin(e.dir, e.gen); err != nil {
			return err
		}
	}
	began := time.Now()
	if wrote {
		if err = next.flushPrimary(); err != nil {
			return err
		}
		// Borrowing the old reader for delta calculation ends here.
		next.reader = nil
		if err = next.reopen(); err != nil {
			return err
		}
	}
	if changed {
		if err = candidate.openReader(packedContext); err != nil {
			return err
		}
		g, err := candidate.reader.Generation(packedContext)
		if err != nil {
			return err
		}
		if g != e.gen {
			return fmt.Errorf("search generation %d, expected %d", g, e.gen)
		}
	}
	if live.checkpoint != nil {
		if err = live.checkpoint("prepared"); err != nil {
			return err
		}
	}
	if wrote {
		if err = os.Remove(live.dir + ".incomplete"); err != nil {
			return err
		}
	}
	prepared := time.Since(began)
	waiting := time.Now()
	s.viewMu.Lock()
	acquired := time.Now()
	oldPrimary, oldGen := live.reader, live.gen
	var oldSearch *idx.CollectionReader
	live.reader, live.files, live.gen, live.cat = next.reader, next.files, next.gen, next.cat
	live.byID, live.nextFile, live.pin = next.byID, next.nextFile, next.pin
	live.pending = nil
	if changed {
		oldSearch, e.reader = e.reader, candidate.reader
	}
	e.recent = nil
	s.retainPrevious = false
	s.viewMu.Unlock()
	swapped := time.Now()
	if s.onFileChange != nil {
		if next.clearing {
			s.onFileChange("")
		} else {
			for _, p := range next.notifications {
				s.onFileChange(p)
			}
		}
	}

	// The write lock drained all old queries. Keep holding set while the
	// writer is collecting so new queries never enter ensureReader.
	if oldSearch != nil {
		oldSearch.Close()
	}
	if oldPrimary != nil && oldPrimary != next.reader {
		oldPrimary.Close()
	}
	if live.checkpoint != nil {
		err = live.checkpoint("swapped")
	}
	if wrote {
		err = errors.Join(err, live.collectPrimary(oldGen))
	}
	if changed {
		err = errors.Join(err, e.collectGeneration(packedContext))
		// A failed collection must not republish an already visible pair.
		e.dirty = false
		e.writer = nil
		e.db.Close()
		e.db = nil
	}
	s.viewMu.Lock()
	e.holding = false
	s.viewMu.Unlock()
	indicisTrace("paired publication reused=%d prepare=%v drain=%v exclusive=%v cleanup=%v", next.moved, prepared, acquired.Sub(waiting), swapped.Sub(acquired), time.Since(swapped))
	if err != nil {
		return fmt.Errorf("updated packed readers, cleanup failed: %w", err)
	}
	return nil
}

func (d *packedData) collectPrimary(oldGen uint64) error {
	db, err := idx.OpenWriter(packedContext, d.dir)
	if err != nil {
		return err
	}
	_, err = db.Collect(packedContext, d.gen, 1, true)
	db.Close()
	if err != nil {
		return err
	}
	if oldGen != d.gen && oldGen != 0 {
		old := d.dir + ".keys-" + strconv.FormatUint(oldGen, 10)
		for _, f := range []string{old, old + ".sha"} {
			if err := os.Remove(f); err != nil && !os.IsNotExist(err) {
				return err
			}
		}
	}
	return nil
}

// A close cannot commit a partially staged checkout.
func (d *packedData) close() error {
	if d.closed {
		return nil
	}
	d.closed = true
	s := d.owner
	var err error
	if d.pending != nil {
		err = errors.Join(fmt.Errorf("incomplete packed update"), s.abortPackedUpdate(d.pending))
	} else if d.failed {
		err = fmt.Errorf("incomplete packed update")
	}
	if d.reader != nil {
		d.reader.Close()
		d.reader = nil
	}
	return errors.Join(err, s.ext.close(), d.lock.Unlock())
}
