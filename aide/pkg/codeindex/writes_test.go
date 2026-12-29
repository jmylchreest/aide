package codeindex

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"testing"

	"github.com/jmylchreest/aide/aide/pkg/code"
	"github.com/jmylchreest/aide/aide/pkg/grammar"
	"github.com/jmylchreest/aide/aide/pkg/store"
)

// Exercise publication independently of a particular store. In particular,
// callers must see both the first write error and any subsequent close error.
type recordingStore struct {
	store.CodeIndexStore
	locked                bool
	active                bool
	began, finished       int
	batches               []int
	edits                 map[string]bool
	old                   []string
	failWrite, failFinish error
}

func (s *recordingStore) LockIndex() func() {
	s.locked = true
	return func() { s.locked = false }
}

func (s *recordingStore) IndexedPaths() ([]string, error) { return s.old, nil }

func (s *recordingStore) BeginChanges() (func() error, error) {
	if !s.locked || s.active {
		return nil, errors.New("invalid begin")
	}
	s.began++
	s.active = true
	s.edits = make(map[string]bool)
	return func() error {
		if !s.locked || !s.active {
			return errors.New("invalid finish")
		}
		s.active = false
		s.finished++
		return s.failFinish
	}, nil
}

func (s *recordingStore) IndexFiles(batch []code.FileBatch) error {
	if !s.active || !s.locked {
		return errors.New("write outside barrier")
	}
	for _, f := range batch {
		if _, ok := s.edits[f.Path]; ok {
			return fmt.Errorf("duplicate edit for %q", f.Path)
		}
		s.edits[f.Path] = f.Removed
	}
	s.batches = append(s.batches, len(batch))
	return s.failWrite
}

func TestWatcherPublishesOnceAcrossBatches(t *testing.T) {
	root := t.TempDir()
	var paths []string
	for i := range 1025 {
		paths = append(paths, fmt.Sprintf("deleted%04d.go", i))
	}
	paths = append(paths, paths[0], filepath.Join(root, paths[0]))
	s := &recordingStore{failFinish: errors.New("publish failed")}
	r, err := ApplyChanges(t.Context(), s, nil, root, paths)
	if !errors.Is(err, s.failFinish) || r.Removed != 1025 || !slices.Equal(s.batches, []int{1024, 1}) || s.began != 1 || s.finished != 1 || s.locked {
		t.Fatalf("reconcile = %+v, %v, batches %v, begin %d, finish %d", r, err, s.batches, s.began, s.finished)
	}
}

func TestFullWalkPublishesStaleAndNewTogether(t *testing.T) {
	root := t.TempDir()
	put(t, root, "changed.go", "package p\nfunc New(){}\n")
	parser := code.NewParser(grammar.NewCompositeLoader())
	defer parser.Close()
	s := &recordingStore{old: []string{"changed.go", "deleted.go", "deleted.go"}, failFinish: errors.New("publish failed")}
	r, err := Run(t.Context(), s, parser, root, []string{"changed.go", "."}, true, nil, nil)
	if !errors.Is(err, s.failFinish) || r.Indexed != 1 || r.Removed != 1 || len(s.edits) != 2 || s.edits["changed.go"] || !s.edits["deleted.go"] || s.began != 1 || s.finished != 1 || s.locked {
		t.Fatalf("reconcile = %+v, %v, store %+v", r, err, s)
	}
}

func TestWatcherJoinsWriteAndPublicationErrors(t *testing.T) {
	s := &recordingStore{failWrite: errors.New("write failed"), failFinish: errors.New("publish failed")}
	_, err := ApplyChanges(t.Context(), s, nil, t.TempDir(), []string{"gone.go"})
	if !errors.Is(err, s.failWrite) || !errors.Is(err, s.failFinish) || s.finished != 1 || s.locked {
		t.Fatalf("reconcile = %v, store %+v", err, s)
	}
}

func TestFullWalkClosesPublicationOnCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	root := t.TempDir()
	put(t, root, "keep.go", "package p\nfunc Keep(){}")
	parser := code.NewParser(grammar.NewCompositeLoader())
	defer parser.Close()
	s := &recordingStore{old: []string{"other.go"}}
	_, err := Run(ctx, s, parser, root, nil, true, nil, func(Progress) error { cancel(); return ctx.Err() })
	if !errors.Is(err, context.Canceled) || s.finished != 1 || s.locked || len(s.edits) != 1 {
		t.Fatalf("reconcile = %v, store %+v", err, s)
	}
}
