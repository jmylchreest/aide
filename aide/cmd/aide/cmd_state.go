package main

import (
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/jmylchreest/aide/aide/pkg/memory"
	"github.com/jmylchreest/aide/aide/pkg/store"
)

func cmdState(dbPath string, args []string) error {
	if len(args) == 0 || args[0] == "help" || args[0] == "-h" || args[0] == "--help" {
		printStateUsage()
		return nil
	}

	backend, err := NewBackend(dbPath)
	if err != nil {
		return err
	}
	defer backend.Close()

	return dispatchSubcmd("state", args, printStateUsage, []subcmd{
		{name: "set", handler: func(a []string) error { return stateSet(backend, a) }},
		{name: "init-bounded", handler: func(a []string) error { return stateInitBounded(backend, a) }},
		{name: "init", handler: func(a []string) error { return stateInit(backend, a) }},
		{name: "complete-tool", handler: func(a []string) error { return stateCompleteTool(backend, a) }},
		{name: "increment", handler: func(a []string) error { return stateIncrement(backend, a) }},
		{name: "get", handler: func(a []string) error { return stateGet(backend, a) }},
		{name: "delete", handler: func(a []string) error { return stateDelete(backend, a) }},
		{name: "list", handler: func(a []string) error { return stateList(backend, a) }},
		{name: "clear", handler: func(a []string) error { return stateClear(backend, a) }},
		{name: "cleanup", handler: func(a []string) error { return stateCleanup(backend, a) }},
	})
}

func printStateUsage() {
	fmt.Println(`aide state - Manage session and agent state

Usage:
  aide state <subcommand> [arguments]

Subcommands:
  set        Set a state key-value pair
  init       Create absent state atomically; return existing state otherwise
  init-bounded Create absent state within an atomic per-agent entry limit
  complete-tool TOOL [--session=ID] [--agent=ID]  Record one completed tool call
  increment  Atomically increment a nonnegative counter (absent starts at 1)
  get        Get a state value by key
  delete     Delete a state key
  list       List all state entries
  clear      Clear state entries for an agent or all
  cleanup    Remove stale agent state entries

Options:
  increment KEY:
    --agent=AGENT_ID   Increment per-agent state (otherwise global)
    --json            Return the persisted state as JSON

  init KEY VALUE:
    --agent=AGENT_ID   Initialize per-agent state (otherwise global)
    --json            Return the persisted state as JSON

  init-bounded KEY VALUE:
    --agent=AGENT_ID   Required agent namespace
    --max-agent-entries=N Required entry limit (1–4096)
    --json            Return the persisted state as JSON

  set KEY VALUE:
    --agent=AGENT_ID   Set per-agent state (otherwise global)

  get KEY:
    --agent=AGENT_ID   Get per-agent state

  delete KEY:
    --agent=AGENT_ID   Delete per-agent state

  list:
    --agent=AGENT_ID   Filter by agent
    --json             Output as JSON

  clear:
    --agent=AGENT_ID   Clear state for specific agent
    --all              Clear mutable state and retain verification history

  cleanup:
    --older-than=DUR   Max age for stale entries (default: 1h)

Examples:
  aide state set mode autopilot
  aide state set stage review --agent=worker-1
  aide state get mode
  aide state list
  aide state clear --agent=worker-1
  aide state cleanup --older-than=30m`)
}

func stateSet(b *Backend, args []string) error {
	if len(args) < 2 {
		return fmt.Errorf("usage: aide state set KEY VALUE [--agent=AGENT_ID]")
	}

	key := args[0]
	value := args[1]
	agentID := parseFlag(args[2:], "--agent=")

	if err := b.SetState(key, value, agentID); err != nil {
		return fmt.Errorf("failed to set state: %w", err)
	}

	if agentID != "" {
		fmt.Printf("Set state [%s]: %s = %s\n", agentID, key, value)
	} else {
		fmt.Printf("Set state: %s = %s\n", key, value)
	}
	return nil
}

func stateGet(b *Backend, args []string) error {
	if len(args) < 1 {
		return fmt.Errorf("usage: aide state get KEY [--agent=AGENT_ID]")
	}

	key := args[0]
	agentID := parseFlag(args[1:], "--agent=")

	st, err := b.GetState(key, agentID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			fmt.Println("No state found for key:", key)
			return nil
		}
		return fmt.Errorf("failed to get state: %w", err)
	}

	if st.Agent != "" {
		fmt.Printf("[%s] %s = %s\n", st.Agent, key, st.Value)
	} else {
		fmt.Printf("%s = %s\n", key, st.Value)
	}
	return nil
}

func stateInit(b *Backend, args []string) error {
	if len(args) < 2 {
		return fmt.Errorf("usage: aide state init KEY VALUE [--agent=AGENT_ID] [--json]")
	}
	st, err := b.InitState(args[0], args[1], parseFlag(args[2:], "--agent="))
	if err != nil {
		return fmt.Errorf("failed to initialize state: %w", err)
	}
	if wantJSON(args[2:]) {
		return printJSON(st)
	}
	fmt.Printf("%s = %s\n", st.Key, st.Value)
	return nil
}

func stateCompleteTool(b *Backend, args []string) error {
	if len(args) == 0 || args[0] == "" {
		return fmt.Errorf("usage: aide state complete-tool TOOL [--session=ID] [--agent=ID]")
	}
	store, ok := b.store.(memory.ToolCompleter)
	if !ok {
		return fmt.Errorf("tool completion is unavailable")
	}
	_, err := store.CompleteTool(args[0], parseFlag(args[1:], "--session="), parseFlag(args[1:], "--agent="))
	return err
}

func stateIncrement(b *Backend, args []string) error {
	if len(args) < 1 {
		return fmt.Errorf("usage: aide state increment KEY [--agent=AGENT_ID] [--json]")
	}
	st, err := b.IncrementState(args[0], parseFlag(args[1:], "--agent="))
	if err != nil {
		return fmt.Errorf("failed to increment state: %w", err)
	}
	if wantJSON(args[1:]) {
		return printJSON(st)
	}
	fmt.Printf("%s = %s\n", st.Key, st.Value)
	return nil
}

func stateInitBounded(b *Backend, args []string) error {
	if len(args) < 2 {
		return fmt.Errorf("usage: aide state init-bounded KEY VALUE --agent=AGENT_ID --max-agent-entries=N [--json]")
	}
	limit, err := strconv.ParseUint(parseFlag(args[2:], "--max-agent-entries="), 10, 32)
	if err != nil || limit < 1 || limit > memory.MaxStateAgentEntries {
		return fmt.Errorf("max agent entries must be between 1 and %d", memory.MaxStateAgentEntries)
	}
	st, err := b.InitStateBounded(args[0], args[1], parseFlag(args[2:], "--agent="), int(limit))
	if err != nil {
		return fmt.Errorf("failed to initialize bounded state: %w", err)
	}
	if wantJSON(args[2:]) {
		return printJSON(st)
	}
	fmt.Printf("%s = %s\n", st.Key, st.Value)
	return nil
}

func stateDelete(b *Backend, args []string) error {
	if len(args) < 1 {
		return fmt.Errorf("usage: aide state delete KEY [--agent=AGENT_ID]")
	}

	key := args[0]
	agentID := parseFlag(args[1:], "--agent=")

	storeKey := key
	if agentID != "" {
		storeKey = fmt.Sprintf("agent:%s:%s", agentID, key)
	}

	if err := b.DeleteState(storeKey); err != nil {
		return fmt.Errorf("failed to delete state: %w", err)
	}

	fmt.Printf("Deleted state: %s\n", key)
	return nil
}

func stateList(b *Backend, args []string) error {
	agentFilter := parseFlag(args, "--agent=")

	states, err := b.ListState(agentFilter)
	if err != nil {
		return fmt.Errorf("failed to list state: %w", err)
	}

	if wantJSON(args) {
		return printJSON(states)
	}

	if len(states) == 0 {
		fmt.Println("No state entries found")
		return nil
	}

	w := newTabWriter()
	fmt.Fprintln(w, "AGENT\tKEY\tVALUE")
	for _, st := range states {
		fmt.Fprintf(w, "%s\t%s\t%s\n", st.Agent, st.Key, st.Value)
	}
	return w.Flush()
}

func stateClear(b *Backend, args []string) error {
	agentID := parseFlag(args, "--agent=")
	all := hasFlag(args, "--all")

	if agentID == "" && !all {
		return fmt.Errorf("usage: aide state clear --agent=AGENT_ID (or --all)")
	}

	count, err := b.ClearState(agentID)
	if err != nil {
		return fmt.Errorf("failed to clear state: %w", err)
	}

	if agentID != "" {
		fmt.Printf("Cleared %d state entries for agent: %s\n", count, agentID)
	} else {
		fmt.Printf("Cleared %d state entries\n", count)
	}
	return nil
}

func stateCleanup(b *Backend, args []string) error {
	maxAge := 1 * time.Hour
	if dur := parseFlag(args, "--older-than="); dur != "" {
		if d, err := time.ParseDuration(dur); err == nil {
			maxAge = d
		}
	}

	count, err := b.CleanupState(maxAge)
	if err != nil {
		return fmt.Errorf("failed to cleanup state: %w", err)
	}

	fmt.Printf("Cleaned up %d stale state entries (older than %v)\n", count, maxAge)
	return nil
}
