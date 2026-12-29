// Package watcher provides file system watching for aide projects.
package watcher

import (
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"

	"github.com/jmylchreest/aide/aide/pkg/aideignore"
)

var watchLog = log.New(os.Stderr, "[aide:watcher] ", log.Ltime)

const DefaultDebounceDelay = 30 * time.Second

type Config struct {
	Paths []string
	// ProjectRoot is the absolute path the ignore matcher resolves against.
	// Defaults to the first entry in Paths, then to the working directory.
	ProjectRoot   string
	DebounceDelay time.Duration
	FileFilter    func(path string) bool
	// Ignore decides which directories and files are watched. Defaults to
	// the built-in patterns. Must be the same matcher the indexer and the
	// analysers use, or incremental and full-scan results diverge.
	Ignore *aideignore.Matcher
	// ReloadIgnore follows project ignore files in long-running AIDE sessions.
	ReloadIgnore bool
}

type FileChangeHandler interface {
	OnChanges(files map[string]fsnotify.Op)
}

type FileChangeHandlerFunc func(files map[string]fsnotify.Op)

func (f FileChangeHandlerFunc) OnChanges(files map[string]fsnotify.Op) {
	f(files)
}

type Watcher struct {
	fsnotify    *fsnotify.Watcher
	flushMu     sync.Mutex        // deliver batches in order while continuing to drain events
	aliases     map[string]string // symlink -> target, protected by mu
	config      Config
	projectRoot string
	stop        chan struct{}
	stopOnce    sync.Once
	wg          sync.WaitGroup
	startTime   time.Time

	mu           sync.Mutex
	handlers     []FileChangeHandler
	pending      map[string]fsnotify.Op
	debounceOnce sync.Once
	watchPaths   []string
}

// isTransientName matches editor scratch files. Dotfiles such as .env are
// meaningful inputs; the ignore matcher decides whether to admit them.
func isTransientName(name string) bool {
	return strings.HasSuffix(name, "~") ||
		strings.HasSuffix(name, ".swp") ||
		strings.HasSuffix(name, ".tmp")
}

// rel returns path relative to the project root, the form the ignore matcher
// expects. Paths outside the root are returned unchanged.
func (w *Watcher) rel(path string) string {
	r, err := filepath.Rel(w.projectRoot, path)
	if err != nil {
		return path
	}
	return r
}

// shouldSkipDir reports whether a directory and its contents go unwatched.
func (w *Watcher) shouldSkipDir(path string) bool {
	r := w.rel(path)
	if r == "." || r == "" {
		return false
	}
	return w.config.Ignore.ShouldIgnoreDir(r)
}

// shouldWatchFile applies every filter a file must pass to reach a handler.
// Both the event path and the backfill walk use it.
func (w *Watcher) shouldWatchFile(path string) bool {
	if isTransientName(filepath.Base(path)) {
		return false
	}
	if w.config.FileFilter != nil && !w.config.FileFilter(path) {
		return false
	}
	m := w.config.Ignore
	rel := w.rel(path)
	return !m.ShouldIgnoreFile(rel) && !m.PrunedParent(rel)
}

func New(config Config, handlers ...FileChangeHandler) (*Watcher, error) {
	// Keep draining the OS queue while path filtering and tree registration
	// catch up with checkout bursts. One file can produce several events.
	// This is channel capacity, not a limit on the debounced change set.
	fsWatcher, err := fsnotify.NewBufferedWatcher(1 << 16)
	if err != nil {
		return nil, err
	}

	if config.DebounceDelay == 0 {
		config.DebounceDelay = DefaultDebounceDelay
	}
	if config.Ignore == nil {
		config.Ignore = aideignore.NewFromDefaults()
	}

	root := config.ProjectRoot
	if root == "" && len(config.Paths) > 0 {
		root = config.Paths[0]
	}
	root, err = filepath.Abs(root)
	if err != nil {
		fsWatcher.Close()
		return nil, fmt.Errorf("resolve watcher root: %w", err)
	}

	return &Watcher{
		aliases:     make(map[string]string),
		fsnotify:    fsWatcher,
		config:      config,
		projectRoot: root,
		handlers:    handlers,
		stop:        make(chan struct{}),
		pending:     make(map[string]fsnotify.Op),
	}, nil
}

func (w *Watcher) AddHandler(h FileChangeHandler) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.handlers = append(w.handlers, h)
}

func (w *Watcher) Start() error {
	paths := w.config.Paths
	if len(paths) == 0 {
		cwd, err := os.Getwd()
		if err != nil {
			return err
		}
		paths = []string{cwd}
	}
	paths = distinctRoots(paths)

	w.watchPaths = paths

	for _, root := range paths {
		// No backfill: reconciling the existing tree is Indexer.Reconcile's
		// job, and queueing it here would re-analyse the project on every start.
		w.addTree(root, false)
	}

	w.startTime = time.Now()
	w.wg.Add(1)
	go w.processEvents()

	watchLog.Printf("watching %d directories in %v (debounce: %v)", len(w.fsnotify.WatchList()), paths, w.config.DebounceDelay)
	return nil
}

// Overlapping roots need one traversal and one registration per directory.
func distinctRoots(paths []string) []string {
	clean := make([]string, 0, len(paths))
	for _, path := range paths {
		if abs, err := filepath.Abs(path); err == nil {
			clean = append(clean, filepath.Clean(abs))
		}
	}
	sort.Slice(clean, func(i, j int) bool {
		if len(clean[i]) != len(clean[j]) {
			return len(clean[i]) < len(clean[j])
		}
		return clean[i] < clean[j]
	})
	var roots []string
	for _, path := range clean {
		covered := false
		for _, root := range roots {
			rel, err := filepath.Rel(root, path)
			if err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel) {
				covered = true
				break
			}
		}
		if !covered {
			roots = append(roots, path)
		}
	}
	return roots
}

// addTree watches dir and every non-ignored directory beneath it, recursing
// because `mkdir -p a/b/c` reports only "a".
//
// When backfill is true it also queues the files already present. Nothing
// else ever sees them: a directory has no watch until it is registered, so
// anything written before that — a file created right after mkdir, or the
// contents of a directory renamed into place — emits no event at all.
func (w *Watcher) addTree(dir string, backfill bool) {
	// WalkDir calls us before reading a directory's entries. Registering its
	// watch first closes the gap where a new file could escape both backfill
	// and filesystem events (Walk reads entries before calling its callback).
	_ = filepath.WalkDir(dir, func(path string, info fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if info.IsDir() {
			// The caller vetted dir; skipping it here would make an
			// explicitly configured watch path unwatchable.
			if path != dir && w.shouldSkipDir(path) {
				return filepath.SkipDir
			}
			if err := w.fsnotify.Add(path); err != nil {
				watchLog.Printf("failed to watch %s: %v", path, err)
			}
			return nil
		}
		if info.Type()&os.ModeSymlink != 0 && w.shouldWatchFile(path) {
			w.recordAlias(path)
		}
		rule := w.config.ReloadIgnore && aideignore.IsIgnoreFile(path)
		if !backfill || (!rule && !w.shouldWatchFile(path)) {
			return nil
		}
		w.queueChange(path, fsnotify.Create)
		return nil
	})
}

func (w *Watcher) Stop() error {
	w.stopOnce.Do(func() { close(w.stop) })
	w.wg.Wait()
	return w.fsnotify.Close()
}

// Close releases all resources. It is safe to call Close without ever
// calling Start — the underlying fsnotify watcher is always closed.
// Close is equivalent to Stop but provided for symmetry with New.
func (w *Watcher) Close() error {
	return w.Stop()
}

func (w *Watcher) Stats() WatcherStats {
	w.mu.Lock()
	pending := len(w.pending)
	w.mu.Unlock()

	return WatcherStats{
		Enabled:      true,
		Paths:        w.watchPaths,
		DirsWatched:  len(w.fsnotify.WatchList()),
		Debounce:     w.config.DebounceDelay,
		PendingFiles: pending,
		Uptime:       time.Since(w.startTime),
	}
}

type WatcherStats struct {
	Enabled      bool
	Paths        []string
	DirsWatched  int
	Debounce     time.Duration
	PendingFiles int
	Uptime       time.Duration
}

func (w *Watcher) processEvents() {
	defer w.wg.Done()

	for {
		select {
		case <-w.stop:
			return

		case event, ok := <-w.fsnotify.Events:
			if !ok {
				return
			}

			if event.Op&fsnotify.Create != 0 {
				info, err := os.Lstat(event.Name)
				if err == nil && info.IsDir() {
					if !w.shouldSkipDir(event.Name) {
						watchLog.Printf("watching new directory: %s", event.Name)
						w.addTree(event.Name, true)
					}
					continue
				}
				if err == nil && info.Mode()&os.ModeSymlink != 0 {
					w.recordAlias(event.Name)
				} else {
					w.forgetAlias(event.Name)
				}
			} else if event.Op&(fsnotify.Rename|fsnotify.Remove) != 0 {
				w.forgetAlias(event.Name)
			}

			if w.config.ReloadIgnore && aideignore.IsIgnoreFile(event.Name) && event.Op&(fsnotify.Write|fsnotify.Create|fsnotify.Rename|fsnotify.Remove) != 0 {
				w.queueChange(event.Name, event.Op)
				continue
			}
			if !w.shouldWatchFile(event.Name) {
				continue
			}

			if event.Op&(fsnotify.Write|fsnotify.Create|fsnotify.Rename|fsnotify.Remove) != 0 {
				w.queueChange(event.Name, event.Op)
			}

		case err, ok := <-w.fsnotify.Errors:
			if !ok {
				return
			}
			watchLog.Printf("error: %v", err)
		}
	}
}

func (w *Watcher) queueChange(path string, op fsnotify.Op) {
	w.mu.Lock()
	// Union, not assignment: a write then a delete in one window is a delete.
	w.pending[path] |= op
	w.debounceOnce.Do(func() {
		w.wg.Add(1)
		go func() {
			defer w.wg.Done()
			select {
			case <-time.After(w.config.DebounceDelay):
				w.flushPending()
			case <-w.stop:
				return
			}
		}()
	})
	w.mu.Unlock()
}

func (w *Watcher) flushPending() {
	w.flushMu.Lock()
	defer w.flushMu.Unlock()
	w.mu.Lock()
	pending := w.pending
	w.pending = make(map[string]fsnotify.Op)
	w.debounceOnce = sync.Once{}
	// Copy handlers under lock to avoid racing with AddHandler.
	handlers := make([]FileChangeHandler, len(w.handlers))
	copy(handlers, w.handlers)
	w.mu.Unlock()

	if len(pending) == 0 {
		return
	}

	if w.config.ReloadIgnore {
		for p := range pending {
			if aideignore.IsIgnoreFile(p) {
				if err := w.config.Ignore.Reload(w.projectRoot); err != nil {
					watchLog.Printf("reload ignore rules: %v", err)
					// Retry this set with the next event, including a corrected rule file.
					w.mu.Lock()
					for path, op := range pending {
						w.pending[path] |= op
					}
					w.mu.Unlock()
					return
				}
				// Register watches in directories that have just become visible.
				for _, root := range w.watchPaths {
					w.addTree(root, false)
				}
				break
			}
		}
	}
	w.includeAliases(pending)
	normaliseRemovals(pending)

	watchLog.Printf("processing %d file changes", len(pending))

	for _, h := range handlers {
		func() {
			defer func() {
				if r := recover(); r != nil {
					watchLog.Printf("handler panicked: %v", r)
				}
			}()
			h.OnChanges(pending)
		}()
	}
}

// normaliseRemovals marks any renamed-or-removed path that is gone from disk
// as a removal. fsnotify reports a rename as RENAME on the source path, and
// backends disagree on which op a delete produces; without this a handler
// re-indexes a file that no longer exists and keeps its stale rows forever.
func normaliseRemovals(pending map[string]fsnotify.Op) {
	for path, op := range pending {
		if op&(fsnotify.Rename|fsnotify.Remove) == 0 {
			continue
		}
		if _, err := os.Lstat(path); os.IsNotExist(err) {
			pending[path] = op | fsnotify.Remove
		} else if err == nil {
			// A checkout or atomic save can recreate the path within the window.
			pending[path] = op&^(fsnotify.Remove|fsnotify.Rename) | fsnotify.Write
		}
	}
}

func IsRemove(op fsnotify.Op) bool {
	return op&fsnotify.Remove != 0
}

func (w *Watcher) forgetAlias(path string) {
	w.mu.Lock()
	delete(w.aliases, path)
	w.mu.Unlock()
}

// A target can itself be a link. Follow the reverse edges once, using the
// pending set to terminate even on cycles. Directory symlinks are never walked.
func (w *Watcher) includeAliases(pending map[string]fsnotify.Op) {
	w.mu.Lock()
	links := make(map[string][]string, len(w.aliases))
	var queue []string
	for link, target := range w.aliases {
		if _, changed := pending[target]; changed {
			queue = append(queue, link)
		} else {
			links[target] = append(links[target], link)
		}
	}
	w.mu.Unlock()
	for len(queue) > 0 {
		link := queue[0]
		queue = queue[1:]
		if _, seen := pending[link]; seen || !w.shouldWatchFile(link) {
			continue
		}
		pending[link] = fsnotify.Write
		queue = append(queue, links[link]...)
	}
}

func (w *Watcher) recordAlias(path string) {
	target, err := os.Readlink(path)
	w.mu.Lock()
	defer w.mu.Unlock()
	if err != nil {
		delete(w.aliases, path)
		return
	}
	if !filepath.IsAbs(target) {
		target = filepath.Join(filepath.Dir(path), target)
	}
	w.aliases[path] = filepath.Clean(target)
}
