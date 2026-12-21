package store

import (
	"strconv"
	"strings"
	"testing"

	"github.com/jmylchreest/aide/aide/pkg/memory"
)

func TestLosingClaimCannotComplete(t *testing.T) {
	s, closeDB := setupTestDB(t)
	defer closeDB()
	task := &memory.Task{ParentSessionID: "lab", Status: memory.TaskStatusPending}
	if err := s.AddTask(task); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ClaimTask(task.ID, "R"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ClaimTask(task.ID, "C"); err != ErrAlreadyClaimed {
		t.Fatal(err)
	}
	if err := s.CompleteTask(task.ID, "loser"); err == nil {
		t.Fatal("losing client completed R's task")
	}
}

func TestTerminalResultSurvivesRetry(t *testing.T) {
	s, closeDB := setupTestDB(t)
	defer closeDB()
	task := &memory.Task{Status: memory.TaskStatusPending}
	if err := s.AddTask(task); err != nil {
		t.Fatal(err)
	}
	if err := s.CompleteTask(task.ID, "first"); err != nil {
		t.Fatal(err)
	}
	if err := s.CompleteTask(task.ID, "replacement"); err == nil {
		t.Fatal("terminal result overwritten")
	}
}

func TestCompletionProofAndConcurrentRetries(t *testing.T) {
	s, cleanup := setupTestDB(t)
	defer cleanup()
	tasks := []string{"one", "two"}
	claims := make([]*memory.Task, 0, len(tasks))
	for _, id := range tasks {
		if err := s.AddTask(&memory.Task{ID: id, Title: "keep", ParentSessionID: "lab", Status: memory.TaskStatusPending}); err != nil {
			t.Fatal(err)
		}
		if s.CompleteTask(id, "premature") == nil {
			t.Fatal("completed unclaimed swarm task")
		}
		c, err := s.ClaimTaskInWorktree(id, "same-agent", "worker")
		if err != nil || c.ClaimToken == "" {
			t.Fatal("missing proof", err)
		}
		claims = append(claims, c)
	}
	token := claims[0].ClaimToken
	before, err := s.GetTask("one")
	if err != nil || before.ClaimToken != "" || before.Worktree != "worker" {
		t.Fatal("public task", err)
	}
	list, err := s.ListTasks(memory.TaskStatusClaimed)
	if err != nil || len(list) != 2 || list[0].ClaimToken != "" || list[1].ClaimToken != "" {
		t.Fatal("public list", err)
	}
	for _, wrong := range []string{"", "same-agent", claims[1].ClaimToken} {
		if s.CompleteClaim("one", "wrong", wrong) == nil {
			t.Fatal("accepted invalid proof")
		}
	}
	if s.UpdateTask(claims[0]) == nil {
		t.Fatal("generic update bypass")
	}
	after, err := s.GetTask("one")
	if err != nil || *after != *before {
		t.Fatal("denied write changed claim")
	}
	start := make(chan struct{})
	done := make(chan string, 16)
	for i := range 16 {
		go func() {
			<-start
			result := strconv.Itoa(i)
			if s.CompleteClaim("one", result, token) != nil {
				result = ""
			}
			done <- result
		}()
	}
	close(start)
	var wins []string
	for range 16 {
		if result := <-done; result != "" {
			wins = append(wins, result)
		}
	}
	if len(wins) != 1 {
		t.Fatalf("accepted results %v", wins)
	}
	finished, err := s.GetTask("one")
	if err != nil || finished.CompletedAt.IsZero() {
		t.Fatal("missing completion", err)
	}
	before.Status = memory.TaskStatusDone
	before.Result = wins[0]
	before.CompletedAt = finished.CompletedAt
	if *finished != *before {
		t.Fatal("wrong winner or metadata changed")
	}
	for _, retry := range []string{wins[0], "other"} {
		if s.CompleteClaim("one", retry, token) == nil {
			t.Fatal("accepted replay")
		}
	}
	if s.UpdateTask(claims[0]) == nil {
		t.Fatal("reopened terminal task")
	}
	unchanged, err := s.GetTask("one")
	if err != nil || *unchanged != *finished {
		t.Fatal("terminal evidence changed")
	}
}

func TestPreTokenClaimRequiresReconciliation(t *testing.T) {
	s, closeDB := setupTestDB(t)
	defer closeDB()
	// AddTask writes the plain Task JSON used before claim digests.
	task := &memory.Task{Status: memory.TaskStatusClaimed, ClaimedBy: "old"}
	if err := s.AddTask(task); err != nil {
		t.Fatal(err)
	}
	for _, token := range []string{"", "old"} {
		if err := s.CompleteClaim(task.ID, "unverified", token); err == nil || !strings.Contains(err.Error(), "reconcile") {
			t.Fatalf("legacy completion: %v", err)
		}
	}
	saved, err := s.GetTask(task.ID)
	if err != nil || saved.Status != memory.TaskStatusClaimed || saved.Result != "" {
		t.Fatalf("legacy claim changed: %+v, %v", saved, err)
	}
}
