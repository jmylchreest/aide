package store

import (
	"fmt"
	"path/filepath"

	"github.com/jmylchreest/aide/aide/pkg/config"
	bolt "go.etcd.io/bbolt"
)

// CodeLocation pairs the checkout's code database and derived search index.
// The mode is captured at selection so lazy opens use the same layout.
type CodeLocation struct {
	Index   string
	Search  string
	compact bool
}

// CheckoutCode selects the code store of the owning process. Remote clients
// query the daemon's store. The original layout remains the default.
func CheckoutCode(dir string) CodeLocation {
	return checkoutCode(dir, config.Get().Code.ExperimentalCompactRefs)
}

func checkoutCode(dir string, compact bool) CodeLocation {
	name := "code"
	if compact {
		name = "code-compact-v1"
	}
	return CodeLocation{Index: filepath.Join(dir, name, "index.db"), Search: filepath.Join(dir, name, "search.bleve"), compact: compact}
}

// Keep experimental versions outside the production migration sequence so
// an older reader cannot interpret a compact row as legacy JSON.
const compactSchemaBase uint64 = 1 << 32

func (loc CodeLocation) migrate(db *bolt.DB) error {
	if !loc.compact {
		return RunCodeMigrations(db)
	}
	current, err := GetCodeSchemaVersion(db)
	if err != nil {
		return err
	}
	if current != 0 && current < compactSchemaBase {
		return fmt.Errorf("refusing to convert existing code schema %d in place", current)
	}
	cfg := codeMigrationConfig()
	cfg.target += compactSchemaBase
	cfg.migrations = append([]migration(nil), cfg.migrations...)
	for i := range cfg.migrations {
		cfg.migrations[i].version += compactSchemaBase
	}
	return runMigrations(db, cfg)
}
