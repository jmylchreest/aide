package loom

import (
	"fmt"
	"os"
	"slices"

	"github.com/jmylchreest/aide/aide/pkg/memory"
	"github.com/jmylchreest/aide/aide/pkg/personalcontext"
)

func Enabled() bool {
	home, err := os.UserHomeDir()
	if err != nil {
		return false
	}
	if snapshot := liveSnapshot.Load(); snapshot != nil && snapshot.home == home {
		return snapshot.inputs.Enabled
	}
	cfg, err := loadSettings(home)
	return err == nil && cfg.Enabled
}

func Read() (personalcontext.ReadResult, []string) {
	home, err := os.UserHomeDir()
	if err != nil {
		return personalcontext.ReadResult{}, nil
	}
	if snapshot := liveSnapshot.Load(); snapshot != nil && snapshot.home == home {
		return decodeSnapshot(snapshot.inputs, snapshot.cache)
	}
	_, inputs := collectSources(home)
	if !inputs.Enabled {
		return decodeSnapshot(inputs, snapshotCache{})
	}
	cache := new(snapshotCache)
	response := cache.refreshInputs(home, inputs)
	return decodeSnapshot(inputs, snapshotCache{Response: response, State: cache.State})
}

func decodeSnapshot(inputs sourceInputs, cache snapshotCache) (personalcontext.ReadResult, []string) {
	if !inputs.Enabled {
		return personalcontext.ReadResult{Diagnostics: slices.Clone(inputs.Diagnostics)}, nil
	}
	response := cache.Response
	records, diagnostics := personalcontext.DecodeRecords(response)
	return personalcontext.ReadResult{
		Records: records, Diagnostics: append(slices.Clone(response.Diagnostics), diagnostics...),
		Hash: contentOnly(response).Hash, Cache: cache.State,
	}, slices.Clone(inputs.Teams)
}

func Apply(input personalcontext.ApplyInput) (personalcontext.ApplyResponse, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return personalcontext.ApplyResponse{}, err
	}
	return applyDecision(home, &input)
}

// CheckImport runs the same record and write guard checks as publication
// without creating directories or publishing a revision.
func CheckImport(storeID, markdown string) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	_, err = applyStoreDecision(home, &personalcontext.ApplyInput{StoreID: storeID, Markdown: markdown, Import: true}, true)
	return err
}

// StoreDecisions reads the latest revision per topic from a single write
// destination, even when session injection is disabled. Imports need a
// complete, fresh view of ownership before appending any revisions.
func StoreDecisions(id string) (map[string]*memory.Decision, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	id, path, err := personalStoreDestination(home, id)
	if err != nil {
		return nil, err
	}
	latest, diagnostics := latestPersonalDecisions(observeDecisionSources(path), decisionSourceID(id))
	if len(diagnostics) > 0 {
		return nil, fmt.Errorf("cannot verify ownership in personal store %q: %s", id, diagnostics[0])
	}
	return latest, nil
}

// CheckStore verifies a selector without opening a project database.
func CheckStore(id string) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	cfg, err := loadSettings(home)
	if err != nil {
		return err
	}
	_, err = cfg.storePath(home, id)
	return err
}
