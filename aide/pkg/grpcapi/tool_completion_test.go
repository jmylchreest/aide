package grpcapi_test

import (
	"testing"

	"github.com/jmylchreest/aide/aide/pkg/grpcapi/adapter"
	"github.com/jmylchreest/aide/aide/pkg/memory"
)

func TestCompleteTool(t *testing.T) {
	client, st := boundedStateClient(t)
	remote := adapter.NewStoreAdapter(client)
	check := func(key, value string) {
		t.Helper()
		got, err := st.GetState(key)
		if err != nil || got == nil || got.Value != value {
			t.Fatalf("%s = %+v, %v, want %q", key, got, err, value)
		}
	}
	changes, err := remote.CompleteTool("Read", "s", "s")
	if err != nil || len(changes) != 5 {
		t.Fatalf("initial changes %v: %v", changes, err)
	}
	check("agent:s:toolCalls", "1")
	started, err := st.GetState("agent:s:startedAt")
	if err != nil || started == nil || started.Value == "" {
		t.Fatal("missing start time")
	}
	results := make(chan error, 10)
	for range 10 {
		go func() { _, err := remote.CompleteTool("Write", "s", "worker"); results <- err }()
	}
	for range 10 {
		if err := <-results; err != nil {
			t.Fatal(err)
		}
	}
	check("agent:s:startedAt", started.Value)
	check("agent:s:toolCalls", "11")
	check("agent:s:lastTool", "Write")
	check("agent:worker:toolCalls", "10")
	check("agent:worker:lastTool", "Write")
	check("agent:worker:currentTool", "")
	if _, err := remote.CompleteTool("Read", "", ""); err != nil {
		t.Fatal(err)
	}
	check("toolCalls", "1")
	if err := st.SetState(&memory.State{Key: "agent:worker:toolCalls", Agent: "worker", Value: "bad"}); err != nil {
		t.Fatal(err)
	}
	if _, err := remote.CompleteTool("Edit", "s", "worker"); err == nil {
		t.Fatal("accepted invalid counter")
	}
	check("agent:s:toolCalls", "11")
	check("agent:worker:toolCalls", "bad")
	check("agent:s:lastTool", "Write")
	check("agent:worker:lastTool", "Write")
}
