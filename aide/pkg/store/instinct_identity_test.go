package store

import (
	"path/filepath"
	"testing"

	"github.com/jmylchreest/aide/aide/pkg/instinct"
)

func TestProposalMergesDistinctSessionEvidence(t *testing.T) {
	s, e := NewBoltStore(filepath.Join(t.TempDir(), "test.db"))
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	candidate := func(session, id string) instinct.Proposal {
		return instinct.Proposal{Shape: "repetition", SessionID: session, Evidence: instinct.Evidence{ObserveEventIDs: []string{id}}, ProposedInstinct: instinct.ProposedMemory{Content: "observed " + id, Tags: []string{"instinct_key:cat guide"}}}
	}
	a := candidate("one", "a")
	if e := s.AddInstinctProposal(&a); e != nil {
		t.Fatal(e)
	}
	for _, session := range []string{"two", "two"} {
		b := candidate(session, "b")
		if e := s.AddInstinctProposal(&b); e != nil {
			t.Fatal(e)
		}
	}
	rows, e := s.ListInstinctProposals(InstinctFilter{SessionID: "two"})
	if e != nil || len(rows) != 1 || rows[0].ID != a.ID || len(rows[0].Evidence.ObserveEventIDs) != 2 || len(rows[0].Evidence.CrossSessionIDs) != 1 {
		t.Fatalf("unexpected rows: %+v err=%v", rows, e)
	}
}
