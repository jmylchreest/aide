package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/jmylchreest/aide/aide/pkg/config"
	"github.com/jmylchreest/aide/aide/pkg/memory"
	"github.com/jmylchreest/aide/aide/pkg/store"
	"github.com/jmylchreest/aide/aide/pkg/survey"
)

func TestBriefProjection(t *testing.T) {
	rule := SessionDecision{Topic: "paths", Value: "Use portable paths.", OriginKind: "parent", OriginName: "workspace", Rationale: "Old scripts broke.", Details: "Use path.join."}
	rule.Supersedes = []string{"old"}
	rule.Assessment = projectDecisionText(rule)
	override := SessionDecision{Topic: "always", Value: "Check access.", Precedence: 100, Rationale: "Except local fixtures."}
	overlap := SessionDecision{Topic: "conflict", Value: "Project", Assessment: "Project with a conflicting personal default", Rationale: "preserve"}
	input := SessionInitResult{
		Decisions:      []SessionDecision{rule, override, overlap},
		GlobalMemories: []SessionMemory{{ID: "global", Content: "Prefer Go."}},
		ProjectMemories: []SessionMemory{
			{ID: "one", Content: strings.Repeat("history ", 200), Category: "learning"},
			{ID: "two", Content: "old evidence"}, {ID: "three", Content: "recent event"}, {ID: "four", Content: "other"},
			{ID: "personal", LoomOrigin: &loomOrigin{SourceID: "private"}, Content: "Keep this entire observation."},
		},
		RecentSessions: []*SessionGroup{{SessionID: "latest", Memories: []*memory.Memory{{ID: "prev", Content: strings.Repeat("previous ", 150)}}}, {SessionID: "older"}},
		CodebaseMap:    []SessionModule{{Name: "api"}, {}, {}, {}, {}},
	}
	before, _ := json.Marshal(input)
	got := sessionBrief(input)
	after, _ := json.Marshal(input)
	if string(before) != string(after) {
		t.Fatal("brief mutated the full snapshot")
	}
	if !got.Brief || len(got.Decisions) != 3 {
		t.Fatalf("lost decisions %+v", got)
	}
	d := got.Decisions[0]
	if d.Value != "Use portable paths." || !strings.Contains(d.Assessment, "workspace") || !strings.Contains(d.Assessment, "old") || strings.Contains(d.Assessment, "scripts") || d.Rationale != "" || !d.Expandable || d.Details != "" {
		t.Fatalf("unexpected rule %+v", d)
	}
	if got.Decisions[1].Rationale != "Except local fixtures." || got.Decisions[2].Assessment != overlap.Assessment {
		t.Fatal("lost override or overlap")
	}
	if !got.ProjectMemoryOverflow || len(got.ProjectMemories) != 4 || got.ProjectMemories[0].ID != "one" || len(got.ProjectMemories[0].Content) > 140 || got.ProjectMemories[3].Content != "Keep this entire observation." || got.GlobalMemories[0].Content != "Prefer Go." {
		t.Fatalf("unexpected memory selection %+v", got.ProjectMemories)
	}
	if len(got.RecentSessions) != 1 || len(got.RecentSessions[0].Memories[0].Content) > 140 || got.RecentSessions[0].Memories[0].ID != "prev" || len(got.CodebaseMap) != 4 || got.CodebaseMap[0].Name != "api" {
		t.Fatal("expected bounded history and code map")
	}
}

func TestBriefSessionCLI(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)
	isolateHome(t)
	t.Setenv("AIDE_DISCLOSURE_MODE", "")
	t.Setenv("AIDE_CONTEXT_MODE", "")
	t.Setenv("AIDE_CONTEXT_DISCLOSURE_MODE", "")
	t.Setenv("AIDE_CONTEXT_INJECTION_TOKEN_BUDGET", "")
	t.Setenv("AIDE_MEMORY_INJECTION_TOKEN_BUDGET", "0")
	prior := config.Get()
	t.Cleanup(func() { config.Set(prior) })
	db := computeDBPath(root)
	if err := os.MkdirAll(filepath.Dir(db), 0700); err != nil {
		t.Fatal(err)
	}
	b, err := NewBackend(db)
	if err != nil {
		t.Fatal(err)
	}
	_, err = b.SetDecision("os", "Portable paths", "Past failures", "Use path.join", "test", nil, nil)
	b.Close()
	if err != nil {
		t.Fatal(err)
	}
	check := func(brief bool, args ...string) {
		t.Helper()
		mustLoad(t, root)
		text := captureStdout(t, func() {
			if err := cmdSession(db, args); err != nil {
				t.Fatal(err)
			}
		})
		result := SessionInitResult{InjectionTokenBudget: -1}
		if err := json.Unmarshal([]byte(text), &result); err != nil {
			t.Fatal(err)
		}
		if result.Brief != brief || !strings.Contains(text, "Portable paths") || strings.Contains(text, "Past failures") == brief {
			t.Fatalf("%v unexpected %s", args, text)
		}
		if result.InjectionTokenBudget != 0 {
			t.Fatalf("%v must send an explicit disabled budget: %s", args, text)
		}
	}
	check(false, "context")
	check(true, "context", "--brief")
	check(true, "init", "--brief")
	if err := cmdConfigSet(db, []string{"context.disclosure_mode", "progressive"}); err != nil {
		t.Fatal(err)
	}
	check(true, "context")
	check(true, "init")
	check(false, "context", "--full")
	check(false, "init", "--full")
	t.Setenv("AIDE_DISCLOSURE_MODE", "complete")
	check(false, "context")
	check(true, "context", "--brief")
	t.Setenv("AIDE_CONTEXT_DISCLOSURE_MODE", "progressive")
	check(true, "context")
	check(false, "context", "--full")
}

func TestBriefPersonalSupersession(t *testing.T) {
	db, root := newConfigProject(t)
	t.Chdir(root)
	t.Setenv("AIDE_CONTEXT_INJECTION_ENABLED", "true")
	if err := os.MkdirAll(filepath.Dir(config.GlobalFilePath()), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(config.GlobalFilePath(), []byte(`{"loom":{"enabled":true}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	loadBlueprintConfig(t, root)
	const rules = `{
		"schema_version": 3, "name": "rendering", "version": "1.0.0",
		"display_name": "Rendering", "description": "Rendering preferences",
		"default_layer": "personal",
		"decisions": [
			{"topic":"web-rendering","decision":"Render on the server.","rationale":"Fast first load."},
			{"topic":"admin-rendering","decision":"Render on the client.","rationale":"Interactive dashboard.",
			 "applicability":{"kind":"context","any_of":[{"paths":["apps/admin/**"]}]},"supersedes":["web-rendering"]}
		]
	}`
	if err := os.WriteFile("rules.json", []byte(rules), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := cmdBlueprint(db, []string{"import", "--personal-store=personal", "rules.json"}); err != nil {
		t.Fatal(err)
	}
	check := func(text string) {
		t.Helper()
		if !strings.Contains(text, "apps/admin/**") || strings.Count(text, "Supersedes within applicability: web-rendering.") != 1 {
			t.Errorf("expected one scoped exception in %q", text)
		}
	}
	for _, args := range [][]string{{"context", "--brief"}, {"context", "--brief", "--decisions-only"}} {
		out := captureStdout(t, func() {
			if err := cmdSession(db, args); err != nil {
				t.Error(err)
			}
		})
		var got SessionInitResult
		if err := json.Unmarshal([]byte(out), &got); err != nil {
			t.Fatal(err)
		}
		exception := decisionByTopic(got.Decisions, "admin-rendering")
		if !got.Brief || exception == nil || decisionByTopic(got.Decisions, "web-rendering") == nil {
			t.Fatalf("expected both personal rules in %v: %s", args, out)
		}
		check(exception.Assessment)
	}
	check(captureStdout(t, func() {
		if err := cmdDecision(db, []string{"get", "admin-rendering", "--effective"}); err != nil {
			t.Error(err)
		}
	}))
}

func TestSessionCodebaseMapSetting(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)
	isolateHome(t)
	prior := config.Get()
	t.Cleanup(func() { config.Set(prior) })
	t.Setenv("AIDE_CONTEXT_INCLUDE_CODEBASE_MAP", "")
	t.Setenv("AIDE_SURVEY_INJECT", "")
	db := computeDBPath(root)
	if err := os.MkdirAll(filepath.Dir(db), 0700); err != nil {
		t.Fatal(err)
	}
	backend, err := NewBackend(db)
	if err != nil {
		t.Fatal(err)
	}
	defer backend.Close()
	ss, err := backend.openSurveyStore()
	if err != nil {
		t.Fatal(err)
	}
	err = ss.AddEntry(&survey.Entry{
		Analyzer: survey.AnalyzerModules, Kind: "module", Name: "runtime",
		Metadata: map[string]string{"size": "7", "hub": "runtime.go"},
	})
	closeErr := ss.Close()
	if err != nil || closeErr != nil {
		t.Fatalf("seed survey: %v, close: %v", err, closeErr)
	}
	check := func(want int) {
		t.Helper()
		mustLoad(t, root)
		var result SessionInitResult
		sessionFetchContext(backend, "project", 0, false, &result)
		if len(result.CodebaseMap) != want {
			t.Fatalf("expected %d modules, got %+v", want, result.CodebaseMap)
		}
	}
	check(1)
	if err := cmdConfigSet(db, []string{"context.include_codebase_map", "false"}); err != nil {
		t.Fatal(err)
	}
	check(0)
	t.Setenv("AIDE_SURVEY_INJECT", "1")
	check(1)
	t.Setenv("AIDE_CONTEXT_INCLUDE_CODEBASE_MAP", "no")
	check(0)
}

func TestSessionLinkedCheckout(t *testing.T) {
	isolateHome(t)
	db := newSessionTestDB(t)
	root := store.ProjectRootFromDB(db)
	wt := newLinkedCheckout(t, root)
	subdir := filepath.Join(wt, "src")
	if err := os.Mkdir(subdir, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("AIDE_PROJECT_ROOT", "")
	t.Setenv("AIDE_CONTEXT_DISCLOSURE_MODE", "")
	t.Setenv("AIDE_DISCLOSURE_MODE", "")
	t.Setenv("AIDE_CONTEXT_INJECTION_ENABLED", "true")
	t.Setenv("AIDE_CONTEXT_INCLUDE_CODEBASE_MAP", "true")
	prior := config.Get()
	t.Cleanup(func() { config.Set(prior) })
	t.Chdir(root)
	if err := cmdConfigSet(db, []string{"context.disclosure_mode", "progressive"}); err != nil {
		t.Fatal(err)
	}
	backend, err := NewBackend(db)
	if err != nil {
		t.Fatal(err)
	}
	_, err = backend.SetDecision("shared", "Shared guidance", "", "", "test", nil, nil)
	backend.Close()
	if err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{root, subdir} {
		t.Chdir(dir)
		ss, err := store.NewSurveyStore(testSurveyStorePath(t, db))
		if err != nil {
			t.Fatal(err)
		}
		err = ss.AddEntry(&survey.Entry{Analyzer: survey.AnalyzerModules, Kind: "module", Name: filepath.Base(dir)})
		closeErr := ss.Close()
		if err != nil || closeErr != nil {
			t.Fatalf("seed survey: %v, close: %v", err, closeErr)
		}
	}
	// Running in a subdirectory of the sibling checkout should load the
	// shared project configuration and decisions, but only the local map.
	a := resolveAnchor("")
	if a.DBPath != db {
		t.Fatalf("expected shared db %q, got %q", db, a.DBPath)
	}
	mustLoad(t, a.Root)
	for _, args := range [][]string{{"init"}, {"context"}, {"context", "--decisions-only"}} {
		text := captureStdout(t, func() {
			if err := cmdSession(a.DBPath, args); err != nil {
				t.Fatal(err)
			}
		})
		var got SessionInitResult
		if err := json.Unmarshal([]byte(text), &got); err != nil {
			t.Fatal(err)
		}
		if !got.Brief || len(got.Decisions) != 1 || got.Decisions[0].Topic != "shared" {
			t.Errorf("%v missing shared progressive context: %s", args, text)
		}
		if !hasFlag(args, "--decisions-only") && (len(got.CodebaseMap) != 1 || got.CodebaseMap[0].Name != "src") {
			t.Errorf("%v wrong checkout map: %v", args, got.CodebaseMap)
		}
	}
}

func TestSessionRejectsUnregisteredCheckout(t *testing.T) {
	db, root := newConfigProject(t)
	wt := newLinkedCheckout(t, root)
	pointer, err := os.ReadFile(filepath.Join(wt, ".git"))
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("AIDE_PROJECT_ROOT", root)
	t.Chdir(newLinkedCheckout(t, t.TempDir()))
	if a := resolveAnchor(""); a.DBPath != db || validateProjectRoot(a.DBPath) {
		t.Fatalf("expected rejected override for another project's linked checkout: %+v", a)
	}
	for _, marker := range []string{"", "gitdir: " + filepath.Join(root, ".git"), string(pointer)} {
		dir := t.TempDir()
		if marker != "" {
			if err := os.WriteFile(filepath.Join(dir, ".git"), []byte(marker), 0600); err != nil {
				t.Fatal(err)
			}
		}
		t.Chdir(dir)
		if validateProjectRoot(db) {
			t.Errorf("accepted unrelated project override with .git pointer %q", marker)
		}
	}
}

func TestBriefDecisionRevision(t *testing.T) {
	project := func(details string) SessionDecision {
		return sessionBrief(SessionInitResult{Decisions: []SessionDecision{{
			Topic: "os", Value: "Portable paths", Details: details,
		}}}).Decisions[0]
	}
	before, after := project("old details"), project("new details")
	mixed := sessionBrief(SessionInitResult{Decisions: []SessionDecision{{
		Topic: "os", Value: "Portable paths", Details: "old details",
		Assessment: "Portable paths with a personal default", LoomOrigins: []loomOrigin{{SourceID: "work"}},
	}}}).Decisions[0]
	if mixed.ProjectRevision != before.Revision || mixed.Revision == before.Revision || before.ProjectRevision != "" {
		t.Fatal("a mixed decision must identify its unchanged project component separately")
	}
	if before.Revision == "" || before.Revision != project("old details").Revision || before.Revision == after.Revision {
		t.Fatalf("unstable or stale revisions: %+v, %+v", before, after)
	}
	before.Revision, after.Revision = "", ""
	if before.Details != "" || !reflect.DeepEqual(before, after) {
		t.Fatal("a deferred edit should only change the revision")
	}
}

func TestSessionDecisionLayers(t *testing.T) {
	parent, child := cascadeFixture(t)
	isolateHome(t)
	t.Chdir(child)
	prior := config.Get()
	t.Cleanup(func() { config.Set(prior) })
	config.Set(&config.Config{Subscriptions: []config.SubscriptionConfig{{Name: "unavailable", Path: filepath.Join(child, "missing")}}})
	check := func(expected []string, flags ...string) {
		t.Helper()
		out := captureStdout(t, func() {
			if err := cmdSession(computeDBPath(child), append([]string{"context", "--brief"}, flags...)); err != nil {
				t.Error(err)
			}
		})
		var result SessionInitResult
		if err := json.Unmarshal([]byte(out), &result); err != nil {
			t.Fatal(err)
		}
		if result.DecisionsUnavailable || decisionByTopic(result.Decisions, "child-only") == nil ||
			!reflect.DeepEqual(result.IncompleteDecisionLayers, expected) {
			t.Fatalf("expected local rules with incomplete layers %v, got %s", expected, out)
		}
	}
	db := computeDBPath(parent)
	if err := os.Rename(db, db+".backup"); err != nil {
		t.Fatal(err)
	}
	check([]string{"peer"}, "--decisions-only")
	if err := os.WriteFile(db, []byte("invalid database"), 0o600); err != nil {
		t.Fatal(err)
	}
	check([]string{"parent", "peer"}, "--decisions-only")
	check([]string{"parent", "peer"})
	partial := sessionBrief(SessionInitResult{PersonalContextDiagnostics: []string{"source unavailable"}})
	if !reflect.DeepEqual(partial.IncompleteDecisionLayers, []string{"personal"}) {
		t.Fatalf("missing personal diagnostics: %+v", partial)
	}
}

func TestSessionDecisionsOnly(t *testing.T) {
	_, child := cascadeFixture(t)
	t.Chdir(child)
	isolateHome(t)
	t.Setenv("AIDE_MEMORY_INJECT", "1")
	t.Setenv("AIDE_DISCLOSURE_MODE", "progressive")
	t.Setenv("AIDE_CONTEXT_INJECTION_ENABLED", "")
	t.Setenv("AIDE_CONTEXT_DISCLOSURE_MODE", "")
	t.Setenv("AIDE_MEMORY_INJECTION_TOKEN_BUDGET", "7000")
	t.Setenv("AIDE_CONTEXT_INJECTION_TOKEN_BUDGET", "4200")
	prior := config.Get()
	t.Cleanup(func() { config.Set(prior) })
	write := func(path, content string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	write(config.GlobalFilePath(), `{"loom":{"enabled":true,"includes":[{"provider":"file","id":"guide","kind":"guidance","path":"guide.md","weight_modifier":45}]}}`)
	write(filepath.Join(home, "guide.md"), "User guidance.")
	write(filepath.Join(home, ".aide", "personal", "decisions", "style", "revision.md"), "---\ntopic: style\ndecision: Use complete sentences.\ncreated_at: 2026-01-01T00:00:00Z\n---\n\n# style\n")
	mustLoad(t, child)
	db := computeDBPath(child)
	st, err := store.NewBoltStore(db)
	if err != nil {
		t.Fatal(err)
	}
	err = st.AddMemory(&memory.Memory{Content: "Observe paths", Category: "learning", Tags: []string{"project:child"}})
	st.Close()
	if err != nil {
		t.Fatal(err)
	}
	hash := readSessionLoom().Hash
	if hash == "" {
		t.Fatal("fixture needs a real Loom hash")
	}
	read := func(args ...string) SessionInitResult {
		t.Helper()
		out := captureStdout(t, func() {
			if err := cmdSession(db, append([]string{"context", "--project=child"}, args...)); err != nil {
				t.Error(err)
			}
		})
		var got SessionInitResult
		if err := json.Unmarshal([]byte(out), &got); err != nil {
			t.Fatal(err)
		}
		return got
	}
	matched := "--if-loom-unchanged=" + hash
	narrow := read("--decisions-only", matched)
	if len(narrow.PersonalContextDiagnostics) != 1 || !strings.Contains(narrow.PersonalContextDiagnostics[0], "weight_modifier capped") ||
		len(narrow.IncompleteDecisionLayers) != 0 {
		t.Fatalf("a capped weight should leave the personal layer available for updates: %+v", narrow)
	}
	if narrow.InjectionTokenBudget != 4200 {
		t.Fatalf("decision refresh has budget %d, want 4200", narrow.InjectionTokenBudget)
	}
	if !narrow.Brief || !narrow.DecisionsOnly || narrow.DecisionsUnavailable ||
		len(narrow.Decisions) != 4 || decisionByTopic(narrow.Decisions, "style") == nil ||
		decisionByTopic(narrow.Decisions, "parent-only") == nil {
		t.Fatalf("narrow read lost effective rules: %+v", narrow)
	}
	if len(narrow.ProjectMemories)+len(narrow.GlobalMemories)+len(narrow.PersonalContext)+len(narrow.RecentSessions)+len(narrow.CodebaseMap) != 0 || narrow.Estate != nil {
		t.Fatalf("unexpected narrow context: %+v", narrow)
	}
	if got := read("--refresh-decisions", matched); !reflect.DeepEqual(narrow, got) {
		t.Fatalf("unchanged Loom inputs skipped the decision refresh: %+v", got)
	}
	for _, path := range []string{store.GetSearchPath(db), filepath.Join(child, ".aide", "survey")} {
		if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("narrow read opened %s: %v", path, err)
		}
	}
	if got := read("--decisions-only", "--full"); got.Brief || got.DecisionsOnly || got.Decisions == nil || len(got.Decisions) > 0 {
		t.Fatalf("complete mode should opt out: %+v", got)
	}
	for _, args := range [][]string{{matched}, {"--full", "--refresh-decisions", matched}} {
		if got := read(args...); got.Decisions != nil {
			t.Fatalf("expected unchanged Loom marker: %+v", got)
		}
	}
	regular := read("--refresh-decisions", "--if-loom-unchanged=stale")
	if regular.DecisionsOnly || len(regular.PersonalContext) != 1 || len(regular.ProjectMemories) != 1 || !reflect.DeepEqual(narrow.Decisions, regular.Decisions) {
		t.Fatalf("changed Loom inputs should return the full brief: %+v", regular)
	}
	t.Setenv("AIDE_CONTEXT_INJECTION_ENABLED", "0")
	mustLoad(t, child)
	if got := read("--decisions-only"); decisionByTopic(got.Decisions, "style") != nil || decisionByTopic(got.Decisions, "parent-only") == nil {
		t.Fatalf("explicit query with Loom disabled should retain project decisions only: %+v", got.Decisions)
	}
}

type failingDecisionStore struct{ store.Store }

func (failingDecisionStore) ListDecisions() ([]*memory.Decision, error) {
	return nil, errors.New("unavailable decision source")
}

func TestSessionDecisionReadFailures(t *testing.T) {
	isolateHome(t)
	db := newSessionTestDB(t)
	read := func() error { return cmdSession(db, []string{"context", "--brief", "--decisions-only"}) }
	t.Chdir(store.ProjectRootFromDB(db))
	if err := read(); err == nil {
		t.Fatal("missing database appeared to have zero rules")
	}
	db = startDaemonWithStore(t, func(path string) (store.Store, error) {
		st, err := store.NewBoltStore(path)
		return failingDecisionStore{st}, err
	})
	t.Chdir(store.ProjectRootFromDB(db))
	if err := read(); err == nil || !strings.Contains(err.Error(), "unavailable decision source") {
		t.Fatalf("expected daemon decision read failure, got %v", err)
	}
	out := captureStdout(t, func() {
		if err := cmdSession(db, []string{"context", "--brief"}); err != nil {
			t.Error(err)
		}
	})
	var result SessionInitResult
	if err := json.Unmarshal([]byte(out), &result); err != nil || !result.DecisionsUnavailable {
		t.Fatalf("a failed decision lookup must not revoke prior guidance: %s, %v", out, err)
	}
	t.Chdir(t.TempDir())
	if err := read(); err == nil || !strings.Contains(err.Error(), "outside the project root") {
		t.Fatalf("expected invalid project root, got %v", err)
	}
}
