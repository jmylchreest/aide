package grammar

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/gofrs/flock"

	tree_sitter "github.com/tree-sitter/go-tree-sitter"
)

// DynamicLoader loads tree-sitter grammars from shared libraries at runtime.
// On Unix it uses purego (dlopen); on Windows it uses syscall.LoadDLL.
type DynamicLoader struct {
	mu       sync.RWMutex
	dir      string // Directory containing .so/.dylib/.dll files
	baseURL  string // URL template for downloads
	version  string // Version tag for downloads (e.g. "v0.0.39", "snapshot")
	manifest *manifestStore
	loaded   map[string]*tree_sitter.Language // Cache of loaded languages
	handles  map[string]uintptr               // Open library handles
	// retired holds library handles evicted by a reload (Download) or Remove
	// while a TSLanguage pointer derived from them may still be in use by an
	// in-flight parse. dlclose-ing one of those immediately is a use-after-free
	// (the parser dereferences the unmapped TSLanguage). We defer the close to
	// Close(), which the caller only invokes at shutdown — a teardown barrier
	// where no parses are in flight. Bounded: at most one handle per reload,
	// all reclaimed at Close().
	retired []uintptr
}

// NewDynamicLoader creates a loader for the given grammar directory.
// If dir is empty, it defaults to ".aide/grammars/" relative to cwd.
func NewDynamicLoader(dir string) *DynamicLoader {
	if dir == "" {
		dir = filepath.Join(".aide", "grammars")
	}

	dl := &DynamicLoader{
		dir:      dir,
		baseURL:  DefaultGrammarURL,
		manifest: newManifestStore(dir),
		loaded:   make(map[string]*tree_sitter.Language),
		handles:  make(map[string]uintptr),
	}

	// Load manifest (ignore errors — it might not exist yet)
	_ = dl.manifest.load()

	return dl
}

// Load returns a Language by loading the shared library from disk.
// If the loader has a version set (from the running aide release) and the
// installed grammar's version differs, Load returns GrammarStaleError so the
// caller can re-download. Snapshot versions are not checked for staleness.
func (dl *DynamicLoader) Load(name string) (*tree_sitter.Language, error) {
	dl.mu.RLock()
	if lang, ok := dl.loaded[name]; ok {
		dl.mu.RUnlock()
		return lang, nil
	}
	dl.mu.RUnlock()

	dl.mu.Lock()
	defer dl.mu.Unlock()

	// Double-check after acquiring write lock
	if lang, ok := dl.loaded[name]; ok {
		return lang, nil
	}

	// Check manifest for the grammar
	entry := dl.manifest.get(name)
	if entry == nil {
		return nil, &GrammarNotFoundError{Name: name}
	}

	// Check version staleness: if the loader has a non-snapshot version set
	// and the installed grammar was built for a different version, report it
	// as stale so the CompositeLoader can re-download.
	if dl.version != "" && dl.version != "snapshot" &&
		entry.Version != "" && entry.Version != "snapshot" &&
		entry.Version != dl.version {
		return nil, &GrammarStaleError{
			Name:             name,
			InstalledVersion: entry.Version,
			WantVersion:      dl.version,
		}
	}

	// Load the shared library
	libPath := filepath.Join(dl.dir, entry.File)
	if !dl.hasCompleteLibrary(entry) {
		return nil, fmt.Errorf("missing or incomplete grammar library at %s: %w", libPath, &GrammarNotFoundError{Name: name})
	}

	// openAndLoadLanguage is platform-specific (dynamic_unix.go / dynamic_windows.go).
	lang, handle, err := openAndLoadLanguage(libPath, entry.CSymbol)
	if err != nil {
		return nil, fmt.Errorf("grammar %q: %w", name, err)
	}

	dl.loaded[name] = lang
	dl.handles[name] = handle
	return lang, nil
}

// Download fetches a grammar pack archive (.tar.gz) from GitHub and extracts
// it locally. The archive contains the shared library and a pack.json with
// language metadata. If a grammar is already installed, it is replaced.
// The Pack must have CSymbol set; SourceRepo is informational.
func (dl *DynamicLoader) Download(ctx context.Context, name string, pack *Pack) error {
	_, err := dl.install(ctx, name, pack, true)
	return err
}

// Keep this lock outside the directory that Remove deletes. All loaders sharing
// the cache must lock the same file until the library, metadata and manifest agree.
func (dl *DynamicLoader) lockGrammar(ctx context.Context, name string) (*flock.Flock, error) {
	if !filepath.IsLocal(name) || filepath.Base(name) != name || strings.ContainsAny(name, "/\\") || strings.HasPrefix(name, ".") {
		return nil, fmt.Errorf("invalid grammar name %q", name)
	}
	if err := os.MkdirAll(dl.dir, 0o755); err != nil {
		return nil, err
	}
	lock := flock.New(filepath.Join(dl.dir, ".grammar-"+name+".lock"))
	if _, err := lock.TryLockContext(ctx, 10*time.Millisecond); err != nil {
		return nil, err
	}
	return lock, nil
}

func (dl *DynamicLoader) install(ctx context.Context, name string, pack *Pack, force bool) (bool, error) {
	lock, err := dl.lockGrammar(ctx, name)
	if err != nil {
		if ctx.Err() != nil {
			return false, &DownloadFailedError{Name: name, Err: ctx.Err()}
		}
		// Older read-only caches may lack a lock file but still have a usable grammar.
		if !force && (os.IsPermission(err) || errors.Is(err, syscall.EROFS)) && dl.manifest.load() == nil && dl.isInstalledFresh(name) {
			return false, nil
		}
		return false, err
	}
	defer lock.Close()
	if err := ctx.Err(); err != nil {
		return false, &DownloadFailedError{Name: name, Err: err}
	}
	if !force {
		if err := dl.manifest.load(); err != nil {
			return false, err
		}
		if dl.isInstalledFresh(name) {
			return false, nil
		}
		// The manifest may contain a custom grammar that has no download
		// definition in this process. Only resolve the pack for a cache miss.
		pack = DefaultPackRegistry().Get(name)
		if pack == nil {
			return false, &GrammarNotFoundError{Name: name}
		}
		if !pack.HasParser() {
			return false, &GrammarMetadataOnlyError{Name: name}
		}
	}
	if err := dl.downloadUnderGrammarLock(ctx, name, pack); err != nil {
		return false, err
	}
	return true, nil
}

func (dl *DynamicLoader) downloadUnderGrammarLock(ctx context.Context, name string, pack *Pack) error {
	// Determine version — prefer loader-level version (from aide release),
	// then "snapshot" as a safe fallback.
	version := dl.version
	if version == "" {
		version = "snapshot"
	}

	// Download and extract the archive.
	sha256sum, hasPack, err := downloadAndExtractGrammarPack(ctx, dl.baseURL, name, version, dl.dir)
	if err != nil {
		return &DownloadFailedError{Name: name, Err: err}
	}

	dl.mu.Lock()
	defer dl.mu.Unlock()

	// Evict from in-memory cache so the new library gets loaded fresh.
	// Do NOT close the old handle here: another goroutine may still hold its
	// TSLanguage pointer (e.g. an in-flight parse from the Parser cache), and
	// dlclose-ing it would unmap memory the parser is still reading. Retire it
	// instead — Close() reclaims it at shutdown. Concurrent auto-installs are
	// already serialised by the singleflight in CompositeLoader; this also
	// covers the stale re-download triggered by an aide version bump
	// mid-daemon, which that singleflight does not.
	if handle, ok := dl.handles[name]; ok {
		dl.retired = append(dl.retired, handle)
	}
	delete(dl.loaded, name)
	delete(dl.handles, name)

	// Load pack.json into the PackRegistry if present.
	if hasPack {
		packDir := filepath.Join(dl.dir, name)
		if loadErr := DefaultPackRegistry().LoadFromDir(packDir); loadErr != nil {
			// Non-fatal: pack metadata is supplementary. The grammar binary
			// was extracted successfully so we continue with the install.
			// Callers can detect this via the manifest's HasPack field.
			_ = loadErr
		}
	}

	// Update manifest. NeedsRescan is set true so that a post-install
	// project walk can re-index files matching this grammar. The caller
	// (CompositeLoader.Install) clears it via MarkRescanComplete after
	// the re-scan finishes.
	info, err := os.Stat(filepath.Join(dl.dir, LibraryFilename(name)))
	if err != nil {
		return err
	}
	return dl.manifest.set(name, &ManifestEntry{
		BinarySize:  info.Size(),
		Version:     version,
		File:        LibraryFilename(name),
		SHA256:      sha256sum,
		CSymbol:     pack.CSymbol,
		HasPack:     hasPack,
		InstalledAt: time.Now(),
		NeedsRescan: true,
	}, dl.version)
}

// Older installers recorded the archive checksum even when extraction silently
// stopped at 10 MiB. Refresh those entries once before calling the native loader.
func (dl *DynamicLoader) hasCompleteLibrary(entry *ManifestEntry) bool {
	info, err := os.Stat(filepath.Join(dl.dir, entry.File))
	if err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
		return false
	}
	if entry.BinarySize == 0 {
		return info.Size() != legacyExtractionLimit
	}
	return info.Size() == entry.BinarySize
}

// isInstalledFresh reports whether the grammar is present in the manifest
// and matches the loader's current version (or versioning is disabled /
// snapshot, in which case any installed entry is considered fresh).
// Used by CompositeLoader.Install to short-circuit redundant downloads.
func (dl *DynamicLoader) isInstalledFresh(name string) bool {
	entry := dl.manifest.get(name)
	if entry == nil || !dl.hasCompleteLibrary(entry) {
		return false
	}
	if dl.version == "" || dl.version == "snapshot" {
		return true
	}
	if entry.Version == "" || entry.Version == "snapshot" {
		return true
	}
	return entry.Version == dl.version
}

// Installed returns info about all locally installed dynamic grammars.
func (dl *DynamicLoader) Installed() []GrammarInfo {
	dl.mu.RLock()
	dir := dl.dir
	dl.mu.RUnlock()

	entries := dl.manifest.entries()
	infos := make([]GrammarInfo, 0, len(entries))
	for name, entry := range entries {
		infos = append(infos, GrammarInfo{
			Name:        name,
			Version:     entry.Version,
			BuiltIn:     false,
			Path:        filepath.Join(dir, entry.File),
			InstalledAt: entry.InstalledAt,
		})
	}
	return infos
}

// Close releases all open library handles. It should be called when the
// DynamicLoader is no longer needed (e.g. at application shutdown).
func (dl *DynamicLoader) Close() error {
	dl.mu.Lock()
	defer dl.mu.Unlock()

	var firstErr error
	for name, handle := range dl.handles {
		if err := closeLibrary(handle); err != nil && firstErr == nil {
			firstErr = fmt.Errorf("closing grammar %q: %w", name, err)
		}
	}
	// Reclaim handles retired by mid-life reloads/removes. Safe now: Close is a
	// shutdown barrier, so no parse is still holding their TSLanguage pointers.
	for _, handle := range dl.retired {
		if err := closeLibrary(handle); err != nil && firstErr == nil {
			firstErr = fmt.Errorf("closing retired grammar handle: %w", err)
		}
	}
	dl.loaded = make(map[string]*tree_sitter.Language)
	dl.handles = make(map[string]uintptr)
	dl.retired = nil
	return firstErr
}

// Remove deletes a grammar's shared library, pack data, and manifest entry.
func (dl *DynamicLoader) Remove(name string) error {
	lock, err := dl.lockGrammar(context.Background(), name)
	if err != nil {
		return err
	}
	defer lock.Close()
	dl.mu.Lock()
	defer dl.mu.Unlock()

	// Retire (don't close) the library handle if loaded: an in-flight parse
	// may still hold its TSLanguage pointer even though we're removing the
	// grammar from disk. Close() reclaims it at shutdown.
	if handle, ok := dl.handles[name]; ok {
		dl.retired = append(dl.retired, handle)
	}
	delete(dl.loaded, name)
	delete(dl.handles, name)

	// Remove the grammar subdirectory (contains library + pack.json).
	grammarDir := filepath.Join(dl.dir, name)
	if err := os.RemoveAll(grammarDir); err != nil {
		return err
	}

	// Remove from manifest
	return dl.manifest.remove(name)
}
