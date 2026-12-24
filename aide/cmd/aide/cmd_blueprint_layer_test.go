package main

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jmylchreest/aide/aide/pkg/blueprint"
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

func TestBlueprintImportRoutesLayersAndRetriesIdempotently(t *testing.T) {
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

	var calls []string
	var storeIDs []string
	savedPersonal := map[string]bool{}
	failFlaky := true

	writer := func(in personalcontext.ApplyInput) (personalcontext.ApplyResponse, error) {
		storeIDs = append(storeIDs, in.StoreID)
		topic := ""
		for _, line := range strings.Split(in.Markdown, "\n") {
			if after, ok := strings.CutPrefix(line, "topic: "); ok {
				topic = strings.TrimSpace(after)
				break
			}
		}
		calls = append(calls, topic)
		if topic == "pers-flaky" && failFlaky {
			return personalcontext.ApplyResponse{}, errors.New("disk full")
		}
		if savedPersonal[topic] {
			return personalcontext.ApplyResponse{Topic: topic, StoreID: in.StoreID, Status: "exists"}, nil
		}
		savedPersonal[topic] = true
		return personalcontext.ApplyResponse{Topic: topic, StoreID: in.StoreID, Status: "saved"}, nil
	}

	opts := blueprintImportOptions{
		personalStoreID: "work",
		personalWriter:  writer,
	}

	res1, err := importBlueprintWithOptions(backend, bp, opts)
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
	for _, id := range storeIDs {
		if id != "work" {
			t.Fatalf("personal store ID = %q, want %q", id, "work")
		}
	}

	if _, err := backend.GetDecision("pers-ok"); err == nil {
		t.Fatal("personal decision must not be written to project store")
	}

	failFlaky = false
	res2, err := importBlueprintWithOptions(backend, bp, opts)
	if err != nil {
		t.Fatalf("retry failed: %v", err)
	}
	if res2.Imported != 0 || res2.PersonalImported != 1 || res2.Skipped != 2 {
		t.Fatalf("retry counts = (proj=%d, personal=%d, skipped=%d), want (0, 1, 2)", res2.Imported, res2.PersonalImported, res2.Skipped)
	}
	if !slices.Equal(res2.SucceededTopics, []string{"pers-flaky"}) {
		t.Fatalf("retry succeeded = %v, want [pers-flaky]", res2.SucceededTopics)
	}
}

func TestBlueprintImportAutoDetectSkipsPersonalAndTeam(t *testing.T) {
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

	writerCalled := false
	res, err := importBlueprintWithOptions(backend, bp, blueprintImportOptions{
		detect: true,
		personalWriter: func(personalcontext.ApplyInput) (personalcontext.ApplyResponse, error) {
			writerCalled = true
			return personalcontext.ApplyResponse{}, nil
		},
	})
	if err != nil {
		t.Fatalf("detect import failed: %v", err)
	}
	if writerCalled {
		t.Fatal("auto-detect must not write personal decisions")
	}
	if res.Imported != 1 || res.PersonalSkipped != 1 || res.TeamSkipped != 1 {
		t.Fatalf("counts = (proj=%d, personalSkipped=%d, teamSkipped=%d), want (1, 1, 1)", res.Imported, res.PersonalSkipped, res.TeamSkipped)
	}
	if _, err := backend.GetDecision("team-rule"); err == nil {
		t.Fatal("team decision must not be written to project store")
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
	res, err := importBlueprintWithOptions(backend, bp, blueprintImportOptions{})
	if err == nil {
		t.Fatal("expected explicit import of team entry to fail")
	}
	if res.TeamSkipped != 1 || !slices.Equal(res.FailedTopics, []string{"org-policy"}) {
		t.Fatalf("unexpected result: %+v", res)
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
