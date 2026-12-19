package main

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/jmylchreest/aide/aide/pkg/memory"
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
			if _, err := worker.store().ClaimTask(created.ID, "validator"); err != nil {
				t.Fatal(err)
			}
			if err := worker.store().CompleteTask(created.ID, "passed"); err != nil {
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
