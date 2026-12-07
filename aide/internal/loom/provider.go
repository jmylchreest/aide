package loom

import (
	"os"
	"slices"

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
