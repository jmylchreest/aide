package store

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jmylchreest/aide/aide/pkg/memory"
)

const boardKey = "swarm:integration:parent"

func publishVerification(s *BoltStore, id, prev, revision, status string) error {
	v := verification{Target: "target", Revision: revision, Attempt: id, Previous: prev, Status: status}
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return s.SetState(&memory.State{Key: boardKey, Value: string(data)})
}

func boardSnapshot(t *testing.T, s *BoltStore, key string) verification {
	t.Helper()
	st, err := s.GetState(key)
	if err != nil {
		t.Fatal(err)
	}
	var v verification
	if err = json.Unmarshal([]byte(st.Value), &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func TestVerificationConcurrentRetry(t *testing.T) {
	s, closeDB := setupTestDB(t)
	defer closeDB()
	head := strings.Repeat("a", 40)
	publish := func(id, prev, status string) error { return publishVerification(s, id, prev, head, status) }
	for _, status := range []string{"pending", "passed"} {
		if err := publish("one", "", status); err != nil {
			t.Fatal(err)
		}
	}
	start := make(chan struct{})
	results := make(chan error, 2)
	for _, name := range []string{"two", "three"} {
		go func() { <-start; results <- publish(name, "one", "pending") }()
	}
	close(start)
	first, second := <-results, <-results
	if (first == nil) == (second == nil) {
		t.Fatal("expected exactly one winning retry")
	}
	v := boardSnapshot(t, s, boardKey)
	if v.Check != nil || v.Status != "pending" {
		t.Fatal(v)
	}
	if publish("one", "", "passed") == nil || publish("one", v.Attempt, "pending") == nil || publishVerification(s, v.Attempt, "", strings.Repeat("b", 40), "passed") == nil {
		t.Fatal("accepted stale result, reused attempt or wrong revision")
	}
	if err := publish(v.Attempt, "", "cancelled"); err != nil {
		t.Fatal(err)
	}
	if publish(v.Attempt, "", "passed") == nil || s.SetState(&memory.State{Key: boardKey, Value: "{}"}) == nil {
		t.Fatal("cancelled attempt revived")
	}
	if boardSnapshot(t, s, boardKey).Check != nil || boardSnapshot(t, s, "swarm:verification:parent:one").Check.Result != "passed" {
		t.Fatal("history")
	}
	for _, status := range []string{"pending", "passed"} {
		if err := publish("fresh", v.Attempt, status); err != nil {
			t.Fatal(err)
		}
	}
	if boardSnapshot(t, s, "swarm:verification:parent:"+v.Attempt).Status != "cancelled" {
		t.Fatal("lost cancellation")
	}
}

func TestHandoffTargetMovesBeforeClaim(t *testing.T) {
	root := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", root, "-c", "user.name=Test", "-c", "user.email=test@example.invalid", "-c", "commit.gpgsign=false"}, args...)...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%v: %s", err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "-b", "target")
	git("commit", "--allow-empty", "-m", "H")
	head := git("rev-parse", "HEAD")
	worker := filepath.Join(root, "worker")
	git("worktree", "add", "--detach", worker, head)
	if err := os.MkdirAll(filepath.Join(root, ".aide", "memory"), 0700); err != nil {
		t.Fatal(err)
	}
	s, err := NewBoltStore(filepath.Join(root, ".aide", "memory", "memory.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	task := &memory.Task{ParentSessionID: "parent", Status: memory.TaskStatusPending}
	if err = s.AddTask(task); err != nil {
		t.Fatal(err)
	}
	verify := func(id, prev, rev string) {
		for _, status := range []string{"pending", "passed"} {
			if err := publishVerification(s, id, prev, rev, status); err != nil {
				t.Fatal(err)
			}
		}
	}
	verify("one", "", head)
	h := memory.TaskHandoff{TaskID: task.ID, ParentSessionID: "parent", Revision: head, Worktree: worker, Attempt: "one", Release: true}
	dirty := filepath.Join(worker, "unverified")
	checkDirty := func() {
		t.Helper()
		if err := os.WriteFile(dirty, []byte("unverified"), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := s.HandoffTask(h); err == nil || !strings.Contains(err.Error(), "clean") {
			t.Fatalf("dirty checkout accepted or wrong error (release=%t): %v", h.Release, err)
		}
		got, err := s.GetTask(task.ID)
		if err != nil || got.Status != memory.TaskStatusPending || got.ClaimedBy != "" || (h.Release && got.Attempt != "") {
			t.Fatalf("dirty checkout mutated task: %+v, %v", got, err)
		}
		if err := os.Remove(dirty); err != nil {
			t.Fatal(err)
		}
	}
	checkDirty()
	if _, err = s.HandoffTask(h); err != nil {
		t.Fatal(err)
	}
	if _, err = s.ClaimTask(task.ID, "C"); err == nil || s.CompleteTask(task.ID, "premature") == nil || s.UpdateTask(task) == nil || s.AddTask(task) == nil {
		t.Fatal("unguarded bypass")
	}
	h.Release = false
	h.AgentID = "C"
	checkDirty()
	wrong := h
	wrong.ParentSessionID = "other"
	if _, err = s.HandoffTask(wrong); err == nil {
		t.Fatal("wrong session")
	}
	wrong = h
	wrong.Worktree = root
	if _, err = s.HandoffTask(wrong); err == nil {
		t.Fatal("different checkout")
	}
	verify("two", "one", head)
	if _, err = s.HandoffTask(h); err == nil {
		t.Fatal("stale same-revision attempt")
	}
	h.Attempt = "two"
	if _, err = s.HandoffTask(h); err == nil {
		t.Fatal("missing release")
	}
	h.Release = true
	if _, err = s.HandoffTask(h); err != nil {
		t.Fatal(err)
	}
	git("commit", "--allow-empty", "-m", "J")
	h.Release = false
	if _, err = s.HandoffTask(h); err == nil || !strings.Contains(err.Error(), "target is") {
		t.Fatalf("stale target: %v", err)
	}
	if got, err := s.GetTask(task.ID); err != nil || got.Status != memory.TaskStatusPending || got.ClaimedBy != "" {
		t.Fatalf("side effects: %+v %v", got, err)
	}
	h.Revision = git("rev-parse", "HEAD")
	h.Attempt = "three"
	h.Release = true
	verify("three", "two", h.Revision)
	if _, err = s.HandoffTask(h); err == nil {
		t.Fatal("stale worker")
	}
	git("-C", worker, "checkout", "--detach", h.Revision)
	if _, err = s.HandoffTask(h); err != nil {
		t.Fatal(err)
	}
	h.Release = false
	if got, err := s.HandoffTask(h); err != nil || got.ClaimedBy != "C" {
		t.Fatalf("fresh claim: %+v %v", got, err)
	}
	if _, err = s.HandoffTask(h); err != ErrAlreadyClaimed {
		t.Fatal(err)
	}
}

func TestVerificationUpgrade(t *testing.T) {
	s, closeDB := setupTestDB(t)
	defer closeDB()
	legacy := &memory.State{Key: boardKey, Value: `{"target":"target","workers":[{"agent":"A"}],"check":{"result":"passed"}}`}
	if err := s.SetState(legacy); err != nil {
		t.Fatal(err)
	}
	head := strings.Repeat("f", 40)
	for _, status := range []string{"pending", "incomplete"} {
		if err := publishVerification(s, "one", "", head, status); err != nil {
			t.Fatal(err)
		}
		v := boardSnapshot(t, s, boardKey)
		if v.Check != nil || string(v.Workers) != `[{"agent":"A"}]` {
			t.Fatalf("upgrade: %+v", v)
		}
	}
	if s.SetState(legacy) == nil {
		t.Fatal("legacy overwrite")
	}
	for _, status := range []string{"pending", "failed"} {
		if err := publishVerification(s, "two", "one", head, status); err != nil {
			t.Fatal(err)
		}
	}
	if got := boardSnapshot(t, s, boardKey); got.Check == nil || got.Check.Result != "failed" {
		t.Fatalf("failed check: %+v", got)
	}
	key := "swarm:verification:parent:one"
	if s.SetState(&memory.State{Key: key, Value: "{}"}) == nil || s.DeleteState(key) == nil {
		t.Fatal("mutable history")
	}
}

func TestClearStatePreservesVerificationHistory(t *testing.T) {
	s, closeDB := setupTestDB(t)
	defer closeDB()
	head := strings.Repeat("b", 40)
	for _, status := range []string{"pending", "cancelled"} {
		if err := publishVerification(s, "one", "", head, status); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.ClearState(""); err != nil {
		t.Fatal(err)
	}
	if err := publishVerification(s, "one", "", head, "pending"); err == nil {
		t.Fatal("clear allowed reuse of a cancelled attempt")
	}
	if got := boardSnapshot(t, s, "swarm:verification:parent:one"); got.Status != "cancelled" {
		t.Fatal(got)
	}
	if err := publishVerification(s, "two", "", head, "pending"); err != nil {
		t.Fatal(err)
	}
}
