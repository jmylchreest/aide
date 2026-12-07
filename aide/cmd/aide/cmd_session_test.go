package main

import (
	"strings"
	"testing"

	"github.com/jmylchreest/aide/aide/pkg/code"
	"github.com/jmylchreest/aide/aide/pkg/memory"
)

func TestBudgetStateDisabled(t *testing.T) {
	// budget <= 0 disables the cap — every take() succeeds.
	bs := &budgetState{budget: 0}
	for i := 0; i < 100; i++ {
		if !bs.take(strings.Repeat("x", 1000)) {
			t.Fatalf("disabled budget rejected take at iteration %d", i)
		}
	}
}

func TestBudgetStateDropsLowerRanked(t *testing.T) {
	item := strings.Repeat("x", 60)
	cost := code.EstimateTokensForText(item)
	// Budget fits exactly one item, not two.
	bs := &budgetState{budget: cost, remaining: cost}

	if !bs.take(item) {
		t.Fatal("first item should be kept")
	}
	if bs.take(item) {
		t.Fatal("second item should be dropped — over budget")
	}
}

func TestBudgetStateAlwaysKeepsTopItem(t *testing.T) {
	// A single item larger than the entire budget is still kept (a match beats
	// an empty injection), but it consumes the budget so nothing else fits.
	huge := strings.Repeat("x", 4000)
	bs := &budgetState{budget: 1, remaining: 1}

	if !bs.take(huge) {
		t.Fatal("top item must always be kept even when over budget")
	}
	if bs.take("small") {
		t.Fatal("subsequent item should be dropped after budget consumed")
	}
}

func TestSessionMemoryProjectTags(t *testing.T) {
	_, childRoot := cascadeFixture(t)
	t.Setenv("AIDE_CASCADE_DISABLED", "1")
	t.Setenv("AIDE_MEMORY_INJECT", "off")

	backend, err := NewBackend(computeDBPath(childRoot))
	if err != nil {
		t.Fatal(err)
	}
	defer backend.Close()

	for _, item := range []struct {
		content string
		tags    []string
	}{
		{"tagless", nil},
		{"general discovery", []string{"source:discovered", "session:general"}},
		{"matching project", []string{"project:child", "session:matching"}},
		{"multiple projects", []string{"project:other", "project:child"}},
		{"different project", []string{"project:other", "session:other"}},
		{"general summary", []string{"session:general", "session-summary"}},
		{"matching summary", []string{"project:child", "session:matching", "session-summary"}},
		{"different project summary", []string{"project:other", "session:other", "session-summary"}},
		{"forgotten", []string{"forget"}},
		{"partial", []string{"partial"}},
	} {
		if _, err := backend.AddMemory(item.content, "learning", item.tags); err != nil {
			t.Fatal(err)
		}
	}

	var result SessionInitResult
	sessionFetchContext(backend, "child", 10, &result)

	got := make(map[string]bool)
	for _, m := range result.ProjectMemories {
		got[m.Content] = true
	}
	for _, want := range []string{"tagless", "general discovery", "matching project", "multiple projects"} {
		if !got[want] {
			t.Errorf("eligible memory %q was not injected", want)
		}
		delete(got, want)
	}
	if len(got) != 0 {
		t.Errorf("unexpected injected memories: %v", got)
	}
	sessions := make(map[string]bool)
	for _, session := range result.RecentSessions {
		sessions[session.SessionID] = true
		if len(session.Memories) != 1 || !memory.HasTag(session.Memories[0].Tags, "session-summary") {
			t.Errorf("recent session %q should contain only its summary: %+v", session.SessionID, session.Memories)
		}
	}
	if len(sessions) != 2 || !sessions["general"] || !sessions["matching"] {
		t.Errorf("unexpected recent session groups: %v", sessions)
	}
}
