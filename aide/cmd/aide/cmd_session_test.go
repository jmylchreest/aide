package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jmylchreest/aide/aide/pkg/code"
	"github.com/jmylchreest/aide/aide/pkg/config"
	"github.com/jmylchreest/aide/aide/pkg/memory"
	"github.com/jmylchreest/aide/aide/pkg/personalcontext"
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
	t.Setenv("AIDE_CONTEXT_INJECTION_ENABLED", "")
	prior := config.Get()
	t.Cleanup(func() { config.Set(prior) })
	mustLoad(t, childRoot)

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
	sessionFetchContext(backend, "child", 10, true, &result)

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

func TestSessionHarnessContextIsRequestScoped(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	guide := filepath.Join(dir, "AGENTS.md")
	other := filepath.Join(dir, "other.md")
	for _, file := range []string{guide, other} {
		if err := os.WriteFile(file, []byte("Shared rule"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	alias := filepath.Join(dir, "alias.md")
	if err := os.Symlink(guide, alias); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	initial := sessionLoom{Hash: "initial"}
	initial.Read.Records = []personalcontext.Record{
		{Kind: "guidance", SourceID: "shared", SourcePath: "AGENTS.md", SourceFileID: personalcontext.SourceFileID(guide), Content: "Shared rule", Hash: "guidance-1"},
		{Kind: "reference", SourceFileID: personalcontext.SourceFileID(other), Content: "Shared rule", Hash: "guidance-2"},
		{Kind: "decision", SourceFileID: personalcontext.SourceFileID(guide), Content: "Shared rule", Hash: "decision-1"},
	}
	report := func(paths ...string) *strings.Reader {
		t.Helper()
		data, err := json.Marshal(map[string][]string{"already_injected": paths})
		if err != nil {
			t.Fatal(err)
		}
		return strings.NewReader(string(data))
	}
	filtered, err := initial.withHarnessContext(report(alias, filepath.Join(dir, "missing.md")))
	if err != nil {
		t.Fatal(err)
	}
	if filtered.Hash == initial.Hash || len(filtered.Read.Records) != 2 ||
		filtered.Read.Records[0].Hash != "guidance-2" || filtered.Read.Records[1].Kind != "decision" ||
		len(filtered.Suppressed) != 1 || filtered.Suppressed[0].Path != "AGENTS.md" {
		t.Fatalf("unexpected filtered context: %+v", filtered)
	}
	unfiltered, err := initial.withHarnessContext(report())
	if err != nil || unfiltered.Hash != initial.Hash || len(unfiltered.Read.Records) != 3 {
		t.Fatalf("another request lost its guidance: %+v, %v", unfiltered.Read.Records, err)
	}
	if err := os.Remove(alias); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(other, alias); err != nil {
		t.Fatal(err)
	}
	retargeted, err := initial.withHarnessContext(report(alias))
	if err != nil || len(retargeted.Read.Records) != 2 || retargeted.Read.Records[0].Hash != "guidance-1" {
		t.Fatalf("retargeted link did not match the new file: %+v, %v", retargeted.Read.Records, err)
	}
}
