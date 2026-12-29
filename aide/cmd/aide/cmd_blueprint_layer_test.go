package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jmylchreest/aide/aide/internal/loom"
	"github.com/jmylchreest/aide/aide/pkg/blueprint"
	"github.com/jmylchreest/aide/aide/pkg/config"
	"github.com/jmylchreest/aide/aide/pkg/contextshare"
	"github.com/jmylchreest/aide/aide/pkg/memory"
	"github.com/jmylchreest/aide/aide/pkg/personalcontext"
)

func newTestBlueprintBackend(t *testing.T) *Backend {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), ".aide", "memory", "memory.db")
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	backend, err := NewBackend(dbPath)
	if err != nil {
		t.Fatalf("NewBackend: %v", err)
	}
	t.Cleanup(func() { backend.Close() })
	return backend
}

func importTestBlueprint(backend *Backend, bp *blueprint.Blueprint, opts blueprintImportOptions) (blueprint.ImportResult, error) {
	current, err := prepareBlueprintImport(backend, []*blueprint.Blueprint{bp}, opts)
	if err != nil {
		return blueprint.ImportResult{}, err
	}
	results, err := importBlueprintWithOptions(backend, []*blueprint.Blueprint{bp}, opts, current)
	return results[0], err
}

func TestBlueprintImportRoutesLayersAndRetriesIdempotently(t *testing.T) {
	isolateHome(t)
	if err := os.MkdirAll(filepath.Dir(config.GlobalFilePath()), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(config.GlobalFilePath(), []byte(`{"loom":{"stores":{"work":{"path":"~/work"}}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	backend := newTestBlueprintBackend(t)

	bp := &blueprint.Blueprint{
		SchemaVersion: 3,
		Name:          "mixed",
		DisplayName:   "Mixed",
		Description:   "Mixed personal and project entries",
		Version:       "1.0.0",
		DefaultLayer:  memory.DecisionScopePersonal,
		Decisions: []blueprint.BlueprintDecision{
			{Topic: "proj-rule", Decision: "Use gofmt", Rationale: "Consistent style", Layer: memory.DecisionScopeProject},
			{Topic: "pers-ok", Decision: "Keep reviews terse", Rationale: "Personal habit"},
			{Topic: "pers-flaky", Decision: "Use dark theme", Rationale: "Personal comfort"},
		},
	}

	// Exercise the real Loom revision store, including a failed first import.
	bp.Decisions[2].Details = strings.Repeat("x", personalcontext.MaxDecisionMarkdown)
	opts := blueprintImportOptions{personalStoreID: "work"}
	preview := opts
	preview.dryRun = true
	simulated, err := importTestBlueprint(backend, bp, preview)
	if err == nil || !strings.Contains(err.Error(), "size limit") || !slices.Equal(simulated.FailedTopics, []string{"pers-flaky"}) {
		t.Fatalf("dry run missed an oversized decision: %+v, %v", simulated, err)
	}
	if records, err := loom.StoreDecisions("work"); err != nil || len(records) != 0 {
		t.Fatalf("dry run wrote personal decisions: %+v, %v", records, err)
	}
	res1, err := importTestBlueprint(backend, bp, opts)
	if err == nil {
		t.Fatal("expected partial failure error on pers-flaky")
	}
	if res1.Imported != 1 || res1.PersonalImported != 1 {
		t.Fatalf("first import counts = (proj=%d, personal=%d), want (1, 1)", res1.Imported, res1.PersonalImported)
	}
	if !slices.Equal(res1.SucceededTopics, []string{"proj-rule", "pers-ok"}) {
		t.Fatalf("succeeded = %v, want [proj-rule pers-ok]", res1.SucceededTopics)
	}
	if !slices.Equal(res1.FailedTopics, []string{"pers-flaky"}) {
		t.Fatalf("failed = %v, want [pers-flaky]", res1.FailedTopics)
	}
	if _, err := backend.GetDecision("pers-ok"); err == nil {
		t.Fatal("personal decision must not be written to project store")
	}

	bp.Decisions[2].Details = ""
	res2, err := importTestBlueprint(backend, bp, opts)
	if err != nil {
		t.Fatalf("retry failed: %v", err)
	}
	if res2.Imported != 0 || res2.PersonalImported != 1 || res2.Skipped != 2 {
		t.Fatalf("retry counts = (proj=%d, personal=%d, skipped=%d), want (0, 1, 2)", res2.Imported, res2.PersonalImported, res2.Skipped)
	}
	if !slices.Equal(res2.SucceededTopics, []string{"pers-flaky"}) {
		t.Fatalf("retry succeeded = %v, want [pers-flaky]", res2.SucceededTopics)
	}
	for _, topic := range []string{"pers-ok", "pers-flaky"} {
		files, err := os.ReadDir(filepath.Join(os.Getenv("HOME"), "work", "decisions", contextshare.TopicName(topic)))
		if err != nil || len(files) != 1 {
			t.Fatalf("expected one revision of %s after retry, got %v, %v", topic, files, err)
		}
	}
}

func TestBlueprintImportAutoDetectSkipsPersonalAndTeam(t *testing.T) {
	isolateHome(t)
	backend := newTestBlueprintBackend(t)

	bp := &blueprint.Blueprint{
		SchemaVersion: 3,
		Name:          "detect-mixed",
		DisplayName:   "Detect Mixed",
		Description:   "Mixed layers for auto-detect",
		Version:       "1.0.0",
		Decisions: []blueprint.BlueprintDecision{
			{Topic: "proj", Decision: "p", Rationale: "r", Layer: memory.DecisionScopeProject},
			{Topic: "pers", Decision: "p", Rationale: "r", Layer: memory.DecisionScopePersonal},
			{Topic: "team-rule", Decision: "p", Rationale: "r", Layer: memory.DecisionScopeTeam},
		},
	}

	res, err := importTestBlueprint(backend, bp, blueprintImportOptions{
		detect: true, personalStoreID: "personal",
	})
	if err != nil {
		t.Fatalf("detect import failed: %v", err)
	}
	if records, err := loom.StoreDecisions("personal"); err != nil || len(records) != 0 {
		t.Fatalf("unexpected personal decisions after auto-detect: %v, %v", records, err)
	}
	if res.Imported != 1 || res.PersonalSkipped != 1 || res.TeamSkipped != 1 {
		t.Fatalf("counts = (proj=%d, personalSkipped=%d, teamSkipped=%d), want (1, 1, 1)", res.Imported, res.PersonalSkipped, res.TeamSkipped)
	}
	if _, err := backend.GetDecision("team-rule"); err == nil {
		t.Fatal("team decision must not be written to project store")
	}
}

func TestBlueprintPersonalOptInAndOwnership(t *testing.T) {
	dbPath, root := newConfigProject(t)
	loadBlueprintConfig(t, root)
	dir := blueprintOverrideDir(dbPath)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	bp := registryBlueprint("go", "Use the blueprint preference")
	bp.SchemaVersion = 3
	bp.DefaultLayer = memory.DecisionScopePersonal
	run := func(args ...string) string {
		t.Helper()
		data, err := json.Marshal(bp)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "go.json"), data, 0o600); err != nil {
			t.Fatal(err)
		}
		out := captureStdout(t, func() {
			err = blueprintImport(dbPath, append([]string{"go"}, args...))
		})
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	check := func(want string) {
		t.Helper()
		records, err := loom.StoreDecisions("personal")
		if err != nil {
			t.Fatal(err)
		}
		if want == "" && len(records) == 0 {
			return
		}
		if d := records["go"]; d == nil || d.Decision != want {
			t.Fatalf("personal topic = %+v, want %q", d, want)
		}
	}
	if out := run("--force"); !strings.Contains(out, "--personal-store=ID") {
		t.Fatal(out)
	}
	check("")
	const optIn = "--personal-store=personal"
	run(optIn, "--dry-run")
	check("")
	if err := personalDecisionWrite("set", []string{"go", "User preference"}, "personal"); err != nil {
		t.Fatal(err)
	}
	run(optIn)
	check("User preference")
	run(optIn, "--force")
	check("Use the blueprint preference")
	bp.Decisions[0].Decision = "Updated preference"
	run(optIn)
	check("Use the blueprint preference")
	bp.Version = "2.0.0"
	run(optIn)
	check("Updated preference")
	if out := run(optIn, "--dry-run"); !strings.Contains(out, "1 skipped (already set)") {
		t.Fatal(out)
	}

	// A partial read cannot establish that an existing topic is safe to update.
	invalid := filepath.Join(os.Getenv("HOME"), ".aide", "personal", "decisions", "invalid.md")
	if err := os.WriteFile(invalid, []byte("invalid record"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := blueprintImport(dbPath, []string{"go", optIn}); err == nil || !strings.Contains(err.Error(), "cannot verify ownership") {
		t.Fatalf("expected an incomplete personal store to block import, got %v", err)
	}
}

func TestBlueprintImportRejectsExplicitTeamLayer(t *testing.T) {
	backend := newTestBlueprintBackend(t)

	bp := &blueprint.Blueprint{
		SchemaVersion: 3,
		Name:          "team-bp",
		DisplayName:   "Team",
		Description:   "Team entry",
		Version:       "1.0.0",
		Decisions: []blueprint.BlueprintDecision{
			{Topic: "org-policy", Decision: "Use SSO", Rationale: "Security", Layer: memory.DecisionScopeTeam},
		},
	}
	res, err := importTestBlueprint(backend, bp, blueprintImportOptions{})
	if err == nil {
		t.Fatal("expected explicit import of team entry to fail")
	}
	if res.TeamSkipped != 1 || !slices.Equal(res.FailedTopics, []string{"org-policy"}) {
		t.Fatalf("unexpected result: %+v", res)
	}
}

func TestBlueprintProjectReversesSupersession(t *testing.T) {
	dbPath, root := newConfigProject(t)
	loadBlueprintConfig(t, root)
	scope := &memory.Applicability{Kind: "project"}
	backend, err := NewBackend(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	_, err = backend.SetDecision("b", "Older rule", "", "", "owner", nil, nil,
		&memory.DecisionContext{Applicability: scope, Supersedes: []string{"a"}})
	backend.Close()
	if err != nil {
		t.Fatal(err)
	}
	bp := registryBlueprint("a", "New rule")
	bp.SchemaVersion = 3
	bp.DefaultApplicability = scope
	bp.Decisions[0].Supersedes = []string{"b"}
	bp.Decisions = append(bp.Decisions, blueprint.BlueprintDecision{
		Topic: "b", Decision: "Replacement", Rationale: "Remove the old edge",
	})
	path := filepath.Join(root, "replacement.json")
	data, err := json.Marshal(bp)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, flags := range [][]string{{path, "--force", "--dry-run"}, {path, "--force"}} {
		if err := blueprintImport(dbPath, flags); err != nil {
			t.Fatalf("valid project replacement failed with %v: %v", flags, err)
		}
	}
	backend, err = NewBackend(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer backend.Close()
	a, err := backend.GetDecision("a")
	if err != nil || !slices.Equal(a.Supersedes, []string{"b"}) {
		t.Fatalf("wrong replacement rule: %+v, %v", a, err)
	}
	b, err := backend.GetDecision("b")
	if err != nil || len(b.Supersedes) != 0 {
		t.Fatalf("old edge remains: %+v, %v", b, err)
	}
}

func TestBlueprintImportPersonalSupersession(t *testing.T) {
	dbPath, root := newConfigProject(t)
	if err := os.MkdirAll(filepath.Dir(config.GlobalFilePath()), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(config.GlobalFilePath(), []byte(`{"loom":{"stores":{"work":{"path":"~/work"}}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	loadBlueprintConfig(t, root)
	if err := personalDecisionWrite("set", []string{"b", "User rule", `--context={"applicability":{"kind":"project"},"supersedes":["a"]}`}, "work"); err != nil {
		t.Fatal(err)
	}
	bp := registryBlueprint("mixed", "Project rule")
	bp.SchemaVersion = 3
	bp.DefaultApplicability = &memory.Applicability{Kind: "project"}
	bp.Decisions = append(bp.Decisions, blueprint.BlueprintDecision{
		Topic: "b", Decision: "Replacement", Rationale: "Remove the old edge", Layer: memory.DecisionScopePersonal,
	})
	next := registryBlueprint("a", "New rule")
	next.SchemaVersion = 3
	next.DefaultApplicability = bp.DefaultApplicability
	next.DefaultLayer = memory.DecisionScopePersonal
	next.Decisions[0].Supersedes = []string{"b"}
	run := func(flags ...string) error {
		t.Helper()
		var paths []string
		for _, entry := range []*blueprint.Blueprint{bp, next} {
			data, err := json.Marshal(entry)
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(root, entry.Name+".json")
			if err := os.WriteFile(path, data, 0o600); err != nil {
				t.Fatal(err)
			}
			paths = append(paths, path)
		}
		return blueprintImport(dbPath, append(paths, flags...))
	}

	// The user's rule survives a normal import, closing the cycle with a.
	const work = "--personal-store=work"
	for _, flags := range [][]string{{work, "--dry-run"}, {work}} {
		if err := run(flags...); err == nil || !strings.Contains(err.Error(), "supersession cycle") {
			t.Fatalf("expected a cycle with %v, got %v", flags, err)
		}
	}
	b, err := NewBackend(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	project, err := b.ListDecisions()
	b.Close()
	if err != nil || len(project) != 0 {
		t.Fatalf("project changed before validation: %v, %v", project, err)
	}
	if rules, err := loom.StoreDecisions("work"); err != nil || len(rules) != 1 || rules["a"] != nil {
		t.Fatalf("unexpected work store after failed validation: %v, %v", rules, err)
	}
	if err := run("--personal-store=personal"); err != nil {
		t.Fatalf("unrelated store blocked import: %v", err)
	}
	if err := run(work, "--force", "--dry-run"); err != nil {
		t.Fatalf("dry run did not carry forward the replacement of b: %v", err)
	}
	bp, next = next, bp
	if err := run(work, "--force", "--dry-run"); err != nil {
		t.Fatalf("a valid replacement depends on bundle order: %v", err)
	}
	bp, next = next, bp
	// A failed replacement leaves b active even though preflight expected
	// the update to remove its edge.
	bp.Decisions[1].Details = strings.Repeat("x", personalcontext.MaxDecisionMarkdown)
	if err := run(work, "--force"); err == nil || !strings.Contains(err.Error(), "supersession cycle") {
		t.Fatalf("expected cycle after b failed to publish, got %v", err)
	}
	if rules, err := loom.StoreDecisions("work"); err != nil || rules["a"] != nil {
		t.Fatalf("published a after b failed to update: %v, %v", rules, err)
	}
	bp.Decisions[1].Details = ""
	bp, next = next, bp
	if err := run(work, "--force"); err != nil {
		t.Fatalf("replacing b should break the cycle: %v", err)
	}
	rules, err := loom.StoreDecisions("work")
	if err != nil || rules["b"] == nil || len(rules["b"].Supersedes) != 0 || rules["a"] == nil || !slices.Equal(rules["a"].Supersedes, []string{"b"}) {
		t.Fatalf("wrong supersession after replacement: %v, %v", rules, err)
	}
}

func TestParseBlueprintPersonalStoreFlag(t *testing.T) {
	if got, err := parseBlueprintPersonalStoreFlag([]string{"go"}); err != nil || got != "" {
		t.Fatalf("got (%q, %v), want (\"\", nil)", got, err)
	}
	if got, err := parseBlueprintPersonalStoreFlag([]string{"--personal-store=work", "go"}); err != nil || got != "work" {
		t.Fatalf("got (%q, %v), want (\"work\", nil)", got, err)
	}
	for _, args := range [][]string{
		{"--personal-store"},
		{"--personal-store="},
		{"--personal-store=   "},
		{"--personal-store=a", "--personal-store=b"},
	} {
		if _, err := parseBlueprintPersonalStoreFlag(args); err == nil {
			t.Errorf("expected error for args %v", args)
		}
	}
}
