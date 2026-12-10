package main

import (
	"slices"
	"testing"
	"time"

	"github.com/jmylchreest/aide/aide/pkg/memory"
	"github.com/jmylchreest/aide/aide/pkg/personalcontext"
)

func TestEffectiveContextRanksAndAdmitsScopes(t *testing.T) {
	weight := 1000
	records := []personalcontext.Record{
		{Kind: "decision", Topic: "notes", SourceID: "personal", Content: "Personal notes.", Precedence: &weight},
		{Kind: "decision", Topic: "notes", SourceID: "proxy-project", Content: "Project notes.", DecisionMetadata: memory.DecisionMetadata{Scope: "project", ScopeID: "aide"}},
		{Kind: "guidance", SourceID: "team", Content: "Team procedure.", DecisionMetadata: memory.DecisionMetadata{Scope: "team", ScopeID: "maintainers"}},
		{Kind: "guidance", SourceID: "other", Content: "Unrelated procedure.", DecisionMetadata: memory.DecisionMetadata{Scope: "project", ScopeID: "other"}},
	}
	result, guidance := rankContext("aide", "notes", nil, personalcontext.ReadResult{Records: records}, []string{"maintainers"})
	if len(result.Ranked) != 4 || result.Ranked[0].SourceID != "proxy-project" || result.Ranked[2].SourceID != "team" ||
		result.Ranked[1].Status != "shadowed" || result.Ranked[3].Status != "excluded" || result.Ranked[3].Content != "" {
		t.Fatalf("unexpected ranking: %+v", result.Ranked)
	}
	if len(guidance) != 1 || guidance[0].SourceID != "team" {
		t.Fatalf("unexpected admitted guidance: %+v", guidance)
	}
}

func TestLoomMemoryUsesNativeDecayAndAdditiveSourcePoints(t *testing.T) {
	now := time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC)
	native := &memory.Memory{ID: "native", Category: memory.CategoryLearning, CreatedAt: now.AddDate(0, 0, -30)}
	personal := &memory.Memory{ID: "loom-fresh", Category: memory.CategoryLearning, CreatedAt: now}
	old := &memory.Memory{ID: "loom-old", Category: memory.CategoryLearning, CreatedAt: now.AddDate(0, 0, -60), UpdatedAt: now}
	records := []personalcontext.Record{
		{SourceID: "fresh", Memory: personal, DecisionMetadata: memory.DecisionMetadata{Scope: memory.DecisionScopePersonal}},
		{SourceID: "older", Memory: old, DecisionMetadata: memory.DecisionMetadata{Scope: memory.DecisionScopePersonal}},
	}
	cfg := memory.DefaultScoringConfig()
	score := func() []SessionMemory {
		return sessionProjectMemories([]*memory.Memory{native}, nil, records, now, cfg)
	}
	got := score()
	if len(got) != 3 || got[0].ID != personal.ID || got[1].ID != native.ID || got[2].ID != old.ID ||
		got[0].Ranking.RecencyPoints != 25 || got[1].Ranking.RecencyPoints != 12.5 || got[2].Ranking.RecencyPoints != 6.25 {
		t.Fatalf("unexpected recency ranking: %+v", got)
	}
	cfg.DecayEnabled = false
	if got := score(); got[0].ID != native.ID || got[2].Ranking.RecencyPoints != 25 {
		t.Fatalf("unexpected ranking without decay: %+v", got)
	}
	cfg.DecayEnabled = true
	records[1].WeightModifier = 20
	if got := score(); got[0].ID != old.ID || got[0].Ranking.EffectiveScore != 56.25 {
		t.Fatalf("unexpected boosted rank: %+v", got)
	}
	cfg.ScoringEnabled = false
	if got := score(); got[0].ID != native.ID || got[0].Ranking.ScoringEnabled {
		t.Fatalf("unexpected ranking with the scorer disabled: %+v", got)
	}
}

func TestLoomPersonalProjectTags(t *testing.T) {
	records := make([]personalcontext.Record, 0, 3)
	for _, item := range []struct {
		topic string
		tags  []string
	}{
		{"general-worktree-policy", []string{"writing"}},
		{"named-project", []string{"project:other", "project:aide"}},
		{"different-project", []string{"project:other"}},
	} {
		records = append(records, personalcontext.Record{
			Kind: "decision", SourceID: "personal-decisions:work", StoreID: "work",
			Topic: item.topic, Content: "Decision for " + item.topic,
			DecisionMetadata: memory.DecisionMetadata{Scope: memory.DecisionScopePersonal, Tags: item.tags},
		})
	}
	got, _ := rankContext("aide", "", nil, personalcontext.ReadResult{Records: records}, nil)
	if len(got.Decisions) != 2 {
		t.Fatalf("expected only the general and matching decisions, got %+v", got.Decisions)
	}
	i := slices.IndexFunc(got.Ranked, func(row rankedContext) bool { return row.Status == "excluded" })
	if i < 0 || got.Ranked[i].Content != "" || got.Ranked[i].Reason != "personal decision is tagged for another project" {
		t.Fatalf("expected the other project's decision to be withheld: %+v", got.Ranked)
	}
	origin := got.Decisions[1].LoomOrigins[0]
	if origin.StoreID != "work" || !slices.Equal(origin.ProjectTags, []string{"project:other", "project:aide"}) {
		t.Fatalf("origin lost the managed store and project tags: %+v", origin)
	}
}

func TestExtractDecisionLayerPreservesPositionals(t *testing.T) {
	for _, tt := range []struct {
		args      []string
		layer     string
		remaining []string
	}{
		{[]string{"--layer=personal", "set", "topic", "value"}, "personal", []string{"set", "topic", "value"}},
		{[]string{"set", "topic", "value", "--layer=personal"}, "personal", []string{"set", "topic", "value"}},
		{[]string{"set", "topic", "--layer=personal"}, "", []string{"set", "topic", "--layer=personal"}},
		{[]string{"set-personal", "topic", "value"}, "personal", []string{"set", "topic", "value"}},
		{[]string{"import-personal", "-"}, "personal", []string{"import", "-"}},
	} {
		layer, remaining, err := extractDecisionLayer(tt.args)
		if err != nil || layer != tt.layer || !slices.Equal(remaining, tt.remaining) {
			t.Errorf("%v returned %q %v %v", tt.args, layer, remaining, err)
		}
	}
	if _, _, err := extractDecisionLayer([]string{"--layer=team", "set", "a", "b"}); err == nil {
		t.Fatal("unimplemented team write layer was accepted")
	}
}

func TestLoomPersonalMemoryProjectAdmission(t *testing.T) {
	m := &memory.Memory{
		ID: "work-note", Category: memory.CategoryLearning, Content: "Local note.",
		CreatedAt: time.Now(), Tags: []string{"project:aide", "source:user"},
	}
	record := personalcontext.Record{
		Kind: "memory", SourceID: "personal-memories:work", StoreID: "work", Memory: m, Content: m.Content,
		DecisionMetadata: memory.DecisionMetadata{Tags: m.Tags, Scope: memory.DecisionScopePersonal},
	}
	input := personalcontext.ReadResult{Records: []personalcontext.Record{record}}
	_, admitted := rankContext("aide", "", nil, input, nil)
	scored := sessionProjectMemories(nil, nil, admitted, time.Now(), memory.DefaultScoringConfig())
	if len(scored) != 1 || scored[0].Ranking == nil || scored[0].LoomOrigin.StoreID != "work" ||
		!slices.Equal(scored[0].LoomOrigin.ProjectTags, []string{"project:aide"}) {
		t.Fatalf("memory scoring or provenance was lost: %+v", scored)
	}
	ranked, excluded := rankContext("other", "", nil, input, nil)
	if len(excluded) != 0 || len(ranked.Ranked) != 1 || ranked.Ranked[0].Content != "" ||
		ranked.Ranked[0].Status != "excluded" {
		t.Fatalf("another project's personal memory survived admission: %+v %+v", ranked.Ranked, excluded)
	}
}
