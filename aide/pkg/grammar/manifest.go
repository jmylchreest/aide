package grammar

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/rogpeppe/go-internal/lockedfile"
)

// Manifest tracks installed dynamic grammars in the grammar cache directory.
type Manifest struct {
	AideVersion string                    `json:"aide_version"`
	AbiVersion  uint32                    `json:"abi_version"`
	Grammars    map[string]*ManifestEntry `json:"grammars"`
}

// ManifestEntry describes a single installed dynamic grammar.
type ManifestEntry struct {
	BinarySize  int64     `json:"binary_size,omitempty"`
	Version     string    `json:"version"`
	File        string    `json:"file"`
	SHA256      string    `json:"sha256"`
	CSymbol     string    `json:"c_symbol"`
	HasPack     bool      `json:"has_pack,omitempty"`
	InstalledAt time.Time `json:"installed_at"`
	NeedsRescan bool      `json:"needs_rescan,omitempty"` // True while post-install project re-scan is pending
}

// manifestStore handles reading/writing the manifest.json file.
type manifestStore struct {
	mu   sync.RWMutex
	dir  string
	data *Manifest
}

func newManifestStore(dir string) *manifestStore {
	return &manifestStore{
		dir: dir,
		data: &Manifest{
			Grammars: make(map[string]*ManifestEntry),
		},
	}
}

// manifestPath returns the full path to manifest.json.
func (ms *manifestStore) manifestPath() string {
	return filepath.Join(ms.dir, "manifest.json")
}

// load reads the manifest from disk. If it doesn't exist, returns an empty manifest.
func (ms *manifestStore) load() error {
	ms.mu.Lock()
	defer ms.mu.Unlock()

	m, err := ms.read()
	if err == nil {
		ms.data = m
	}
	return err
}

func (ms *manifestStore) read() (*Manifest, error) {
	m := &Manifest{Grammars: make(map[string]*ManifestEntry)}
	data, err := os.ReadFile(ms.manifestPath())
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	if err == nil {
		if err := json.Unmarshal(data, m); err != nil {
			return nil, err
		}
		if m.Grammars == nil {
			m.Grammars = make(map[string]*ManifestEntry)
		}
	}
	return m, nil
}

// Checkouts and standalone commands can share a grammar directory. Lock a
// separate file so replacing manifest.json leaves the lock identity intact.
func (ms *manifestStore) update(change func(*Manifest)) error {
	ms.mu.Lock()
	defer ms.mu.Unlock()
	if err := os.MkdirAll(ms.dir, 0o755); err != nil {
		return err
	}
	path := ms.manifestPath()
	unlock, err := lockedfile.MutexAt(path + ".lock").Lock()
	if err != nil {
		return err
	}
	defer unlock()
	m, err := ms.read()
	if err != nil {
		return err
	}
	change(m)
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	ms.data = m
	return nil
}

// get returns the manifest entry for a grammar, or nil if not installed.
func (ms *manifestStore) get(name string) *ManifestEntry {
	ms.mu.RLock()
	defer ms.mu.RUnlock()
	return ms.data.Grammars[name]
}

// set adds or updates a grammar entry in the manifest.
func (ms *manifestStore) set(name string, entry *ManifestEntry, aideVersion string) error {
	return ms.update(func(m *Manifest) {
		m.Grammars[name] = entry
		if aideVersion != "" {
			m.AideVersion = aideVersion
		}
	})
}

func (ms *manifestStore) remove(name string) error {
	return ms.update(func(m *Manifest) { delete(m.Grammars, name) })
}

func (ms *manifestStore) markRescanComplete(name string) error {
	return ms.update(func(m *Manifest) {
		if entry := m.Grammars[name]; entry != nil {
			entry.NeedsRescan = false
		}
	})
}

// entries returns all manifest entries. Returns a copy of the map with
// copied entry values to prevent callers from mutating internal state.
func (ms *manifestStore) entries() map[string]*ManifestEntry {
	ms.mu.RLock()
	defer ms.mu.RUnlock()
	result := make(map[string]*ManifestEntry, len(ms.data.Grammars))
	for k, v := range ms.data.Grammars {
		entry := *v // shallow copy of ManifestEntry (all fields are value types)
		result[k] = &entry
	}
	return result
}
