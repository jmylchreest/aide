package blueprint

import (
	"fmt"
	"reflect"
	"slices"

	"github.com/jmylchreest/aide/aide/pkg/memory"
)

func (bp *Blueprint) DecisionRecord(d BlueprintDecision) *memory.Decision {
	return &memory.Decision{Topic: d.Topic, Decision: d.Decision, Rationale: d.Rationale, Details: d.Details, References: d.References, Precedence: bp.EffectivePrecedence(d), DecisionContext: bp.EffectiveContext(d)}
}

// SameContent excludes provenance and revision timestamps, which differ when
// two bundles intentionally include an identical decision.
func SameContent(a, b *memory.Decision) bool {
	return a.Topic == b.Topic && a.Decision == b.Decision && a.Rationale == b.Rationale && a.Details == b.Details && a.Precedence == b.Precedence && slices.Equal(a.References, b.References) && reflect.DeepEqual(a.DecisionContext, b.DecisionContext)
}

// ValidateBundle checks the complete import before any records are written.
func ValidateBundle(bps []*Blueprint) error {
	seen := map[string]*memory.Decision{}
	layers := map[string]memory.DecisionScope{}
	owners := map[string]string{}
	contexts := map[string]memory.DecisionContext{}
	personal := map[string]memory.DecisionContext{}
	for _, bp := range bps {
		for _, d := range bp.Decisions {
			record := bp.DecisionRecord(d)
			layer := bp.EffectiveLayer(d)
			if previous, ok := seen[d.Topic]; ok {
				if layers[d.Topic] != layer {
					return fmt.Errorf("conflicting layer for topic %q in blueprints %s (%s) and %s (%s)", d.Topic, owners[d.Topic], layers[d.Topic], bp.Name, layer)
				}
				if !SameContent(previous, record) {
					return fmt.Errorf("conflicting topic %q in blueprints %s and %s; use distinct topics and explicit supersedes", d.Topic, owners[d.Topic], bp.Name)
				}
			}
			seen[d.Topic], layers[d.Topic], owners[d.Topic] = record, layer, bp.Name
			switch layer {
			case memory.DecisionScopeProject:
				contexts[d.Topic] = record.DecisionContext
			case memory.DecisionScopePersonal:
				personal[d.Topic] = record.DecisionContext
			case memory.DecisionScopeTeam:
				// Team rules are published through a subscription.
				continue
			}
		}
	}
	if err := memory.ValidateSupersession(contexts); err != nil {
		return err
	}
	return memory.ValidateSupersession(personal)
}
