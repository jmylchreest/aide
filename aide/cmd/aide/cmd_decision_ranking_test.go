package main

import (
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
