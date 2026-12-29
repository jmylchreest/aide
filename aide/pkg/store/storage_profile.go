package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
)

// StorageDisplayName preserves the original JSON and RPC keys for clients
// while identifying the active engine in human-readable status views.
func StorageDisplayName(key, path string) string {
	switch filepath.Base(path) {
	case "search.indicis-v1", "search.indicis-v2":
		domain, _, ok := strings.Cut(key, ".")
		if ok {
			return domain + ".indicis"
		}
	}
	return key
}

// Paths are derived from verified enum values. A profile can never name
// an arbitrary destination for a rebuild or cleanup.
type storageProfile struct {
	Version         int    `json:"version"`
	Domain          string `json:"domain"`
	Backend         string `json:"backend"`
	Schema          int    `json:"schema"`
	Previous        string `json:"previous,omitempty"`
	PreviousCompact bool   `json:"previous_compact,omitempty"`
	Compact         bool   `json:"compact,omitempty"`
}

func profileFile(dir, domain string) string { return filepath.Join(dir, domain+".storage.json") }

func readProfile(dir, domain string) (storageProfile, error) {
	var p storageProfile
	data, err := os.ReadFile(profileFile(dir, domain))
	if os.IsNotExist(err) {
		return p, nil
	}
	if err != nil {
		return p, err
	}
	if err = json.Unmarshal(data, &p); err != nil {
		return p, fmt.Errorf("invalid %s storage profile: %w", domain, err)
	}
	validBackend := p.Backend == "bleve" || p.Backend == "indicis" || domain == "code" && p.Backend == boltIndicis
	invalidOptions := domain != "code" && (p.Compact || p.Previous != "" || p.PreviousCompact)
	validSchema := p.Schema == 1 || (domain == "survey" && p.Backend == "indicis" && p.Schema == surveyPrimarySchema)
	if p.Domain != domain || p.Version != 1 || !validSchema || !validBackend || invalidOptions {
		return p, fmt.Errorf("unsupported %s storage profile, use a compatible AIDE binary", domain)
	}
	return p, nil
}

func writeProfile(dir string, p storageProfile) error {
	data, err := json.Marshal(p)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".storage-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(append(data, '\n')); err == nil {
		err = f.Sync()
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	if err = os.Rename(f.Name(), profileFile(dir, p.Domain)); err != nil {
		return err
	}
	// Once the profile is visible, rolling back the directory would point
	// readers at the wrong generation, even if a durability barrier failed.
	if err = syncStorageDir(dir); err != nil {
		log.Printf("store: sync published %s profile: %v", p.Domain, err)
	}
	return nil
}

func syncStorageDir(dir string) error {
	if runtime.GOOS == "windows" {
		return nil
	}
	f, err := os.Open(dir)
	if err != nil {
		return err
	}
	return errors.Join(f.Sync(), f.Close())
}

// Existing survey profiles used Indicis only for search. A separate
// collection lets the old owner keep its digest index until every record
// has been compared with the candidate and the new profile is durable.
const surveyPrimarySchema = 2

func (p storageProfile) surveySearchOnly() bool {
	return p.Domain == "survey" && p.Backend == "indicis" && p.Schema == 1
}

func selectedDomainPath(dir, domain string, p storageProfile) string {
	if p.surveySearchOnly() {
		return filepath.Join(dir, "search.indicis-v1")
	}
	return domainPath(dir, domain, p.Backend)
}

func domainPath(dir, domain, backend string) string {
	if domain == "survey" && backend == "indicis" {
		return filepath.Join(dir, "search.indicis-v2")
	}
	if backend == "indicis" {
		return filepath.Join(dir, "search.indicis-v1")
	}
	if domain == "findings" {
		legacy := filepath.Join(dir, "findings.idx")
		if _, err := os.Stat(legacy); err == nil {
			return legacy
		}
	}
	return filepath.Join(dir, "search.bleve")
}

// DomainSearchPath reports the durable selection without opening a store
// or triggering automatic migration during status collection.
func DomainSearchPath(dir, domain string) string {
	p, err := readProfile(dir, domain)
	if err != nil {
		return ""
	}
	return selectedDomainPath(dir, domain, p)
}

func requireLocalDir(path string) error {
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("refusing to replace non-directory or link %s", path)
	}
	return nil
}

// Move an already verified tree into place only within its own filesystem.
// Keep displaced data outside the disposable staging directory. The first
// migration never touches the other backend's directory.
func installDerived(path, dest string, publish func() error) error {
	if err := requireLocalDir(dest); err != nil {
		return err
	}
	var prior string
	if _, err := os.Lstat(dest); err == nil {
		backup, e := os.MkdirTemp(filepath.Dir(dest), ".aide-retired-")
		if e != nil {
			return e
		}
		prior = filepath.Join(backup, filepath.Base(dest))
		if e = os.Rename(dest, prior); e != nil {
			_ = os.Remove(backup)
			return e
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	restore := func(err error) error {
		if prior != "" {
			if e := os.Rename(prior, dest); e != nil {
				return errors.Join(err, e)
			}
			_ = os.Remove(filepath.Dir(prior))
		}
		return err
	}
	if err := os.Rename(path, dest); err != nil {
		return restore(err)
	}
	err := syncStorageDir(filepath.Dir(dest))
	if err == nil {
		err = publish()
	}
	if err != nil {
		if e := os.Rename(dest, path); e != nil {
			return errors.Join(err, e)
		}
		return restore(err)
	}
	if prior != "" && managedDerived(prior) {
		if err = os.RemoveAll(prior); err != nil {
			log.Printf("store: cannot retire old search %s: %v", prior, err)
		} else {
			_ = os.Remove(filepath.Dir(prior))
		}
	}
	return nil
}

const derivedMarker = ".aide-search-v1"

var searchPart = regexp.MustCompile("^(commit-[0-9]+|(dir|range|block|post)-[a-f0-9]{64})$")
var blevePart = regexp.MustCompile("^[a-f0-9]+[.]zap$")

// Repeated repairs must not retain copies of cleared search documents.
// Reclaim only trees marked by this writer with a known, derived layout.
// User records (including primary findings), links and unrecognized files
// always stay outside this cleanup.
func managedDerived(dir string) bool {
	base := filepath.Base(dir)
	marker := filepath.Join(dir, derivedMarker)
	if info, err := os.Lstat(marker); err != nil || !info.Mode().IsRegular() {
		return false
	}
	raw, err := os.ReadFile(marker)
	if err != nil {
		return false
	}
	domain, name, ok := strings.Cut(string(raw), "\n")
	if !ok || name != base || (domain != "memory" && domain != "findings" && domain != "survey") {
		return false
	}
	native := base == "search.indicis-v1" && domain != "findings"
	if !native && base != "search.bleve" && base != "findings.idx" {
		return false
	}
	return knownSearchLayout(dir, native)
}

func knownSearchLayout(dir string, native bool) bool {
	if err := requireLocalDir(dir); err != nil {
		return false
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, e := range entries {
		n := e.Name()
		if e.IsDir() {
			if native && n != "leases" || !native && n != "store" {
				return false
			}
			parts, err := os.ReadDir(filepath.Join(dir, n))
			if err != nil {
				return false
			}
			for _, part := range parts {
				if native || !part.Type().IsRegular() || part.Name() != "root.bolt" && !blevePart.MatchString(part.Name()) {
					return false
				}
			}
			continue
		}
		if !e.Type().IsRegular() {
			return false
		}
		if n == derivedMarker {
			continue
		}
		if native {
			if n != ".indicis-lock" && n != "string-columns-v1" && !searchPart.MatchString(n) {
				return false
			}
		} else if n != "index_meta.json" {
			return false
		}
	}
	return true
}
