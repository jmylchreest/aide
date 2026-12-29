package store

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/jmylchreest/aide/aide/pkg/checkout"
	bolt "go.etcd.io/bbolt"
)

// StoragePlan covers one independently recoverable domain. Bytes is the
// apparent size of the selected tree, excluding separate Bolt databases.
type StoragePlan struct {
	Domain  string `json:"domain"`
	Current string `json:"current"`
	Target  string `json:"target"`
	Action  string `json:"action"`
	Path    string `json:"path"`
	Bytes   int64  `json:"bytes"`
}

func storageDomains(domains []string) ([]string, error) {
	if len(domains) == 0 {
		return []string{"memory", "findings", "survey", "code"}, nil
	}
	seen := map[string]bool{}
	for _, domain := range domains {
		switch domain {
		case "memory", "findings", "survey", "code":
		default:
			return nil, fmt.Errorf("unknown storage domain %q", domain)
		}
		if seen[domain] {
			return nil, fmt.Errorf("duplicate storage domain %q", domain)
		}
		seen[domain] = true
	}
	return domains, nil
}

func storeDirectory(dbPath, root, domain string, create bool) (string, error) {
	if domain == "memory" {
		return filepath.Dir(dbPath), nil
	}
	lookup := checkout.Lookup
	if create {
		lookup = checkout.Resolve
	}
	info, err := lookup(ProjectRootFromDB(dbPath), root)
	if err != nil {
		return "", err
	}
	if create {
		if err = RegisterCheckout(dbPath, info); err != nil {
			return "", err
		}
	}
	dir := CheckoutDir(dbPath, info)
	if domain != "code" {
		dir = filepath.Join(dir, domain)
	}
	return dir, nil
}

func planDomain(dir, domain, target string) (StoragePlan, error) {
	r := StoragePlan{Domain: domain, Target: target, Current: "bleve", Action: "build"}
	if dir == "" {
		r.Action = "select on first open"
		return r, nil
	}
	p, err := readProfile(dir, domain)
	if err != nil {
		return r, err
	}
	if p.Backend != "" {
		r.Current = p.Backend
	}
	if domain == "code" {
		loc, err := activeCodeLocation(dir)
		if err != nil {
			return r, err
		}
		dst, err := codeMigrationTarget(dir, target)
		if err != nil {
			return r, err
		}
		r.Current, r.Target = loc.backend, dst.backend
		if r.Current == "" {
			r.Current = "bleve"
		}
		if r.Target == "" {
			r.Target = "bleve"
		}
		r.Path = filepath.Dir(loc.Index)
	} else {
		r.Path = selectedDomainPath(dir, domain, p)
		if p.surveySearchOnly() {
			r.Current = boltIndicis
		}
	}
	if p.surveySearchOnly() && target == "indicis" {
		r.Action = "move records"
	} else if r.Target == r.Current {
		r.Action = "verify"
	}
	err = filepath.WalkDir(r.Path, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			if os.IsNotExist(err) {
				return nil
			}
			return err
		}
		if entry.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("unexpected link in storage: %s", path)
		}
		if entry.Type().IsRegular() {
			info, e := entry.Info()
			if e != nil {
				return e
			}
			r.Bytes += info.Size()
		}
		return nil
	})
	return r, err
}

// PlanStorage does not register a checkout, create directories or open a
// database. It may run while the daemon owns the project.
func PlanStorage(dbPath, root string, domains []string, rollback bool) ([]StoragePlan, error) {
	domains, err := storageDomains(domains)
	if err != nil {
		return nil, err
	}
	target := "indicis"
	if rollback {
		target = "bleve"
	}
	var rows []StoragePlan
	for _, domain := range domains {
		dir, e := storeDirectory(dbPath, root, domain, false)
		if e != nil && !os.IsNotExist(e) {
			return nil, e
		}
		row, e := planDomain(dir, domain, target)
		if e != nil {
			return nil, e
		}
		rows = append(rows, row)
	}
	return rows, nil
}

// MigrateStorage publishes one domain at a time. On failure, completed
// domains remain valid and a retry verifies them before continuing.
func MigrateStorage(ctx context.Context, dbPath, root string, domains []string, rollback bool) ([]StoragePlan, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	rows, err := PlanStorage(dbPath, root, domains, rollback)
	if err != nil {
		return nil, err
	}
	if !rollback && !hasIndicis {
		return nil, errors.New("migration to Indicis requires an AIDE build with indicis_backend")
	}
	target := "indicis"
	if rollback {
		target = "bleve"
	}
	for _, r := range rows {
		if r.Domain == "code" && codeEnvOverride() {
			return nil, errors.New("unset AIDE_CODE_EXPERIMENTAL_BACKEND and AIDE_CODE_EXPERIMENTAL_COMPACT_REFS before migrating code")
		}
	}
	for i := range rows {
		if err := ctx.Err(); err != nil {
			return rows[:i], err
		}
		r := &rows[i]
		dir, e := storeDirectory(dbPath, root, r.Domain, true)
		if e != nil {
			return rows[:i], e
		}
		if err = requireLocalDir(dir); err != nil {
			return rows[:i], err
		}
		if e = os.MkdirAll(dir, 0700); e != nil {
			return rows[:i], e
		}
		switch r.Domain {
		case "code":
			e = migrateCodeProfile(ctx, dir, target)
		case "findings":
			e = findingRecords.migrate(ctx, dir, target)
		case "survey":
			e = surveyRecords.migrate(ctx, dir, target)
		case "memory":
			e = migrateDomain(ctx, dbPath, r.Domain, target)
		}
		if e != nil {
			return rows[:i], fmt.Errorf("migrate %s after %d completed domains: %w", r.Domain, i, e)
		}
		after, err := planDomain(dir, r.Domain, target)
		if err != nil {
			return rows[:i+1], err
		}
		*r = after
		r.Action = "ready"
	}
	return rows, nil
}

func migrateDomain(ctx context.Context, path, domain, target string) (err error) {
	dir := filepath.Dir(path)
	if _, err = protectSource(path, domain); err != nil {
		return err
	}
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		// Selecting a fresh domain does not create an empty record DB.
		return writeProfile(dir, storageProfile{Version: 1, Domain: domain, Backend: target, Schema: 1})
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() == 0 {
		return fmt.Errorf("invalid source file %s", path)
	}
	// Open existing sources without creating buckets or applying record
	// migrations. An unknown record schema must be opened by a compatible owner.
	db, err := bolt.Open(path, 0600, &bolt.Options{Timeout: 250 * time.Millisecond})
	if err != nil {
		return fmt.Errorf("could not acquire %s storage (stop its owner before migration): %w", domain, err)
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	var version, want uint64
	switch domain {
	case "memory":
		version, err = GetSchemaVersion(db)
		want = SchemaVersion
	case "findings":
		version, err = GetFindingsSchemaVersion(db)
		want = FindingsSchemaVersion
	case "survey":
		version, err = GetSurveySchemaVersion(db)
		want = SurveySchemaVersion
	}
	if err != nil {
		return err
	}
	if version != want {
		return fmt.Errorf("%s schema %d requires a compatible AIDE owner before migration (expected %d)", domain, version, want)
	}
	s, err := searchSource(db, domain)
	if err != nil {
		return err
	}
	if err = db.View(func(tx *bolt.Tx) error {
		if tx.Bucket(s.rows) == nil || tx.Bucket(s.meta) == nil {
			return fmt.Errorf("incomplete %s database", domain)
		}
		return nil
	}); err != nil {
		return err
	}
	p, err := readProfile(dir, domain)
	if err != nil {
		return err
	}
	defer func() {
		if s.idx != nil {
			err = errors.Join(err, s.idx.Close())
		}
	}()
	if p.Backend == target {
		s.backend = target
		s.searchPath = domainPath(dir, domain, target)
		if err = requireLocalDir(s.searchPath); err != nil {
			return err
		}
		if _, e := os.Stat(s.searchPath); e == nil {
			s.idx, err = s.open(s.searchPath, false)
			if err == nil {
				if err := s.verify(ctx, true); err != nil {
					return err
				}
				if target == "indicis" {
					retireLegacySearch(dir, domain)
				}
				return nil
			}
		}
	}
	return s.switchTo(ctx, target)
}
