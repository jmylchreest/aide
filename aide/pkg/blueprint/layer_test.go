package blueprint

import (
	"testing"

	"github.com/jmylchreest/aide/aide/pkg/memory"
)

func TestBlueprintLayerValidationAndResolution(t *testing.T) {
	base := func(schema int, def memory.DecisionScope, entry memory.DecisionScope) *Blueprint {
		return &Blueprint{
			SchemaVersion: schema,
			Name:          "mixed",
			DisplayName:   "Mixed",
			Description:   "Mixed layers",
			Version:       "1.0.0",
			DefaultLayer:  def,
			Decisions: []BlueprintDecision{
				{Topic: "t1", Decision: "d1", Rationale: "r1", Layer: entry},
				{Topic: "t2", Decision: "d2", Rationale: "r2"},
			},
		}
	}

	if err := base(3, memory.DecisionScopePersonal, memory.DecisionScopeProject).Validate(); err != nil {
		t.Fatalf("expected schema 3 valid layers to pass: %v", err)
	}
	if err := base(3, "", memory.DecisionScopeTeam).Validate(); err != nil {
		t.Fatalf("expected schema 3 team layer to pass: %v", err)
	}
	if err := base(2, "", memory.DecisionScopePersonal).Validate(); err == nil {
		t.Fatal("expected schema 2 with entry layer to fail")
	}
	if err := base(1, memory.DecisionScopePersonal, "").Validate(); err == nil {
		t.Fatal("expected schema 1 with default_layer to fail")
	}
	if err := base(3, "org", "").Validate(); err == nil {
		t.Fatal("expected unknown default_layer to fail")
	}
	if err := base(3, "", "invalid").Validate(); err == nil {
		t.Fatal("expected unknown decision layer to fail")
	}

	bp := base(3, memory.DecisionScopePersonal, memory.DecisionScopeProject)
	if got := bp.EffectiveLayer(bp.Decisions[0]); got != memory.DecisionScopeProject {
		t.Fatalf("decision override layer = %q, want %q", got, memory.DecisionScopeProject)
	}
	if got := bp.EffectiveLayer(bp.Decisions[1]); got != memory.DecisionScopePersonal {
		t.Fatalf("inherited layer = %q, want %q", got, memory.DecisionScopePersonal)
	}
	if got := (&Blueprint{}).EffectiveLayer(BlueprintDecision{}); got != memory.DecisionScopeProject {
		t.Fatalf("default unset layer = %q, want %q", got, memory.DecisionScopeProject)
	}
}

func TestValidateBundleRejectsConflictingLayers(t *testing.T) {
	a := &Blueprint{
		SchemaVersion: 3, Name: "a", DisplayName: "A", Description: "A", Version: "1.0.0",
		Decisions: []BlueprintDecision{{Topic: "shared", Decision: "d", Rationale: "r", Layer: memory.DecisionScopeProject}},
	}
	b := &Blueprint{
		SchemaVersion: 3, Name: "b", DisplayName: "B", Description: "B", Version: "1.0.0",
		Decisions: []BlueprintDecision{{Topic: "shared", Decision: "d", Rationale: "r", Layer: memory.DecisionScopePersonal}},
	}
	if err := ValidateBundle([]*Blueprint{a, b}); err == nil {
		t.Fatal("expected conflicting layers for the same topic to fail")
	}
}

func TestValidateBundlePersonalSupersession(t *testing.T) {
	rule := func(topic, target string) *Blueprint {
		return &Blueprint{
			SchemaVersion: 3, Name: topic, DefaultLayer: memory.DecisionScopePersonal,
			DefaultApplicability: &memory.Applicability{Kind: "project"},
			Decisions: []BlueprintDecision{{
				Topic: topic, DecisionContext: memory.DecisionContext{Supersedes: []string{target}},
			}},
		}
	}
	a, b := rule("a", "b"), rule("b", "a")
	if err := ValidateBundle([]*Blueprint{a, b}); err == nil {
		t.Fatal("accepted a cycle across two personal blueprints")
	}
	b.Decisions[0].Layer = memory.DecisionScopeProject
	if err := ValidateBundle([]*Blueprint{a, b}); err != nil {
		t.Fatalf("merged unrelated destination graphs: %v", err)
	}
}
