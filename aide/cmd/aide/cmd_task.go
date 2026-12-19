package main

import (
	"fmt"
)

func cmdTask(dbPath string, args []string) error {
	if len(args) == 0 || args[0] == "help" || args[0] == "-h" || args[0] == "--help" {
		printTaskUsage()
		return nil
	}

	backend, err := NewBackend(dbPath)
	if err != nil {
		return err
	}
	defer backend.Close()

	return dispatchSubcmd("task", args, printTaskUsage, []subcmd{
		{name: "create", handler: func(a []string) error { return taskCreate(backend, a) }},
		{name: "claim", handler: func(a []string) error { return taskClaim(backend, a) }},
		{name: "complete", handler: func(a []string) error { return taskComplete(backend, a) }},
		{name: "list", handler: func(a []string) error { return taskList(backend, a) }},
		{name: "clear", handler: func(a []string) error { return taskClear(backend, a) }},
		{name: "delete", handler: func(a []string) error { return taskDelete(backend, a) }},
	})
}

func printTaskUsage() {
	fmt.Println(`aide task - Manage swarm tasks

Usage:
  aide task <subcommand> [arguments]

Subcommands:
  create     Create a new task
  claim      Claim a task for an agent
  complete   Mark a task as complete
  list       List tasks
  clear      Clear completed or all tasks
  delete     Delete a specific task

Options:
  create TITLE:
    --parent-session=ID  Orchestrator session for this swarm
    --description=DESC   Task description

  claim TASK_ID:
    --agent=AGENT_ID     Claiming agent (required)

  complete TASK_ID:
    --result=RESULT      Completion result/summary

  list:
    --parent-session=ID  Only tasks for this swarm
    --status=STATUS      Filter by status (pending, claimed, done)
    --json               Output as JSON

  clear:
    --status=STATUS      Clear tasks with status (default: done)
    --all                Clear all tasks

Examples:
  aide task create "Implement user model" --description="Add User struct"
  aide task claim task-abc123 --agent=executor-1
  aide task complete task-abc123 --result="Done, added User model"
  aide task list --status=pending
  aide task clear --status=done`)
}

func taskCreate(b *Backend, args []string) error {
	if len(args) < 1 {
		return fmt.Errorf("usage: aide task create TITLE [--description=DESC] [--parent-session=ID]")
	}

	title := args[0]
	desc := parseFlag(args[1:], "--description=")
	parentSession := parseFlag(args[1:], "--parent-session=")

	t, err := b.CreateTaskWithParent(title, desc, parentSession)
	if err != nil {
		return fmt.Errorf("failed to create task: %w", err)
	}

	fmt.Printf("Created task: %s\n", t.ID)
	return nil
}

func taskClaim(b *Backend, args []string) error {
	if len(args) < 1 {
		return fmt.Errorf("usage: aide task claim TASK_ID --agent=AGENT_ID")
	}

	taskID := args[0]
	agentID := parseFlag(args[1:], "--agent=")

	if agentID == "" {
		return fmt.Errorf("--agent is required")
	}

	task, err := b.ClaimTask(taskID, agentID)
	if err != nil {
		return fmt.Errorf("failed to claim task: %w", err)
	}

	fmt.Printf("Claimed task: %s by %s\n", task.ID, agentID)
	return nil
}

func taskComplete(b *Backend, args []string) error {
	if len(args) < 1 {
		return fmt.Errorf("usage: aide task complete TASK_ID [--result=RESULT]")
	}

	taskID := args[0]
	result := parseFlag(args[1:], "--result=")

	if err := b.CompleteTask(taskID, result); err != nil {
		return fmt.Errorf("failed to complete task: %w", err)
	}

	fmt.Printf("Completed task: %s\n", taskID)
	return nil
}

func taskList(b *Backend, args []string) error {
	status := parseFlag(args, "--status=")
	parentSession := parseFlag(args, "--parent-session=")

	tasks, err := b.ListTasksFiltered(status, parentSession)
	if err != nil {
		return fmt.Errorf("failed to list tasks: %w", err)
	}

	if wantJSON(args) {
		return printJSON(tasks)
	}

	if len(tasks) == 0 {
		fmt.Println("No tasks found")
		return nil
	}

	w := newTabWriter()
	fmt.Fprintln(w, "STATUS\tID\tTITLE\tAGENT")
	for _, t := range tasks {
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", t.Status, t.ID, t.Title, t.ClaimedBy)
	}
	return w.Flush()
}

func taskClear(b *Backend, args []string) error {
	// Parse --status flag (default to "done" for safety)
	status := parseFlag(args, "--status=")

	// Check for --all flag
	all := false
	for _, a := range args {
		if a == "--all" {
			all = true
			break
		}
	}

	if all {
		status = "" // Empty status means all tasks
	} else if status == "" {
		status = "done" // Default to clearing completed tasks only
	}

	count, err := b.ClearTasks(status)
	if err != nil {
		return fmt.Errorf("failed to clear tasks: %w", err)
	}

	if status == "" {
		fmt.Printf("Cleared %d tasks\n", count)
	} else {
		fmt.Printf("Cleared %d %s tasks\n", count, status)
	}
	return nil
}

func taskDelete(b *Backend, args []string) error {
	if len(args) < 1 {
		return fmt.Errorf("usage: aide task delete TASK_ID")
	}

	taskID := args[0]
	if err := b.DeleteTask(taskID); err != nil {
		return fmt.Errorf("failed to delete task: %w", err)
	}

	fmt.Printf("Deleted task: %s\n", taskID)
	return nil
}
