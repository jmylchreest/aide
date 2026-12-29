package codeindex

import (
	"context"
	"errors"

	"github.com/jmylchreest/aide/aide/pkg/code"
	"github.com/jmylchreest/aide/aide/pkg/store"
)

// fileWrites bounds parse batches independently of the publication boundary.
// The caller owns LockIndex until finish returns, including on cancellation.
type fileWrites struct {
	ctx      context.Context
	store    store.CodeIndexStore
	result   *Result
	progress func(Progress) error
	maxFiles int
	batch    []code.FileBatch
	bytes    int64
	rows     int
	publish  func() error
}

func (w *fileWrites) add(f code.FileBatch) error {
	w.batch = append(w.batch, f)
	w.bytes += f.SizeBytes
	w.rows += len(f.Symbols) + len(f.References)
	if len(w.batch) >= w.maxFiles || w.rows >= 16384 || w.bytes >= 8<<20 {
		return w.flush()
	}
	return nil
}

func (w *fileWrites) flush() error {
	if len(w.batch) == 0 {
		return nil
	}
	if err := w.ctx.Err(); err != nil {
		return err
	}
	if w.publish == nil {
		if owner, ok := w.store.(interface{ BeginChanges() (func() error, error) }); ok {
			publish, err := owner.BeginChanges()
			if err != nil {
				return err
			}
			w.publish = publish
		}
	}
	if err := commitFiles(w.ctx, w.store, w.batch, w.result, w.progress); err != nil {
		return err
	}
	clear(w.batch)
	w.batch = w.batch[:0]
	w.bytes, w.rows = 0, 0
	return nil
}

// Publish only batches already submitted. A failure halfway through a walk
// must not submit the partial batch or hide an earlier error.
func (w *fileWrites) finish(err *error) {
	if w.publish != nil {
		if e := w.publish(); e != nil {
			*err = errors.Join(*err, e)
		}
	}
}

func commitFiles(ctx context.Context, cs store.CodeIndexStore, batch []code.FileBatch, result *Result, progress func(Progress) error) error {
	if len(batch) == 0 {
		return nil
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if bulk, ok := cs.(interface{ IndexFiles([]code.FileBatch) error }); ok {
		if err := bulk.IndexFiles(batch); err != nil {
			return err
		}
	} else {
		for _, f := range batch {
			if f.Removed {
				if err := cs.ClearFileReferences(f.Path); err != nil {
					return err
				}
				if err := cs.ClearFile(f.Path); err != nil {
					return err
				}
				continue
			}
			if err := cs.IndexFileBatch(f.Path, f.Symbols, f.References, f.ModTime, f.SizeBytes); err != nil {
				return err
			}
		}
	}
	for _, f := range batch {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if f.Removed {
			result.Removed++
			continue
		}
		result.Indexed++
		result.Symbols += len(f.Symbols)
		result.References += len(f.References)
		if progress != nil {
			if err := progress(Progress{Path: f.Path, Symbols: len(f.Symbols)}); err != nil {
				return err
			}
		}
	}
	return nil
}
