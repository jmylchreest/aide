package store

import (
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/jmylchreest/aide/aide/pkg/observe"
	"github.com/jmylchreest/aide/aide/pkg/writeguard"
)

// Log after commit so local and daemon-routed observations use the same
// project debug file. Never write arbitrary event fields supplied over RPC.
func (s *BoltStore) debugGuardEvent(e *observe.Event) {
	if !writeguard.Known(e) {
		return
	}
	dir := filepath.Dir(filepath.Dir(s.db.Path()))
	if filepath.Base(dir) != ".aide" {
		return
	}
	if debug := os.Getenv("AIDE_DEBUG"); debug != "1" && debug != "true" {
		if _, err := os.Stat(filepath.Join(dir, ".debug")); err != nil {
			return
		}
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return
	}
	defer root.Close()
	if err := root.MkdirAll("_logs", 0700); err != nil {
		return
	}
	file, err := root.OpenFile(filepath.Join("_logs", "debug.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return
	}
	defer file.Close()
	action := "rejected"
	if e.Kind == observe.KindRedaction {
		action = "redacted"
	}
	_, _ = fmt.Fprintf(file, "[%s] [writeguard      ] write %s operation=%s reason=%s\n", time.Now().UTC().Format(time.RFC3339Nano), action, e.Name, e.Category)
}
