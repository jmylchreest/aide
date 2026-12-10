package loom

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestConfiguredGlobsRefreshWhenMatchesChange(t *testing.T) {
	home := t.TempDir()
	write := func(name, content string) {
		t.Helper()
		path := filepath.Join(home, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(".aide/config/aide.json", `{"loom":{"enabled":true,"includes":[
		{"provider":"file","id":"shared","kind":"decision","glob":".aide/shared/decisions/**/*.md"},
		{"provider":"file","id":"prompts","kind":"guidance","glob":"prompts/**/*.md"},
		{"provider":"file","id":"missing","kind":"reference","path":"missing.md"}
	 ]}}`)
	write(".aide/shared/decisions/DECISIONS.md", "# Generated documentation")
	write(".aide/shared/decisions/style/1.md", "---\ntopic: style\ndecision: Old decision.\ncreated_at: 2026-01-01T00:00:00Z\n---\n")
	write(".aide/shared/decisions/style/2.md", "---\ntopic: style\ndecision: Current decision.\ncreated_at: 2026-01-02T00:00:00Z\n---\n")
	write("prompts/claude.md", "# Review changes closely")
	write("prompts/nested/agents.md", "# Run focused tests")

	cache := new(snapshotCache)
	first := cache.refresh(home)
	if len(first.Records) != 3 || !strings.Contains(string(first.Records[0]), "Current decision.") ||
		first.Sources[1].Status != "ok" || first.Sources[2].Status != "ok" || first.Sources[3].Status != "failed" {
		t.Fatalf("unexpected snapshot: %+v", first)
	}
	write("prompts/nested/extra.md", "# Record results")
	second := cache.refresh(home)
	if len(second.Records) != 4 || second.Hash == first.Hash || second.Sources[1].Hash != first.Sources[1].Hash {
		t.Fatalf("new match did not update the expected source: %+v", second)
	}
	if err := os.Remove(filepath.Join(home, "prompts", "nested", "extra.md")); err != nil {
		t.Fatal(err)
	}
	if got := cache.refresh(home); got.Hash != first.Hash {
		t.Fatal("removing the added match did not restore the original snapshot")
	}
}
