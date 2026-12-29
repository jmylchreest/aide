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
	Index      string
	Search     string
	compact    bool
	backend    string
	checkout   string
	profile    storageProfile
	profileErr error
	auto       bool
}

// CheckoutCode selects the code store of the owning process. Remote clients
// query the daemon's store. The original layout remains the default.
func CheckoutCode(dir string) CodeLocation {
	cfg := config.Get()
	loc, err := configuredCodeLocation(dir, cfg.Code)
	loc.profileErr = err
	loc.checkout = dir
	loc.auto = cfg.Storage.AutoMigrate && hasIndicis && cfg.Code.ExperimentalBackend == "" && !codeEnvOverride()
	return loc
}

func checkoutCode(dir string, compact bool) CodeLocation {
	return codeLocation(dir, compact, "")
}

const (
	boltIndicis   = "bolt-indicis"
	packedIndicis = "indicis"
)

func (loc CodeLocation) IsPacked() bool { return loc.backend == packedIndicis }

func (loc CodeLocation) validate() error {
	if loc.profileErr != nil {
		return loc.profileErr
	}
	switch loc.backend {
	case "", "bleve":
		return nil
	case boltIndicis, packedIndicis:
		if !hasIndicis {
			return fmt.Errorf("code.experimental_backend=%s requires an AIDE build with indicis_backend", loc.backend)
		}
		if loc.IsPacked() && loc.compact {
			return fmt.Errorf("code.experimental_compact_refs applies only to Bolt code stores")
		}
		return nil
	default:
		return fmt.Errorf("unknown code.experimental_backend %q", loc.backend)
	}
}

// Keep every experimental pair in its own directory. Switching profiles
// never opens the user's existing code database with a different engine.
func codeLocation(dir string, compact bool, backend string) CodeLocation {
	name := "code"
	search := "search.bleve"
	if compact {
		name = "code-compact-v1"
	}
	switch backend {
	case boltIndicis:
		name += "-bolt-indicis-v1"
		search = "search.indicis-v2"
	case packedIndicis:
		name = "code-indicis-packed-v2"
		search = "search.indicis-v2"
	}
	return CodeLocation{Index: filepath.Join(dir, name, "index.db"), Search: filepath.Join(dir, name, search), compact: compact, backend: backend}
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
