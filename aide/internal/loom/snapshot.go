package loom

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/bmatcuk/doublestar/v4"
	"github.com/jmylchreest/aide/aide/pkg/config"
	"github.com/jmylchreest/aide/aide/pkg/memory"
	"github.com/jmylchreest/aide/aide/pkg/personalcontext"
	"golang.org/x/text/collate"
	"golang.org/x/text/language"
)

const (
	snapshotVersion  = 10
	snapshotMaxAge   = 30 * time.Second
	snapshotFile     = "snapshot-v1"
	snapshotCacheDir = ".aide-loom-cache"
)

type sourceInputs struct {
	Enabled         bool
	Teams           []string
	Managed         []observedStore
	Decisions       []observedFile
	DecisionsFailed bool
	Files           []observedSource
	ConfigFailed    bool
	Diagnostics     []string
}

type observedSource struct {
	fileSource
	Matches []observedFile
	Failed  bool
}

type observedFile struct {
	Path         string
	ResolvedPath string
	Relative     string
	Size         int64
	Mode         fs.FileMode
	Modified     int64
	Error        string
}

func (f observedFile) withInfo(info fs.FileInfo, err error) observedFile {
	if err != nil {
		f.Error = err.Error()
	} else {
		f.Size, f.Mode, f.Modified = info.Size(), info.Mode(), info.ModTime().UnixNano()
	}
	return f
}

func observeDecisionSources(root string) sourceInputs {
	files, failed := observeMarkdownDirectory(filepath.Join(root, "decisions"))
	return sourceInputs{Decisions: files, DecisionsFailed: failed}
}

func observeMarkdownDirectory(directory string) ([]observedFile, bool) {
	if err := checkSourcePath(directory); err != nil {
		return nil, !errors.Is(err, fs.ErrNotExist)
	}
	var files []observedFile
	failed := false
	err := filepath.WalkDir(directory, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || (path == directory && !entry.IsDir()) {
			failed = true
			return nil
		}
		if !entry.IsDir() && filepath.Ext(path) == ".md" {
			relative, _ := filepath.Rel(directory, path)
			files = append(files, observedFile{Path: path, Relative: filepath.ToSlash(relative)}.withInfo(entry.Info()))
			if len(files) >= 4096 {
				failed = true
				return fs.SkipAll
			}
		}
		return nil
	})
	return files, failed || err != nil
}

type observedStore struct {
	ID             string
	DecisionInputs sourceInputs
	Memories       []observedFile
	MemoriesFailed bool
}

type settings struct {
	DefaultStore string                   `json:"default_store"`
	Stores       map[string]decisionStore `json:"stores"`
	Enabled      bool                     `json:"enabled"`
	Includes     []fileSource             `json:"includes"`
	Teams        []string                 `json:"teams"`
}

const defaultDecisionStore = "personal"

type decisionStore struct {
	Path string `json:"path"`
}

func (cfg settings) storeIDs() []string {
	ids := []string{defaultDecisionStore}
	for _, id := range slices.Sorted(maps.Keys(cfg.Stores)) {
		if id != defaultDecisionStore {
			ids = append(ids, id)
		}
	}
	return ids
}

func decisionSourceID(id string) string {
	if id == defaultDecisionStore {
		return decisionsID
	}
	return decisionsID + ":" + id
}

func (cfg settings) storePath(home, id string) (string, error) {
	if len(id) > 64 || id == "" || strings.Trim(id, "abcdefghijklmnopqrstuvwxyz0123456789-_") != "" {
		return "", fmt.Errorf("invalid personal store ID %q", id)
	}
	entry, exists := cfg.Stores[id]
	if !exists {
		if id == defaultDecisionStore {
			return filepath.Join(home, ".aide", "personal"), nil
		}
		return "", fmt.Errorf("unknown personal store %q; available stores: %s", id, strings.Join(cfg.storeIDs(), ", "))
	}
	path, err := resolveSourceLocation(home, entry.Path)
	if err != nil {
		return "", fmt.Errorf("personal store %q: %w", id, err)
	}
	return path, nil
}

func loadSettings(home string) (settings, error) {
	// The user config may be managed by a dotfile tool through a symlink.
	var envelope struct {
		Loom settings `json:"loom"`
	}
	path, err := filepath.EvalSymlinks(filepath.Join(home, filepath.FromSlash(config.ConfigFileName)))
	if errors.Is(err, fs.ErrNotExist) {
		return envelope.Loom, nil
	}
	if err != nil {
		return envelope.Loom, err
	}
	data, err := readFile(path)
	if err == nil {
		err = json.Unmarshal(data, &envelope)
		if err == nil && len(envelope.Loom.Stores) > 32 {
			err = errors.New("too many Loom personal stores: Loom supports at most 32 configured personal stores")
		}
	}
	return envelope.Loom, err
}

func observeSources(home string) sourceInputs {
	_, inputs := collectSources(home)
	return inputs
}

func collectSources(home string) (settings, sourceInputs) {
	cfg, err := loadSettings(home)
	if err != nil {
		return settings{}, sourceInputs{ConfigFailed: true, Diagnostics: addDiagnostic(nil, "invalid user Loom config: %v", err)}
	}
	return cfg, observeSettings(home, cfg)
}

func addDiagnostic(entries []string, format string, args ...any) []string {
	if len(entries) < 63 {
		return append(entries, fmt.Sprintf(format, args...))
	}
	if len(entries) == 63 {
		return append(entries, "additional Loom diagnostics omitted")
	}
	return entries
}

func observeSettings(home string, cfg settings) sourceInputs {
	if !cfg.Enabled {
		return sourceInputs{}
	}
	if canonical, err := filepath.EvalSymlinks(home); err == nil {
		home = canonical
	}
	inputs := sourceInputs{Enabled: true, Teams: cfg.Teams}
	counts := map[string]int{"loom-config": 1}
	for _, id := range cfg.storeIDs() {
		counts[decisionSourceID(id)] = 1
		counts[memorySourceID(id)] = 1
		path, err := cfg.storePath(home, id)
		if err != nil {
			inputs.Diagnostics = addDiagnostic(inputs.Diagnostics, "%v", err)
			continue
		}
		memories, failed := observeMarkdownDirectory(filepath.Join(path, "memories"))
		inputs.Managed = append(inputs.Managed, observedStore{ID: id, DecisionInputs: observeDecisionSources(path), Memories: memories, MemoriesFailed: failed})
	}
	for _, source := range cfg.Includes {
		counts[source.ID]++
	}
	if len(cfg.Includes) > 32 {
		inputs.ConfigFailed = true
		inputs.Diagnostics = addDiagnostic(inputs.Diagnostics, "Loom supports at most 32 configured includes")
		return inputs
	}
	reported := make(map[string]bool)
	for _, source := range cfg.Includes {
		if counts[source.ID] > 1 {
			if !reported[source.ID] {
				inputs.Diagnostics = addDiagnostic(inputs.Diagnostics, "Loom source %q ignored: duplicate or reserved ID", source.ID)
				reported[source.ID] = true
			}
			continue
		}
		if source.ID == "" || len(source.ID) > 128 || strings.TrimSpace(source.ID) != source.ID || strings.ContainsAny(source.ID, "\r\n\t") {
			inputs.Diagnostics = addDiagnostic(inputs.Diagnostics, "Loom include ignored: invalid source ID")
			continue
		}
		applied := min(20, max(-20, source.WeightModifier))
		if applied != source.WeightModifier {
			inputs.Diagnostics = addDiagnostic(inputs.Diagnostics, "info: Loom source %q weight_modifier capped from %d to %d", source.ID, source.WeightModifier, applied)
			source.WeightModifier = applied
		}
		observed, err := observeConfiguredSource(home, source)
		if err != nil {
			inputs.Diagnostics = addDiagnostic(inputs.Diagnostics, "Loom source %q: %v", source.ID, err)
		}
		inputs.Files = append(inputs.Files, observed)
	}
	return inputs
}

func observeConfiguredSource(home string, source fileSource) (observedSource, error) {
	observed := observedSource{fileSource: source}
	fail := func(err error) (observedSource, error) {
		observed.Failed = true
		return observed, err
	}
	if err := (memory.DecisionMetadata{Scope: source.Scope, ScopeID: source.ScopeID, Tags: source.Tags}).ValidateMetadata(); err != nil {
		return fail(err)
	}
	if source.Scope != "" && source.Scope != memory.DecisionScopePersonal && source.ScopeID == "" {
		return fail(errors.New("non-personal scope requires scope_id"))
	}
	if source.Provider != "file" || (source.Path == "") == (source.Glob == "") {
		return fail(errors.New("expected the file provider and exactly one of path or glob"))
	}
	switch source.Kind {
	case "", "decision", "guidance", "reference", "memory":
	default:
		return fail(errors.New("unknown kind"))
	}
	if source.Format != "" && source.Format != "claude-rules" {
		return fail(errors.New("unknown file format"))
	}
	if err := source.Context.Validate(""); err != nil {
		return fail(err)
	}
	location := source.Path
	if source.Glob != "" {
		location = source.Glob
	}
	name, err := resolveSourceLocation(home, location)
	if err != nil {
		return fail(err)
	}
	paths := []string{name}
	root := filepath.Dir(name)
	var resolvedRoot string
	if source.Glob != "" {
		base, pattern := doublestar.SplitPattern(filepath.ToSlash(name))
		root = filepath.FromSlash(base)
		resolvedRoot, err = filepath.EvalSymlinks(root)
		if err != nil {
			return fail(err)
		}
		paths = nil
		err = doublestar.GlobWalk(os.DirFS(resolvedRoot), pattern, func(path string, entry fs.DirEntry) error {
			if entry.IsDir() {
				return nil
			}
			if len(paths) == 4096 {
				return errors.New("glob match limit reached")
			}
			paths = append(paths, filepath.Join(root, filepath.FromSlash(path)))
			return nil
		}, doublestar.WithNoFollow(), doublestar.WithFailOnIOErrors())
		if err != nil && len(paths) == 0 {
			return fail(err)
		}
		observed.Failed = err != nil
	}
	relative := func(path string) string {
		rel, _ := filepath.Rel(root, path)
		return filepath.ToSlash(rel)
	}
	order, err := pathOrder(source, relative)
	if err != nil {
		return fail(err)
	}
	sort.SliceStable(paths, func(i, j int) bool { return order(paths[i], paths[j]) })
	for _, path := range paths {
		// DECISIONS.md is the share export's generated documentation.
		if source.Glob != "" && source.Kind == "decision" && filepath.Base(path) == "DECISIONS.md" {
			continue
		}
		file := observedFile{Path: path, Relative: relative(path)}
		observed.Matches = append(observed.Matches, observeConfiguredFile(file, resolvedRoot))
	}
	if observed.Failed {
		return observed, errors.New("glob scan incomplete")
	}
	if len(observed.Matches) == 0 {
		return observed, errors.New("no files matched")
	}
	return observed, nil
}

func observeConfiguredFile(file observedFile, resolvedRoot string) observedFile {
	resolved, err := filepath.EvalSymlinks(file.Path)
	if err != nil {
		return file.withInfo(nil, err)
	}
	if resolvedRoot != "" {
		rel, err := filepath.Rel(resolvedRoot, resolved)
		if err != nil || !filepath.IsLocal(rel) {
			return file.withInfo(nil, errors.New("symlink target is outside the glob root; use an explicit path include"))
		}
	}
	file.ResolvedPath = resolved
	return file.withInfo(os.Lstat(resolved))
}

// Treat the home shorthand as a relative path after checking the original
// components. Cleaning first would erase an explicit parent traversal.
func resolveSourceLocation(home, location string) (string, error) {
	location = filepath.ToSlash(location)
	if strings.ContainsRune(location, 0) {
		return "", errors.New("source location contains a NUL byte")
	}
	name, homeRelative := strings.CutPrefix(location, "~/")
	if homeRelative && name == "" {
		name = "."
	}
	if filepath.Separator == '\\' && (strings.HasPrefix(name, "//?/") || strings.HasPrefix(name, "//./")) {
		return "", errors.New("device paths on Windows are not supported")
	}
	for _, part := range strings.Split(name, "/") {
		if part == ".." {
			return "", errors.New("source location cannot contain a parent directory (..)")
		}
		if filepath.Separator == '\\' && part != "." && strings.TrimRight(part, ". ") != part {
			return "", errors.New("source location components on Windows cannot end in a dot or space")
		}
	}
	path := filepath.FromSlash(name)
	if !homeRelative && filepath.IsAbs(path) {
		return filepath.Clean(path), nil
	}
	if !filepath.IsLocal(path) {
		return "", errors.New("expected a home-relative location or an explicit absolute path")
	}
	return filepath.Join(home, path), nil
}

func checkSourcePath(path string) error {
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return fs.ErrNotExist
		}
		return errors.New("cannot resolve path")
	}
	if filepath.Clean(resolved) != filepath.Clean(path) {
		return errors.New("symbolic links are not followed")
	}
	return nil
}

func pathOrder(source fileSource, relative func(string) string) (func(string, string) bool, error) {
	var compare func(string, string) int
	switch source.Sort {
	case "", "path-asc", "path-desc":
	case "locale-asc", "locale-desc":
		locale := source.Locale
		if locale == "" || locale == "process" {
			for _, key := range []string{"LC_ALL", "LC_COLLATE", "LANG"} {
				if locale = os.Getenv(key); locale != "" {
					break
				}
			}
		}
		locale, _, _ = strings.Cut(locale, ".")
		locale, _, _ = strings.Cut(locale, "@")
		if locale != "" && locale != "C" && locale != "POSIX" {
			tag, err := language.Parse(strings.ReplaceAll(locale, "_", "-"))
			if err != nil {
				return nil, errors.New("invalid collation locale")
			}
			compare = collate.New(tag).CompareString
		}
	default:
		return nil, errors.New("unknown source sort order")
	}
	return func(a, b string) bool {
		a, b = relative(a), relative(b)
		if strings.HasSuffix(source.Sort, "-desc") {
			a, b = b, a
		}
		if compare != nil {
			if n := compare(a, b); n != 0 {
				return n < 0
			}
		}
		return a < b
	}, nil
}

type snapshotCache struct {
	State      string `json:"-"`
	Version    int
	InputsHash string
	ReadAt     time.Time
	Response   personalcontext.ListResponse
}

func (cache *snapshotCache) refresh(home string) personalcontext.ListResponse {
	return cache.refreshInputs(home, observeSources(home))
}

func (cache *snapshotCache) refreshInputs(home string, inputs sourceInputs) personalcontext.ListResponse {
	dir := openCache(home)
	if dir != nil {
		defer dir.Close()
		if cache.Version == 0 {
			cache.load(dir)
		}
	}

	hash := personalcontext.HashJSON(inputs)
	age := time.Since(cache.ReadAt)
	if cache.Version == snapshotVersion && cache.InputsHash == hash && age >= 0 && age < snapshotMaxAge {
		cache.State = "hit"
		return cache.Response
	}

	response := listContext(inputs)
	if personalcontext.HashJSON(observeSources(home)) != hash {
		// Let the next lookup retry publication. The captured records and
		// their team settings must come from the same read.
		return response
	}
	*cache = snapshotCache{Version: snapshotVersion, State: "miss", InputsHash: hash, ReadAt: time.Now(), Response: response}
	if dir != nil {
		cache.save(dir)
	}
	return response
}

func (cache *snapshotCache) load(dir *os.Root) {
	data, err := personalcontext.ReadCache(dir, snapshotFile)
	if err != nil {
		return
	}
	var saved snapshotCache
	if json.Unmarshal(data, &saved) == nil && saved.Version == snapshotVersion &&
		saved.Response.Version == personalcontext.ListVersion && saved.Response.Hash != "" &&
		saved.Response.Records != nil && saved.Response.Sources != nil {
		*cache = saved
	}
}

func (cache *snapshotCache) save(dir *os.Root) {
	data, err := json.Marshal(cache)
	if err != nil {
		return
	}
	personalcontext.WriteCache(dir, snapshotFile, data)
}

func openCache(home string) *os.Root {
	return personalcontext.OpenCache(home, snapshotCacheDir)
}
