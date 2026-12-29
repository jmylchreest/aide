package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jmylchreest/aide/aide/pkg/config"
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

func TestDecisionSearchRejectsLayerSelection(t *testing.T) {
	for _, args := range [][]string{
		{"--layer=project", "search", "estate"},
		{"search", "estate", "--layer=project"},
		{"--layer=personal", "search", "estate"},
	} {
		if _, _, err := extractDecisionLayer(args); err == nil || !strings.Contains(err.Error(), "effective") {
			t.Fatalf("search must not silently widen %q: %v", args, err)
		}
	}
	if layer, args, err := extractDecisionLayer([]string{"search", "estate"}); err != nil || layer != "" || len(args) != 2 {
		t.Fatalf("unexpected effective search route: %q %v %v", layer, args, err)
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

func TestEffectiveDecisionLookupsRejectIncompleteLayers(t *testing.T) {
	parent, child := cascadeFixture(t)
	isolateHome(t)
	if err := os.MkdirAll(filepath.Dir(config.GlobalFilePath()), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(config.GlobalFilePath(), []byte(`{"loom":{"enabled":true}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := personalDecisionWrite("set", []string{"parent-only", "Shadowed personal preference"}, "personal"); err != nil {
		t.Fatal(err)
	}
	b, err := NewBackend(computeDBPath(child))
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	s := newMCPServer(&mcpBackend{store: b.Store()})
	s.dbPath = b.dbPath
	ctx := context.Background()
	prior := config.Get()
	t.Cleanup(func() { config.Set(prior) })
	config.Set(&config.Config{})
	if err := os.WriteFile(computeDBPath(parent), []byte("invalid database"), 0o600); err != nil {
		t.Fatal(err)
	}
	check := func(err error) {
		t.Helper()
		if err == nil || !strings.Contains(err.Error(), "parent unavailable") {
			t.Fatalf("expected incomplete parent lookup, got %v", err)
		}
	}
	check(decisionGet(b, []string{"parent-only", "--effective"}))
	check(decisionSearch(b, []string{"parent-only", "--format=json"}))
	check(decisionList(b, []string{"--effective", "--compact"}))
	check(decisionList(b, []string{"--effective"}))
	checkMCP := func(result *mcp.CallToolResult, _ any, err error) {
		t.Helper()
		if err != nil || !result.IsError || !strings.Contains(result.Content[0].(*mcp.TextContent).Text, "parent unavailable") {
			t.Fatalf("expected incomplete parent lookup, got %+v, %v", result, err)
		}
	}
	checkMCP(s.handleDecisionGet(ctx, nil, DecisionGetInput{Topic: "parent-only", Effective: true}))
	checkMCP(s.handleDecisionSearch(ctx, nil, DecisionSearchInput{Query: "parent-only"}))
	checkMCP(s.handleDecisionList(ctx, nil, DecisionListInput{Compact: true, Effective: true}))
	checkMCP(s.handleDecisionList(ctx, nil, DecisionListInput{Effective: true}))
	if err := decisionGet(b, []string{"child-only", "--local"}); err != nil {
		t.Fatalf("local lookup failed: %v", err)
	}

	config.Set(&config.Config{Subscriptions: []config.SubscriptionConfig{{Name: "absent", Path: filepath.Join(child, "missing")}}})
	if err := decisionSearch(b, []string{"parent-only"}); err == nil || !strings.Contains(err.Error(), "parent, peer unavailable") {
		t.Fatalf("expected both unavailable layers, got %v", err)
	}
}

func TestDecisionDiscoveryPersonalDiagnostics(t *testing.T) {
	isolateHome(t)
	db, root := newShareProject(t)
	t.Setenv("AIDE_CASCADE_DISABLED", "1")
	prior := config.Get()
	t.Cleanup(func() { config.Set(prior) })
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	write := func(path, data string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(config.GlobalFilePath(), `{"loom":{"enabled":true,"includes":[{"provider":"file","id":"guide","path":"guide.md","weight_modifier":45}]}}`)
	write(filepath.Join(home, "guide.md"), "Guide text.")
	revisions := filepath.Join(home, ".aide", "personal", "decisions", "style")
	write(filepath.Join(revisions, "one.md"), "---\ntopic: style\ndecision: Older rule\ncreated_at: 2026-01-01T00:00:00Z\n---\n")
	mustLoad(t, root)
	b, err := NewBackend(db)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	s := newMCPServer(&mcpBackend{store: b.Store()})
	s.dbPath = db
	ctx := t.Context()
	cli := func(fn func(*Backend, []string) error, args ...string) string {
		t.Helper()
		return captureStdout(t, func() {
			if err := fn(b, args); err != nil {
				t.Error(err)
			}
		})
	}
	if got := cli(decisionGet, "style", "--effective"); strings.Contains(got, "Warning") || !strings.Contains(got, "Older rule") {
		t.Fatalf("unexpected result with an informational notice: %s", got)
	}

	// The unreadable revision leaves the older one visible. Its private file
	// name and the diagnostic for the weight adjustment must stay out of lookups.
	write(filepath.Join(revisions, "private-file.md"), "invalid decision Markdown")
	check := func(out, want string, result *mcp.CallToolResult) {
		t.Helper()
		if result.IsError || strings.TrimSpace(extractText(result)) != strings.TrimSpace(out) ||
			!strings.Contains(out, want) || strings.Count(out, "Warning:") != 1 ||
			strings.Contains(out, "private-file") || strings.Contains(out, "weight_modifier") {
			t.Fatalf("expected a warning with %q, got CLI %q, MCP %q", want, out, extractText(result))
		}
	}
	r, _, _ := s.handleDecisionGet(ctx, nil, DecisionGetInput{Topic: "style", Effective: true})
	check(cli(decisionGet, "style", "--effective"), "Older rule", r)
	r, _, _ = s.handleDecisionGet(ctx, nil, DecisionGetInput{Topic: "missing", Effective: true})
	check(cli(decisionGet, "missing", "--effective"), "No decision found", r)
	r, _, _ = s.handleDecisionList(ctx, nil, DecisionListInput{Compact: true, Effective: true})
	check(cli(decisionList, "--compact", "--effective"), "Older rule", r)
	r, _, _ = s.handleDecisionSearch(ctx, nil, DecisionSearchInput{Query: "missing"})
	check(cli(decisionSearch, "missing"), "No matching decisions", r)
	if got := cli(decisionList, "--compact"); strings.Contains(got, "Warning") || strings.Contains(got, "Older rule") {
		t.Fatalf("local listing consulted personal sources: %s", got)
	}
	var previews, detail string
	warnings := captureStdout(t, func() {
		old := os.Stderr
		os.Stderr = os.Stdout
		defer func() { os.Stderr = old }()
		previews = cli(decisionSearch, "missing", "--json")
		detail = cli(decisionGet, "style", "--effective", "--format=json")
	})
	if strings.Count(warnings, "Warning:") != 2 || strings.Contains(warnings, "private-file") ||
		strings.TrimSpace(previews) != "[]" || !json.Valid([]byte(detail)) || !strings.Contains(detail, "Older rule") ||
		strings.Contains(detail, "private-file") || strings.Contains(detail, "Warning:") {
		t.Fatalf("expected JSON on stdout and warnings on stderr, got %q, %q, %q", previews, detail, warnings)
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
