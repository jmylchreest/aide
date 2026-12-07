package loom

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"github.com/bmatcuk/doublestar/v4"
	"github.com/fsnotify/fsnotify"
	"github.com/jmylchreest/aide/aide/pkg/config"
	"github.com/jmylchreest/aide/aide/pkg/personalcontext"
)

const (
	watchDebounce = 60 * time.Millisecond
	watchDirLimit = 2048
)

type watchedSnapshot struct {
	home   string
	inputs sourceInputs
	cache  snapshotCache
}

var liveSnapshot atomic.Pointer[watchedSnapshot]

// Watch maintains the Loom snapshot for a long-lived AIDE process. A periodic
// reconciliation catches missed events and paths that cannot be watched.
func Watch(ctx context.Context, report func(error)) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	return watchSources(ctx, home, report)
}

func watch(home string) error {
	cache := openCache(home)
	if cache == nil {
		return errors.New("watch requires a private personal context cache directory")
	}
	cache.Close()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	return watchSources(ctx, home, nil)
}

func watchSources(ctx context.Context, home string, report func(error)) error {
	notifier, err := fsnotify.NewWatcher()
	if err != nil {
		return err
	}
	defer notifier.Close()

	reconcile := time.NewTicker(snapshotMaxAge)
	defer reconcile.Stop()
	timer := time.NewTimer(watchDebounce)
	defer timer.Stop()
	var published *watchedSnapshot
	defer func() {
		if published != nil {
			liveSnapshot.CompareAndSwap(published, nil)
		}
	}()

	var plan watchPlan
	refresh := func() bool {
		cfg, inputs := collectSources(home)
		plan = makeWatchPlan(home, cfg, inputs)
		plan.install(notifier)
		response := listContext(inputs)
		hash := personalcontext.HashJSON(inputs)
		if hash != personalcontext.HashJSON(observeSources(home)) {
			// An edit overlapped discovery. Keep the previous complete snapshot
			// and retry after the write has settled.
			return false
		}
		writeCache := inputs.Enabled || published != nil && published.inputs.Enabled
		published = &watchedSnapshot{
			home: home, inputs: inputs, cache: snapshotCache{
				State: "watched", Version: snapshotVersion, InputsHash: hash,
				ReadAt: time.Now(), Response: response,
			},
		}
		liveSnapshot.Store(published)
		if writeCache {
			if cache := openCache(home); cache != nil {
				defer cache.Close()
				published.cache.save(cache)
			}
		}
		return true
	}

	var pending <-chan time.Time
	if refresh() {
		timer.Stop()
	} else {
		pending = timer.C
	}
	schedule := func() {
		timer.Reset(watchDebounce)
		pending = timer.C
	}
	for {
		select {
		case <-ctx.Done():
			return nil
		case event, ok := <-notifier.Events:
			if !ok {
				return nil
			}
			if plan.matches(event) {
				schedule()
			}
		case err, ok := <-notifier.Errors:
			if !ok {
				return nil
			}
			if report != nil {
				report(err)
			}
			schedule()
		case <-reconcile.C:
			if !refresh() {
				schedule()
			}
		case <-pending:
			pending = nil
			if !refresh() {
				schedule()
			}
		}
	}
}

type watchTree struct {
	root    string
	pattern string
}

type watchPlan struct {
	dirs    map[string]bool
	exact   map[string]bool
	visited map[string]bool
	trees   []watchTree
	cache   string
}

func makeWatchPlan(home string, cfg settings, inputs sourceInputs) watchPlan {
	if resolved, err := filepath.EvalSymlinks(home); err == nil {
		home = resolved
	}
	plan := watchPlan{
		dirs: make(map[string]bool), exact: make(map[string]bool), visited: make(map[string]bool),
		cache: filepath.Join(home, snapshotCacheDir),
	}
	plan.addPath(filepath.Join(home, filepath.FromSlash(config.ConfigFileName)))
	if !cfg.Enabled {
		return plan
	}
	for _, id := range cfg.storeIDs() {
		if root, err := cfg.storePath(home, id); err == nil {
			plan.addTree(filepath.Join(root, "decisions"), "**/*.md")
			plan.addTree(filepath.Join(root, "memories"), "**/*.md")
		}
	}
	for _, source := range inputs.Files {
		if source.Glob == "" {
			if path, err := resolveSourceLocation(home, source.Path); err == nil && source.Path != "" {
				plan.addPath(path)
			}
			continue
		}
		if path, err := resolveSourceLocation(home, source.Glob); err == nil {
			root, pattern := doublestar.SplitPattern(filepath.ToSlash(path))
			plan.addTree(filepath.FromSlash(root), pattern)
		}
		for _, file := range source.Matches {
			if file.ResolvedPath != "" && file.ResolvedPath != file.Path {
				plan.addPath(file.ResolvedPath)
			}
		}
	}
	return plan
}

// Watch parents so atomic replacement and missing paths are visible. Track
// link names as well as targets so replacing a dotfile symlink re-arms it.
func (p *watchPlan) addPath(path string) {
	for path = filepath.Clean(path); !p.visited[path] && len(p.dirs) < watchDirLimit; path = filepath.Dir(path) {
		p.visited[path], p.exact[path] = true, true
		parent := filepath.Dir(path)
		if parent == path {
			return
		}
		if resolved, err := filepath.EvalSymlinks(parent); err == nil {
			if st, err := os.Stat(resolved); err == nil && st.IsDir() {
				p.dirs[resolved] = true
				p.exact[filepath.Join(resolved, filepath.Base(path))] = true
			}
		}
		if target, err := os.Readlink(path); err == nil {
			if !filepath.IsAbs(target) {
				target = filepath.Join(parent, target)
			}
			p.addPath(target)
		}
	}
}

func (p *watchPlan) addTree(path, pattern string) {
	p.addPath(path)
	root, err := filepath.EvalSymlinks(path)
	if err != nil || !filepath.IsAbs(root) {
		return
	}
	p.trees = append(p.trees, watchTree{root, pattern})
	_ = filepath.WalkDir(root, func(dir string, entry fs.DirEntry, err error) error {
		if len(p.dirs) >= watchDirLimit {
			return fs.SkipAll
		}
		if err != nil || !entry.IsDir() {
			return nil
		}
		if dir == p.cache {
			return fs.SkipDir
		}
		p.dirs[dir] = true
		if !strings.Contains(pattern, "**") {
			rel, _ := filepath.Rel(root, dir)
			depth := 0
			if rel != "." {
				depth = strings.Count(filepath.ToSlash(rel), "/") + 1
			}
			if depth >= strings.Count(pattern, "/") {
				return fs.SkipDir
			}
		}
		return nil
	})
}

func (p watchPlan) install(notifier *fsnotify.Watcher) {
	active := make(map[string]bool)
	for _, dir := range notifier.WatchList() {
		if p.dirs[dir] {
			active[dir] = true
		} else {
			_ = notifier.Remove(dir)
		}
	}
	for dir := range p.dirs {
		if !active[dir] {
			_ = notifier.Add(dir)
		}
	}
}

func (p watchPlan) matches(event fsnotify.Event) bool {
	name := filepath.Clean(event.Name)
	if rel, err := filepath.Rel(p.cache, name); err == nil && filepath.IsLocal(rel) {
		return false
	}
	if p.exact[name] || p.dirs[name] && event.Op&(fsnotify.Create|fsnotify.Remove|fsnotify.Rename) != 0 {
		return true
	}
	for _, tree := range p.trees {
		rel, err := filepath.Rel(tree.root, name)
		if err != nil || !filepath.IsLocal(rel) {
			continue
		}
		if match, _ := doublestar.Match(tree.pattern, filepath.ToSlash(rel)); match {
			return true
		}
		if event.Has(fsnotify.Create) {
			if st, err := os.Lstat(name); err == nil && st.IsDir() {
				return true
			}
		}
	}
	return false
}
