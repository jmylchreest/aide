package main

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/jmylchreest/aide/aide/pkg/memory"
	"github.com/jmylchreest/aide/aide/pkg/personalcontext"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestDecisionDiscovery(t *testing.T) {
	root := peerFixture(t)
	t.Setenv("HOME", t.TempDir())
	b, err := NewBackend(computeDBPath(root))
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	s := newMCPServer(&mcpBackend{store: b.Store()})
	s.dbPath = b.dbPath
	ctx := context.Background()
	cli := func(fn func(*Backend, []string) error, args ...string) string {
		t.Helper()
		return strings.TrimSpace(captureStdout(t, func() {
			if err := fn(b, args); err != nil {
				t.Error(err)
			}
		}))
	}
	check := func(out string, r *mcp.CallToolResult) {
		t.Helper()
		if r.IsError || strings.TrimSpace(r.Content[0].(*mcp.TextContent).Text) != out {
			t.Fatalf("CLI %q MCP %+v", out, r.Content)
		}
	}
	out := cli(decisionList, "--compact")
	if strings.Contains(out, "peer-only") || !strings.Contains(out, "local-version") {
		t.Fatal(out)
	}
	r, _, _ := s.handleDecisionList(ctx, nil, DecisionListInput{Compact: true})
	check(out, r)
	out = cli(decisionList, "--compact", "--effective")
	if !strings.Contains(out, "peer:team") || strings.Contains(out, "peer-version") {
		t.Fatal(out)
	}
	r, _, _ = s.handleDecisionList(ctx, nil, DecisionListInput{Compact: true, Effective: true})
	check(out, r)
	out = cli(decisionGet, "peer-only", "--effective")
	if !strings.Contains(out, "team-rule") || !strings.Contains(out, "peer:team") || strings.Contains(out, "local-version") {
		t.Fatal(out)
	}
	r, _, _ = s.handleDecisionGet(ctx, nil, DecisionGetInput{Topic: "peer-only", Effective: true})
	check(out, r)
	out = cli(decisionSearch, "team rule", "--limit=1")
	if !strings.Contains(out, "peer-only") || strings.Contains(out, "local-version") {
		t.Fatal(out)
	}
	r, _, _ = s.handleDecisionSearch(ctx, nil, DecisionSearchInput{Query: "team rule", Limit: 1})
	check(out, r)
	if err := decisionSearch(b, []string{"  "}); err == nil {
		t.Error("empty search accepted")
	}
	if err := decisionSearch(b, []string{"q", "--limit=-1"}); err == nil {
		t.Error("invalid limit accepted")
	}
	if err := decisionSearch(b, []string{"q", "--limit=0"}); err == nil {
		t.Error("zero limit accepted")
	}
	if out := cli(decisionSearch, "nohitswhatsoever", "--format=json"); strings.TrimSpace(out) != "[]" {
		t.Errorf("expected an empty JSON array for no matches, got %s", out)
	}
	if err := decisionGet(b, []string{"peer-only", "--effective", "--local"}); err == nil {
		t.Error("conflicting flags accepted")
	}
	if err := decisionList(b, []string{"--compact", "--origin=bogus"}); err == nil {
		t.Error("invalid origin accepted")
	}
}

func TestDecisionDiscoveryInherited(t *testing.T) {
	_, root := cascadeFixture(t)
	t.Setenv("HOME", t.TempDir())
	db := computeDBPath(root)
	out := captureStdout(t, func() {
		if err := cmdDecision(db, []string{"search", "parent-only", "--format=json"}); err != nil {
			t.Error(err)
		}
	})
	var entries []decisionPreview
	if err := json.Unmarshal([]byte(out), &entries); err != nil || len(entries) == 0 || entries[0].Topic != "parent-only" || !strings.HasPrefix(entries[0].Source, "parent") {
		t.Fatalf("results %s, %v", out, err)
	}
	out = captureStdout(t, func() {
		if err := cmdDecision(db, []string{"get", "parent-only", "--effective"}); err != nil {
			t.Error(err)
		}
	})
	if !strings.Contains(out, "estate-rule") || !strings.Contains(out, "parent:") {
		t.Fatal(out)
	}
}

func TestDecisionMatchScore(t *testing.T) {
	q := "survey_graph"
	byTopic := decisionMatchScore(q, SessionDecision{Topic: "survey-graph"})
	byValue := decisionMatchScore(q, SessionDecision{Value: "Check Survey_Graph."})
	byDetail := decisionMatchScore(q, SessionDecision{Details: "See survey_graph."})
	if byTopic <= byValue || byValue <= byDetail || byDetail <= 0 {
		t.Fatalf("topic %d rule %d detail %d", byTopic, byValue, byDetail)
	}
	a := &memory.Applicability{Kind: "context", AnyOf: []memory.ApplicabilitySelector{{Paths: []string{"src/hooks/**"}}}}
	row := SessionDecision{DecisionContext: memory.DecisionContext{Applicability: a}}
	if decisionMatchScore("src/hooks/guard.ts", row) == 0 || decisionMatchScore("unrelated", row) != 0 {
		t.Error("expected path evidence for hook files only")
	}
	if decisionMatchScore("go", SessionDecision{Topic: "ongoing"}) != 0 {
		t.Error("matched a partial identifier")
	}
	if decisionMatchScore("survey survey graph", SessionDecision{Value: "survey_graph"}) != byValue {
		t.Error("repeating a term changed its weight")
	}
}

func TestDecisionDiscoveryOrder(t *testing.T) {
	rows := []SessionDecision{
		{Topic: "z", Value: "shared rule"},
		{Topic: "a", Value: "shared\n" + strings.Repeat("文", 200)},
		{Topic: "b", Value: "shared rule", Precedence: 100},
		{Topic: "unrelated", Value: "irrelevant", Precedence: 200},
	}
	result, _ := rankContext("aide", "", rows, personalcontext.ReadResult{}, nil)
	hits := decisionPreviews(result, "shared", 2)
	if len(hits) != 2 || hits[0].Topic != "b" || hits[1].Topic != "a" {
		t.Fatalf("expected relevance, precedence then topic order: %+v", hits)
	}
	if hits[1].Preview != "shared "+strings.Repeat("文", 110)+"..." {
		t.Fatalf("expected a short single-line Unicode preview: %q", hits[1].Preview)
	}
}

func TestDecisionDiscoveryScopeAndConflicts(t *testing.T) {
	rows := []SessionDecision{{Topic: "policy", Value: "project winner", Precedence: 100, Details: "local detail", References: []string{"README.md"}}}
	read := personalcontext.ReadResult{Records: []personalcontext.Record{
		{Kind: "decision", SourceID: "p1", Topic: "choices", Content: "first", Details: "reserved-evidence"},
		{Kind: "decision", SourceID: "p2", Topic: "choices", Content: "second"},
		{Kind: "decision", SourceID: "p3", Topic: "policy", Content: "shadowed-needle"},
		{Kind: "decision", SourceID: "excluded", Topic: "choices", Content: "hidden-needle", DecisionMetadata: memory.DecisionMetadata{Tags: []string{"project:other"}}},
		{Kind: "guidance", SourceID: "guide", Content: "private guidance"},
	}}
	effective, _ := rankContext("aide", "", rows, read, nil)
	for _, word := range []string{"shadowed", "hidden", "private"} {
		if hits := decisionPreviews(effective, word, 8); len(hits) != 0 {
			t.Errorf("unexpected %q hits: %+v", word, hits)
		}
	}
	hits := decisionPreviews(effective, "reserved", 1)
	if len(hits) != 2 || hits[0].Topic != "choices" || hits[1].Topic != "choices" {
		t.Fatalf("limit split a topic: %+v", hits)
	}
	preview := formatDecisionPreviews(hits)
	if strings.Contains(preview, "reserved-evidence") || !strings.Contains(preview, "multiple") {
		t.Fatalf("incomplete or verbose preview: %s", preview)
	}
	topic := decisionDetails(effective, "choices")
	text := formatDecisionDetails(topic, "choices")
	if !strings.Contains(text, "Unresolved overlap") || !strings.Contains(text, "reserved-evidence") || !strings.Contains(text, "second") {
		t.Fatal(text)
	}
	raw, _ := json.Marshal(topic)
	for _, secret := range []string{"hidden-needle", "private guidance", "project winner", "excluded"} {
		if strings.Contains(text, secret) || strings.Contains(string(raw), secret) {
			t.Errorf("leaked %q", secret)
		}
	}
	text = formatDecisionDetails(decisionDetails(effective, "policy"), "policy")
	for _, expected := range []string{"local detail", "README.md", "precedence 100", "project winner"} {
		if !strings.Contains(text, expected) {
			t.Errorf("missing %s in %s", expected, text)
		}
	}
}
