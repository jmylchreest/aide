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
	cfg, err := loadSettings(home)
	return err == nil && cfg.Enabled
}

func Read() (personalcontext.ReadResult, []string) {
	home, err := os.UserHomeDir()
	if err != nil {
		return personalcontext.ReadResult{}, nil
	}
	cfg, err := loadSettings(home)
	if err != nil {
		return personalcontext.ReadResult{Diagnostics: addDiagnostic(nil, "invalid user Loom config: %v", err)}, nil
	}
	if !cfg.Enabled {
		return personalcontext.ReadResult{}, nil
	}
	cache := new(snapshotCache)
	response := cache.refreshInputs(home, observeSettings(home, cfg))
	records, diagnostics := personalcontext.DecodeRecords(response)
	return personalcontext.ReadResult{
		Records: records, Diagnostics: append(slices.Clone(response.Diagnostics), diagnostics...),
		Hash: contentOnly(response).Hash, Cache: cache.State,
	}, cfg.Teams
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
