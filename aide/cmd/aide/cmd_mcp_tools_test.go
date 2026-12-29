package main

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/jmylchreest/aide/aide/pkg/memory"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// On failure the override returns nil and the SDK falls back to the struct
// tag, so assert it actually applied.
func TestCategoryInputSchemaEnumeratesAllCategories(t *testing.T) {
	for _, tc := range []struct {
		name   string
		schema any
	}{
		{"memory_search", categoryInputSchema[MemorySearchInput]("Filter by category:", true)},
		{"memory_list", categoryInputSchema[MemoryListInput]("Filter by category:", true)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, ok := tc.schema.(*jsonschema.Schema)
			if !ok || s == nil {
				t.Fatal("schema override did not apply; the SDK would fall back to the struct tag")
			}
			prop := s.Properties["category"]
			if prop == nil {
				t.Fatal("no category property in the generated schema")
			}
			for _, info := range memory.AllCategories {
				if !strings.Contains(prop.Description, string(info.Category)) {
					t.Errorf("category %q missing from the description", info.Category)
				}
				if !strings.Contains(prop.Description, info.Description) {
					t.Errorf("category %q has no guidance in the description", info.Category)
				}
			}
		})
	}
}

func TestCategoryHelpOmitsReservedByDefault(t *testing.T) {
	if strings.Contains(memory.CategoryHelp(false), string(memory.CategoryInstinct)) {
		t.Error("instinct is reserved and should not be offered as a choice")
	}
	if !strings.Contains(memory.CategoryHelp(true), string(memory.CategoryInstinct)) {
		t.Error("instinct should appear when reserved categories are requested")
	}
	if !memory.IsReservedCategory(memory.CategoryInstinct) {
		t.Error("instinct should be reserved")
	}
	if memory.IsReservedCategory(memory.CategoryLearning) {
		t.Error("learning is a caller's to choose")
	}
	if memory.IsReservedCategory("nonexistent") {
		t.Error("unknown categories are not reserved; IsValidCategory covers those")
	}
}

func TestMCPReadOnlyToolAnnotations(t *testing.T) {
	s := newMCPServer(&mcpBackend{})
	impl := &mcp.Implementation{Name: "aide-test", Version: "1"}
	s.server = mcp.NewServer(impl, nil)
	s.registerMemoryTools()
	s.registerStateReadTools()
	s.registerDecisionTools()
	s.registerMessageTools()
	s.registerTaskTools()
	s.registerCodeTools()
	s.registerFindingsTools()
	s.registerSurveyTools()
	s.registerInstinctTools()
	s.registerInstanceInfoTools()
	s.registerTokenTools()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	st, ct := mcp.NewInMemoryTransports()
	ss, err := s.server.Connect(ctx, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ss.Close()

	client := mcp.NewClient(impl, nil)
	cs, err := client.Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()

	res, err := cs.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}

	wantReadOnly := map[string]bool{
		// Read-only tools
		"memory_search":           true,
		"memory_list":             true,
		"memory_get":              true,
		"state_get":               true,
		"state_list":              true,
		"decision_get":            true,
		"decision_search":         true,
		"decision_history":        true,
		"decision_list":           true,
		"message_list":            true,
		"token_stats":             true,
		"task_get":                true,
		"task_list":               true,
		"code_search":             true,
		"code_symbols":            true,
		"code_stats":              true,
		"code_references":         true,
		"code_outline":            true,
		"code_top_references":     true,
		"code_read_symbol":        true,
		"code_read_check":         true,
		"findings_search":         true,
		"findings_list":           true,
		"findings_stats":          true,
		"survey_search":           true,
		"survey_list":             true,
		"survey_stats":            true,
		"survey_graph":            true,
		"instinct_proposals_list": true,
		"instinct_inspect":        true,
		"instance_info":           true,

		// Mutating tools (12)
		"memory_add":       false,
		"message_send":     false,
		"message_ack":      false,
		"task_create":      false,
		"task_release":     false,
		"task_claim":       false,
		"task_complete":    false,
		"task_delete":      false,
		"findings_report":  false,
		"findings_resolve": false,
		"findings_accept":  false,
		"survey_run":       false,
	}

	seen := make(map[string]bool, len(res.Tools))
	for _, tool := range res.Tools {
		seen[tool.Name] = true
		expected, known := wantReadOnly[tool.Name]
		if !known {
			t.Errorf("unclassified MCP tool %q — add it to TestMCPReadOnlyToolAnnotations", tool.Name)
			continue
		}
		gotReadOnly := tool.Annotations != nil && tool.Annotations.ReadOnlyHint
		if gotReadOnly != expected {
			t.Errorf("tool %q ReadOnlyHint = %v, want %v", tool.Name, gotReadOnly, expected)
		}
		if expected {
			if tool.Annotations.DestructiveHint == nil || *tool.Annotations.DestructiveHint {
				t.Errorf("read-only tool %q must explicitly set DestructiveHint=false", tool.Name)
			}
			if !tool.Annotations.IdempotentHint {
				t.Errorf("read-only tool %q must set IdempotentHint=true", tool.Name)
			}
		}
	}

	for name := range wantReadOnly {
		if !seen[name] {
			t.Errorf("expected tool %q was not registered", name)
		}
	}
}
