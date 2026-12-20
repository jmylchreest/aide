package loom

import (
	"errors"
	"os"
	"path/filepath"

	"github.com/jmylchreest/aide/aide/pkg/contextshare"
	"github.com/jmylchreest/aide/aide/pkg/secrets"
)

// AuditSecrets scans managed files directly, including revisions omitted from live context.
// Third-party includes are outside the personal stores.
func AuditSecrets(report *secrets.Report) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	cfg, err := loadSettings(home)
	if err != nil {
		return errors.New("cannot audit personal settings")
	}
	for _, id := range cfg.storeIDs() {
		root, err := cfg.storePath(home, id)
		if err != nil {
			return errors.New("cannot locate personal store")
		}
		for _, kind := range []string{"memories", "decisions"} {
			files, failed := observeMarkdownDirectory(filepath.Join(root, kind))
			if failed {
				return errors.New("incomplete personal directory scan")
			}
			for _, file := range files {
				data, err := readFile(file.Path)
				if err != nil {
					return errors.New("cannot read personal record")
				}
				var record any
				if kind == "memories" {
					record, err = contextshare.ParseMemory(data)
				} else {
					record, err = contextshare.ParseDecision(data)
				}
				if err != nil {
					return errors.New("cannot audit malformed personal record")
				}
				if err := report.Inspect("personal-"+kind, file.Path, record); err != nil {
					return err
				}
			}
		}
	}
	return nil
}
