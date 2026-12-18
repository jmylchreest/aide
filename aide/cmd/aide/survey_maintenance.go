package main

import (
	"context"
	"path/filepath"
	"time"

	"github.com/fsnotify/fsnotify"
	"github.com/jmylchreest/aide/aide/pkg/grammar"

	"github.com/jmylchreest/aide/aide/pkg/store"
	"github.com/jmylchreest/aide/aide/pkg/survey"
	"github.com/jmylchreest/aide/aide/pkg/surveyrun"
)

// Share a single background slot across checkouts. Never queue behind a scan
// while incremental entrypoint work or a shutdown could be waiting.
var backgroundSurvey = make(chan struct{}, 1)

type surveyMaintenance struct {
	store     store.SurveyStore
	findings  store.FindingsStore
	lastSweep time.Time
	lastCheck time.Time
	head      string
	completed map[string]time.Time
	retry     map[string]time.Time
}

func (q *surveyRefresh) maintain(ctx context.Context, now time.Time) {
	m := q.maintenance
	if m == nil || ctx.Err() != nil {
		return
	}
	q.mu.Lock()
	edited, structure, busy := q.lastEdit, q.lastStructure, len(q.pending) > 0
	q.mu.Unlock()
	if busy || now.Sub(edited) < 5*time.Second || now.Sub(structure) < 5*time.Second {
		return
	}
	select {
	case backgroundSurvey <- struct{}{}:
		defer func() { <-backgroundSurvey }()
	default:
		return
	}
	if now.Sub(m.lastSweep) >= time.Hour {
		if fs, ok := m.findings.(*store.FindingsStoreImpl); ok {
			n, err := fs.PruneObsolete(q.root)
			if err != nil {
				mcpLog.Printf("findings housekeeping: %v", err)
			} else if n > 0 {
				mcpLog.Printf("removed %d obsolete findings", n)
			}
		}
		m.lastSweep = now
	}
	if now.Sub(m.lastCheck) >= time.Minute {
		if head := survey.HeadCommit(q.root); head != m.head {
			m.head = head
			m.completed = nil
		}
		m.lastCheck = now
	}
	if m.completed == nil {
		m.completed = make(map[string]time.Time)
		m.retry = make(map[string]time.Time)
	}
	// On first open include uncommitted changes, even when HEAD is unchanged.
	// A periodic topology pass also catches manifests outside the code index.
	for _, name := range []string{survey.AnalyzerTopology, survey.AnalyzerModules} {
		last := m.completed[name]
		changed := edited
		if name == survey.AnalyzerTopology {
			changed = structure
		}
		due := last.IsZero() || (changed.After(last) && now.Sub(last) >= time.Minute) || (name == survey.AnalyzerTopology && now.Sub(last) >= time.Hour)
		if !due || now.Before(m.retry[name]) {
			continue
		}
		if ctx.Err() != nil {
			return
		}
		result := surveyrun.Run(q.root, []string{name}, m.store, q.code)[0]
		if result.Err != "" {
			m.retry[name] = now.Add(5 * time.Minute)
			mcpLog.Printf("background survey %s: %s", name, result.Err)
		} else {
			m.completed[name] = now
			mcpLog.Printf("background survey %s: %s", name, result.Summary)
		}
		return
	}
}

// Manifests can change without producing a code-index event. Use the same
// grammar registry as RunTopology and leave all scanning to the quiet worker.
func (s *MCPServer) noteSurveyChanges(files map[string]fsnotify.Op) {
	s.unifiedWatcherMu.Lock()
	q := s.surveyWorker
	s.unifiedWatcherMu.Unlock()
	if q == nil {
		return
	}
	markers := grammar.DefaultPackRegistry().ProjectMarkers()
	for path, op := range files {
		base := filepath.Base(path)
		structure := op&(fsnotify.Create|fsnotify.Remove|fsnotify.Rename) != 0 || base == ".aideignore" || base == ".gitignore"
		for _, marker := range markers {
			if base == filepath.Base(marker.File) {
				structure = true
				break
			}
		}
		if structure {
			q.mu.Lock()
			q.lastStructure = time.Now()
			q.mu.Unlock()
			return
		}
	}
}
