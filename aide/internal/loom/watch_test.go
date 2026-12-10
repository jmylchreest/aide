package loom

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/jmylchreest/aide/aide/pkg/personalcontext"
)

func TestWatcherPublishesChangesWithoutARead(t *testing.T) {
	home := t.TempDir()
	config := filepath.Join(home, ".aide", "config", "aide.json")
	if err := os.MkdirAll(filepath.Dir(config), 0o700); err != nil {
		t.Fatal(err)
	}
	write := func(path, text string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	replaceConfig := func(cfg settings) {
		t.Helper()
		data, err := json.Marshal(map[string]settings{"loom": cfg})
		if err != nil {
			t.Fatal(err)
		}
		staging := config + ".tmp"
		write(staging, string(data))
		if err := os.Rename(staging, config); err != nil {
			t.Fatal(err)
		}
	}
	await := func(description string, want func(*watchedSnapshot) bool) *watchedSnapshot {
		t.Helper()
		deadline := time.Now().Add(4 * time.Second)
		for time.Now().Before(deadline) {
			if observed := liveSnapshot.Load(); observed != nil && observed.home == home && want(observed) {
				return observed
			}
			time.Sleep(15 * time.Millisecond)
		}
		t.Fatalf("did not observe %s via filesystem events", description)
		return nil
	}
	contents := func(snapshot *watchedSnapshot) []string {
		records, _ := personalcontext.DecodeRecords(snapshot.cache.Response)
		values := make([]string, 0, len(records))
		for _, record := range records {
			values = append(values, record.Content)
		}
		return values
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- watchSources(ctx, home, nil) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("watcher: %v", err)
		}
	})
	await("initial disabled snapshot", func(s *watchedSnapshot) bool { return !s.inputs.Enabled })

	cfg := settings{Enabled: true, Includes: []fileSource{
		{ID: "rules", Provider: "file", Glob: "~/agents.d/**/*.md", Kind: "guidance"},
	}}
	replaceConfig(cfg)
	await("config activation", func(s *watchedSnapshot) bool { return s.inputs.Enabled })

	rules := filepath.Join(home, "agents.d", "nested")
	if err := os.MkdirAll(rules, 0o700); err != nil {
		t.Fatal(err)
	}
	guide := filepath.Join(rules, "testing.md")
	write(guide, "First rule.")
	first := await("new nested guide", func(s *watchedSnapshot) bool {
		return slices.Contains(contents(s), "First rule.")
	})

	write(guide, "Newer rule.")
	await("edited guide", func(s *watchedSnapshot) bool {
		return s != first && slices.Contains(contents(s), "Newer rule.")
	})
	if err := os.Remove(guide); err != nil {
		t.Fatal(err)
	}
	await("guide removal", func(s *watchedSnapshot) bool { return len(contents(s)) == 0 })

	cfg.Teams = []string{"maintainers"}
	replaceConfig(cfg)
	await("team config edit", func(s *watchedSnapshot) bool {
		return slices.Equal(s.inputs.Teams, cfg.Teams)
	})

	decisionDir := filepath.Join(home, ".aide", "personal", "decisions", "new-policy")
	if err := os.MkdirAll(decisionDir, 0o700); err != nil {
		t.Fatal(err)
	}
	write(filepath.Join(decisionDir, "123.md"), "---\ntopic: new-policy\ndecision: Follow tests.\ncreated_at: 2025-01-01T00:00:00Z\n---\n\n# new-policy\n\n**Decision:** Follow tests.\n")
	await("created managed decision", func(s *watchedSnapshot) bool {
		return slices.Contains(contents(s), "Follow tests.")
	})

	if err := os.Remove(config); err != nil {
		t.Fatal(err)
	}
	await("config removal", func(s *watchedSnapshot) bool { return !s.inputs.Enabled && len(contents(s)) == 0 })
}
