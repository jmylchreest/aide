package loom

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jmylchreest/aide/aide/pkg/contextshare"
	"github.com/jmylchreest/aide/aide/pkg/memory"
	"github.com/jmylchreest/aide/aide/pkg/personalcontext"
)

func applyDecision(home string, input *personalcontext.ApplyInput) (personalcontext.ApplyResponse, error) {
	result := personalcontext.ApplyResponse{Version: personalcontext.ApplyVersion}
	if input == nil || len(input.Markdown) > personalcontext.MaxDecisionMarkdown || (!utf8.ValidString(input.Markdown) || strings.ContainsRune(input.Markdown, 0)) {
		return result, errors.New("expected one UTF-8 AIDE decision Markdown record within the size limit")
	}
	data := []byte(input.Markdown)
	decision, err := contextshare.ParseDecision(data)
	if err != nil {
		return result, fmt.Errorf("invalid AIDE decision Markdown: %w", err)
	}
	if decision.Topic == "" || len(decision.Topic) > 128 || strings.ContainsAny(decision.Topic, "\r\n\t") || strings.TrimSpace(decision.Decision) == "" {
		return result, errors.New("personal decisions require a topic and decision text")
	}
	if err := decision.DecisionContext.Validate(decision.Topic); err != nil {
		return result, err
	}

	cfg, err := loadSettings(home)
	if err != nil {
		return result, fmt.Errorf("load personal stores: %w", err)
	}
	if canonical, err := filepath.EvalSymlinks(home); err == nil {
		home = canonical
	}
	storeID := input.StoreID
	if storeID == "" {
		storeID = cfg.DefaultStore
	}
	if storeID == "" {
		storeID = defaultDecisionStore
	}
	personal, err := cfg.storePath(home, storeID)
	if err != nil {
		return result, err
	}
	result.StoreID = storeID
	if err := validateStoreParents(personal); err != nil {
		return result, err
	}
	if !input.Import {
		latest, _ := latestPersonalDecisions(observeDecisionSources(personal), decisionSourceID(storeID))
		decision.CreatedAt = time.Now()
		decision.Scope = memory.DecisionScopePersonal
		if current := latest[decision.Topic]; current != nil {
			if input.InheritContext {
				decision.DecisionContext = current.DecisionContext
			}
			if input.InheritPrecedence {
				decision.Precedence = current.Precedence
			}
			if input.InheritTags {
				decision.Tags = current.Tags
			}
			if !decision.CreatedAt.After(current.CreatedAt) {
				decision.CreatedAt = current.CreatedAt.Add(time.Nanosecond)
			}
		}
		data = contextshare.MarshalDecision(decision)
	}
	if !time.Unix(0, decision.CreatedAt.UnixNano()).Equal(decision.CreatedAt) {
		return result, errors.New("decision timestamp is outside the supported revision range")
	}
	if len(data) > personalcontext.MaxDecisionMarkdown {
		return result, errors.New("personal decision Markdown exceeds the size limit")
	}
	if err := os.MkdirAll(personal, 0o700); err != nil {
		return result, err
	}
	if err := checkSourcePath(personal); err != nil {
		return result, err
	}
	root, err := os.OpenRoot(personal)
	if err != nil {
		return result, err
	}
	defer root.Close()

	path := contextshare.DecisionPath(".", decision)
	if err := validateStoreParents(filepath.Join(personal, filepath.Dir(path))); err != nil {
		return result, err
	}
	result.Topic = decision.Topic
	result.Status, err = publishDecision(root, path, data)
	return result, err
}

// Check the nearest existing ancestor before creating a new store. A
// configured path may be new, but it must not route through a symbolic link.
func validateStoreParents(path string) error {
	for {
		err := checkSourcePath(path)
		if !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		parent := filepath.Dir(path)
		if parent == path {
			return err
		}
		path = parent
	}
}

func publishDecision(root *os.Root, path string, data []byte) (string, error) {
	dir := filepath.Dir(path)
	if err := root.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	var suffix [16]byte
	rand.Read(suffix[:])
	tmp := filepath.Join(dir, ".revision-"+hex.EncodeToString(suffix[:]))
	f, err := root.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return "", err
	}
	defer root.Remove(tmp)
	_, writeErr := f.Write(data)
	syncErr := f.Sync()
	if err := errors.Join(writeErr, syncErr, f.Close()); err != nil {
		return "", err
	}
	// A hard link publishes the complete revision without replacing a file
	// another writer has already installed at this timestamp.
	if err := root.Link(tmp, path); err != nil {
		if !errors.Is(err, fs.ErrExist) {
			return "", err
		}
		info, err := root.Lstat(path)
		if err != nil {
			return "", err
		}
		if !info.Mode().IsRegular() {
			return "", errors.New("existing decision revision is not a regular file")
		}
		existing, err := root.Open(path)
		if err != nil {
			return "", err
		}
		defer existing.Close()
		actual, err := io.ReadAll(io.LimitReader(existing, personalcontext.MaxDecisionMarkdown+1))
		if err != nil {
			return "", err
		}
		if bytes.Equal(actual, data) {
			return "exists", nil
		}
		return "", errors.New("a different personal decision revision already uses this topic and timestamp")
	}
	return "created", nil
}
