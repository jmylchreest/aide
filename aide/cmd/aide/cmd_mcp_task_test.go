package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jmylchreest/aide/aide/pkg/grpcapi"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/jmylchreest/aide/aide/pkg/memory"
	"github.com/jmylchreest/aide/aide/pkg/store"
)

func TestSwarmTaskParentAcrossSharedDaemon(t *testing.T) {
	path := electionRoot(t)
	primary, closePrimary := mustJoin(t, path)
	defer closePrimary()
	worker, closeWorker := mustJoin(t, path)
	defer closeWorker()
	if worker.grpcClient() == nil {
		t.Fatal("expected worker to use the shared daemon")
	}
	ctx := context.Background()
	for _, tc := range []struct {
		server        *MCPServer
		title, parent string
	}{
		{primary, "standalone", ""},
		{primary, "another swarm", "run-2"},
		{worker, "validate CSV", "run-1"},
	} {
		result, _, err := tc.server.handleTaskCreate(ctx, nil, TaskCreateInput{Title: tc.title, ParentSessionID: tc.parent})
		if err != nil {
			t.Fatal(err)
		}
		var created memory.Task
		if err := json.Unmarshal([]byte(extractText(result)), &created); err != nil {
			t.Fatal(err)
		}
		if created.ParentSessionID != tc.parent {
			t.Fatalf("create %s returned parent %q", tc.title, created.ParentSessionID)
		}
		if tc.parent == "run-1" {
			claim, err := worker.store().ClaimTask(created.ID, "validator")
			if err != nil {
				t.Fatal(err)
			}
			if _, err := primary.store().ClaimTask(created.ID, "other"); err != store.ErrAlreadyClaimed {
				t.Fatalf("second claim: %v", err)
			}
			if primary.store().CompleteTask(created.ID, "loser") == nil {
				t.Fatal("loser completed across clients")
			}
			if err := worker.store().CompleteClaim(created.ID, "passed", claim.ClaimToken); err != nil {
				t.Fatal(err)
			}
		}
		saved, err := primary.store().GetTask(created.ID)
		if err != nil {
			t.Fatal(err)
		}
		if saved.ParentSessionID != tc.parent {
			t.Fatalf("stored %s with parent %q", tc.title, saved.ParentSessionID)
		}
	}
	for _, server := range []*MCPServer{worker, primary} {
		for _, tc := range []struct{ parent, status, want, title string }{
			{"", "", "# Tasks (3)", "standalone"},
			{"run-1", "", "# Tasks (1)", "validate CSV"},
			{"run-1", "pending", "No tasks", ""},
			{"run-2", "pending", "# Tasks (1)", "another swarm"},
			{"unknown", "", "No tasks", ""},
		} {
			result, _, err := server.handleTaskList(ctx, nil, TaskListInput{ParentSessionID: tc.parent, Status: tc.status})
			if err != nil {
				t.Fatal(err)
			}
			assertTextContains(t, result, tc.want)
			if tc.title != "" {
				assertTextContains(t, result, tc.title)
			}
		}
	}
}

func verifiedCheckout(t *testing.T) (path, head, worker string) {
	t.Helper()
	path = electionRoot(t)
	root := store.ProjectRootFromDB(path)
	git := func(args ...string) string {
		t.Helper()
		out, err := exec.Command("git", append([]string{"-C", root, "-c", "user.name=Test", "-c", "user.email=test@example.invalid"}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("%v: %s", err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "-b", "target")
	git("commit", "--allow-empty", "-m", "H")
	head = git("rev-parse", "HEAD")
	worker = filepath.Join(root, "worker")
	git("worktree", "add", "--detach", worker, head)
	return path, head, worker
}

func TestVerifiedTaskCLI(t *testing.T) {
	path, head, worker := verifiedCheckout(t)
	primary, stop := mustJoin(t, path)
	defer stop()
	task := &memory.Task{Status: memory.TaskStatusPending, ParentSessionID: "run"}
	if err := primary.store().CreateTask(task); err != nil {
		t.Fatal(err)
	}
	for _, status := range []string{"pending", "passed"} {
		if err := primary.store().SetState(&memory.State{Key: "swarm:integration:run", Value: fmt.Sprintf(`{"target":"target","attempt":"a","revision":%q,"status":%q}`, head, status)}); err != nil {
			t.Fatal(err)
		}
	}
	args := []string{task.ID, "--attempt=a", "--parent-session=run", "--revision=" + head, "--worktree=" + worker}
	if err := cmdTask(path, append([]string{"release"}, args...)); err != nil {
		t.Fatal(err)
	}
	claim := append([]string{"claim"}, args...)
	claim = append(claim, "--agent=C", "--token-only")
	// The checkout can change after dispatch without moving HEAD.
	file := filepath.Join(worker, "change")
	if err := os.WriteFile(file, []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := exec.Command("git", "-C", worker, "add", "change").Run(); err != nil {
		t.Fatal(err)
	}
	if err := cmdTask(path, claim); err == nil || !strings.Contains(err.Error(), "clean") {
		t.Fatalf("claim with staged changes: %v", err)
	}
	if err := exec.Command("git", "-C", worker, "rm", "-f", "change").Run(); err != nil {
		t.Fatal(err)
	}
	var err error
	out := captureStdout(t, func() { err = cmdTask(path, claim) })
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("AIDE_CLAIM_TOKEN", strings.TrimSpace(out))
	if err := cmdTask(path, []string{"complete", task.ID, "--result=checked"}); err != nil {
		t.Fatal(err)
	}
	got, err := primary.store().GetTask(task.ID)
	if err != nil || got.Status != memory.TaskStatusDone || got.Result != "checked" {
		t.Fatalf("completion: %+v %v", got, err)
	}
}

func TestVerifiedTaskAcrossDaemon(t *testing.T) {
	path, head, worker := verifiedCheckout(t)
	primary, stop := mustJoin(t, path)
	defer stop()
	client, closeClient := mustJoin(t, path)
	defer closeClient()
	if client.grpcClient() == nil {
		t.Fatal("expected shared daemon")
	}
	task := &memory.Task{Status: memory.TaskStatusPending, ParentSessionID: "run"}
	if err := primary.store().CreateTask(task); err != nil {
		t.Fatal(err)
	}
	publish := func(status string) error {
		return client.store().SetState(&memory.State{Key: "swarm:integration:run", Value: fmt.Sprintf(`{"target":"target","attempt":"a","revision":%q,"status":%q}`, head, status)})
	}
	if err := publish("pending"); err != nil {
		t.Fatal(err)
	}
	if err := publish("passed"); err != nil {
		t.Fatal(err)
	}
	if publish("passed") == nil {
		t.Fatal("stale RPC accepted")
	}
	result, _, err := client.handleTaskRelease(t.Context(), nil, TaskReleaseInput{TaskID: task.ID, ParentSessionID: "run", Attempt: "a", Revision: head, Worktree: worker})
	if err != nil || result.IsError {
		t.Fatalf("release: %v %v", err, extractText(result))
	}
	if _, err := client.store().ClaimTask(task.ID, "C"); err == nil {
		t.Fatal("ordinary claim succeeded")
	}
	result, _, err = client.handleTaskClaim(t.Context(), nil, TaskClaimInput{TaskID: task.ID, AgentID: "C", ParentSessionID: "run", Attempt: "a", Revision: head, Worktree: worker})
	if err != nil || result.IsError {
		t.Fatalf("claim: %v %v", err, extractText(result))
	}
	got, err := client.store().GetTask(task.ID)
	if err != nil || got.Attempt != "a" || got.Target != "target" || got.Revision != head || got.Worktree != worker || got.ClaimedBy != "C" {
		t.Fatalf("claim round trip: %+v %v", got, err)
	}
	var receipt struct {
		Token string `json:"claim_token"`
	}
	if err := json.Unmarshal([]byte(extractText(result)), &receipt); err != nil || receipt.Token == "" {
		t.Fatal("missing MCP proof", err)
	}
	if got.ClaimToken != "" || strings.Contains(formatTaskJSON(got), receipt.Token) {
		t.Fatal("public read leaked claim token")
	}
	for _, tc := range []struct {
		token  string
		denied bool
	}{
		{"", true}, {"wrong", true}, {receipt.Token, false}, {receipt.Token, true},
	} {
		out, _, err := client.handleTaskComplete(t.Context(), nil, TaskCompleteInput{TaskID: task.ID, Result: "passed", ClaimToken: tc.token})
		if err != nil {
			t.Fatal(err)
		}
		if out.IsError != tc.denied {
			t.Fatal("unexpected MCP completion", extractText(out))
		}
	}
	got, err = primary.store().GetTask(task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != memory.TaskStatusDone || got.Result != "passed" {
		t.Fatal("completion not persisted")
	}
}

func TestTaskCLIClaimReceipt(t *testing.T) {
	for _, daemon := range []bool{false, true} {
		t.Run(fmt.Sprintf("daemon=%t", daemon), func(t *testing.T) {
			path := electionRoot(t)
			t.Setenv("AIDE_CLAIM_TOKEN", "")
			if daemon {
				_, stop := mustJoin(t, path)
				defer stop()

				// The primary holds Bolt before its gRPC goroutine binds the
				// socket. Wait for a healthy daemon so cmdTask cannot fall
				// through to a direct open of the locked database.
				deadline := time.Now().Add(electionDeadline)
				for {
					client, err := grpcapi.NewClientForDB(path) // includes a health ping
					if err == nil {
						client.Close()
						break
					}
					if time.Now().After(deadline) {
						t.Fatalf("task daemon at %s was not ready within %s: %v", grpcapi.SocketPathFromDB(path), electionDeadline, err)
					}
					time.Sleep(10 * time.Millisecond)
				}
			}
			run := func(ok bool, args ...string) string {
				t.Helper()
				var err error
				out := captureStdout(t, func() { err = cmdTask(path, args) })
				if (err == nil) != ok {
					t.Fatalf("unexpected task %s outcome: %v", args[0], err)
				}
				return strings.TrimSpace(out)
			}
			id := strings.TrimPrefix(run(true, "create", "[C][DEV] test", "--parent-session=lab"), "Created task: ")
			token := run(true, "claim", id, "--agent=R", "--token-only")
			if token == "" || strings.ContainsAny(token, " \n") {
				t.Fatal("bad claim receipt")
			}
			if run(false, "claim", id, "--agent=C", "--token-only") != "" {
				t.Fatal("loser got output")
			}
			run(false, "complete", id, "--result=loser")
			run(false, "complete", id, "--result=loser", "--claim-token=R")
			public := run(true, "list", "--json")
			if strings.Contains(public, token) || !strings.Contains(public, `"status":"claimed"`) {
				t.Fatal("unexpected public board")
			}
			t.Setenv("AIDE_CLAIM_TOKEN", token)
			if daemon {
				// Independent CLI connections race the same valid receipt.
				start := make(chan struct{})
				replies := make(chan error, 2)
				for range 2 {
					go func() {
						<-start
						replies <- cmdTask(path, []string{"complete", id, "--result=winner"})
					}()
				}
				close(start)
				first, second := <-replies, <-replies
				if first != nil {
					first, second = second, first
				}
				if first != nil || second == nil || !strings.Contains(second.Error(), "already completed") {
					t.Fatalf("expected one winner and one terminal refusal: %v, %v", first, second)
				}
			} else {
				run(true, "complete", id, "--result=winner")
			}
			saved := run(true, "list", "--json")
			t.Setenv("AIDE_CLAIM_TOKEN", "")
			run(false, "complete", id, "--result=overwrite", "--claim-token="+token)
			run(false, "complete", id, "--result=winner", "--claim-token="+token)
			if saved != run(true, "list", "--json") || !strings.Contains(saved, `"result":"winner"`) {
				t.Fatal("terminal evidence changed")
			}
		})
	}
}

func TestLegacyClaimLeavesTaskAvailable(t *testing.T) {
	path := electionRoot(t)
	primary, stop := mustJoin(t, path)
	defer stop()
	worker, closeWorker := mustJoin(t, path)
	defer closeWorker()
	task := &memory.Task{Title: "upgrade", Status: memory.TaskStatusPending}
	if err := primary.store().CreateTask(task); err != nil {
		t.Fatal(err)
	}
	rpc := worker.grpcClient().Task
	_, err := rpc.Claim(t.Context(), &grpcapi.TaskClaimRequest{TaskId: task.ID, AgentId: "old"})
	if status.Code(err) != codes.FailedPrecondition {
		t.Fatalf("legacy claim: %v", err)
	}
	winner, err := worker.store().ClaimTask(task.ID, "new")
	if err != nil || winner.ClaimToken == "" {
		t.Fatalf("token-aware claim failed: %v", err)
	}
	if _, err := rpc.Complete(t.Context(), &grpcapi.TaskCompleteRequest{TaskId: task.ID, Result: "old"}); err == nil {
		t.Fatal("legacy completion accepted")
	}
	if err := worker.store().CompleteClaim(task.ID, "new", winner.ClaimToken); err != nil {
		t.Fatal(err)
	}
}
