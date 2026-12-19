package store

import (
	"path/filepath"
	"sync"
	"testing"

	"github.com/jmylchreest/aide/aide/pkg/observe"

	"github.com/jmylchreest/aide/aide/pkg/instinct"
	"github.com/jmylchreest/aide/aide/pkg/memory"
)

func TestPromotionRetryAndDraft(t *testing.T) {
	st, err := NewCombinedStore(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	p := &instinct.Proposal{ProposedInstinct: instinct.ProposedMemory{Category: "instinct", Content: "[DRAFT — rewrite] template", Tags: []string{"draft", "instinct_key:read"}}}
	if err := st.AddInstinctProposal(p); err != nil {
		t.Fatal(err)
	}
	old := &memory.Memory{Category: "instinct", Content: "earlier guidance", Tags: []string{"instinct_key:read"}}
	if err := st.AddMemory(old); err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{"", "  ", p.ProposedInstinct.Content, "password=" + "blue-otter-42"} {
		if _, err := st.AcceptInstinctProposal(p.ID, text, nil); err == nil {
			t.Fatalf("accepted draft %q", text)
		}
	}
	events, err := st.ListObserveEvents(ObserveFilter{Kind: observe.KindRejection})
	if err != nil || len(events) != 1 || events[0].Category != "secret_detected" || events[0].Name != "instinct_promote" {
		t.Fatal("lost promotion rejection on rollback")
	}
	var wg sync.WaitGroup
	ids := make(chan string, 8)
	for range 8 {
		wg.Go(func() {
			m, err := st.AcceptInstinctProposal(p.ID, "Reviewed guidance", nil)
			if err != nil {
				t.Error(err)
				return
			}
			ids <- m.ID
		})
	}
	wg.Wait()
	close(ids)
	proposal, err := st.GetInstinctProposal(p.ID)
	if err != nil {
		t.Fatal(err)
	}
	for id := range ids {
		if id != proposal.AcceptedMemoryID {
			t.Errorf("duplicate %s", id)
		}
	}
	records, err := st.ListMemories(memory.SearchOptions{IncludeAll: true})
	if err != nil || len(records) != 2 {
		t.Fatalf("records=%d err=%v", len(records), err)
	}
	m, err := st.AcceptInstinctProposal(p.ID, "", nil)
	if err != nil || memory.HasTag(m.Tags, "draft") || !memory.HasTag(m.Tags, "supersedes:"+old.ID) {
		t.Fatalf("retry: %+v %v", m, err)
	}
	previous, err := st.GetMemory(old.ID)
	if err != nil || !memory.HasTag(previous.Tags, "superseded_by:"+m.ID) {
		t.Fatal(previous, err)
	}
}
