package handler

import (
	"context"
	"encoding/json"
	"os/exec"
	"strings"
	"testing"
)

func TestSwarmAncestry(t *testing.T) {
	root := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = root
		cmd.Env = append(cmd.Environ(), "GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=test@example.org", "GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=test@example.org", "GIT_CONFIG_NOSYSTEM=1", "HOME="+root)
		data, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %s", args, data)
		}
		return strings.TrimSpace(string(data))
	}
	git("init", "-b", "main")
	git("commit", "--allow-empty", "-m", "base")
	base := git("rev-parse", "HEAD")
	git("checkout", "-b", "feature/export")
	git("checkout", "-b", "reader")
	git("commit", "--allow-empty", "-m", "parse")
	tip := git("rev-parse", "HEAD")
	record, err := json.Marshal(SwarmIntegration{Target: "feature/export", Head: "spoof", Workers: []SwarmRevision{{Agent: "reader", Commit: tip, Inclusion: "included"}, {Commit: "--help", Inclusion: "included"}, {Commit: strings.Repeat("0", 40)}}})
	if err != nil {
		t.Fatal(err)
	}
	run := func() SwarmIntegration { return integration(context.Background(), root, string(record)) }
	initial := run()
	if initial.Head != base || initial.Workers[0].Inclusion != "unconfirmed" || initial.Workers[1].Inclusion != "unknown" || initial.Workers[2].Inclusion != "unknown" {
		t.Fatalf("before merge: %+v", initial)
	}
	git("checkout", "feature/export")
	git("merge", "--no-ff", "reader", "-m", "integrate")
	git("branch", "-d", "reader")
	merged := git("rev-parse", "HEAD")
	git("checkout", "main")
	final := run()
	if final.Head != merged || git("rev-parse", "HEAD") != base || final.Workers[0].Inclusion != "included" {
		t.Fatalf("after merge: %+v", final)
	}
}

func TestSwarmNoEvidence(t *testing.T) {
	for _, record := range []string{"{", `{"target":"../../bad","head":"fake","workers":[{"inclusion":"included"}]}`, `{"target":"absent","head":"fake"}`} {
		result := integration(context.Background(), t.TempDir(), record)
		if result.Head != "" || len(result.Workers) > 0 && result.Workers[0].Inclusion != "unknown" {
			t.Fatalf("unexpected evidence: %+v", result)
		}
	}
}
