package grpcapi

import (
	"context"
	"errors"
	"testing"

	"github.com/jmylchreest/aide/aide/pkg/store"
)

type checkedCodeStore struct {
	store.CodeIndexStore
	checks int
	err    error
}

func (c *checkedCodeStore) CheckSearchIndex() error { c.checks++; return c.err }

func TestCheckSearchIndexes(t *testing.T) {
	a, b := &checkedCodeStore{err: errors.New("unavailable")}, &checkedCodeStore{}
	s := &Server{checkouts: &checkoutManager{owners: map[string]checkoutOwner{
		"a": {server: &Server{codeStore: a}},
		"b": {server: &Server{codeStore: b}},
	}}}
	if err := s.CheckSearchIndexes(context.Background()); !errors.Is(err, a.err) {
		t.Fatalf("lost repair error: %v", err)
	}
	if a.checks != 1 || b.checks != 1 {
		t.Fatalf("expected one check per checkout, got %d and %d", a.checks, b.checks)
	}
}
