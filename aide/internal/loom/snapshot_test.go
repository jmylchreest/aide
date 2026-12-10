package loom

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/jmylchreest/aide/aide/pkg/personalcontext"
)

func TestSnapshotChangesAndPartialSources(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	write := func(path, content string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	guide := filepath.Join(home, "AGENTS.md")
	write(guide, "User guidance.")
	write(filepath.Join(home, ".aide", "config", "aide.json"), `{"loom":{"enabled":true,"includes":[
		{"provider":"file","id":"agents","kind":"guidance","path":"AGENTS.md"},
		{"provider":"file","id":"notes","kind":"reference","path":"missing.md"}
	 ]}}`)
	write(filepath.Join(home, ".aide", "personal", "decisions", "style", "revision.md"), "---\ntopic: style\ndecision: Use complete sentences.\ncreated_at: 2026-01-01T00:00:00Z\n---\n\n# style\n")
	write(filepath.Join(home, ".aide", "personal", "decisions", "invalid.md"), "bad decision record")

	cache := new(snapshotCache)
	initial := cache.refresh(home)
	if len(initial.Records) != 2 || initial.Sources[0].Status != "partial" || initial.Sources[2].Status != "failed" {
		t.Fatalf("unexpected snapshot %+v", initial)
	}
	var record personalcontext.Record
	if err := json.Unmarshal(initial.Records[1], &record); err != nil || record.Hash == "" {
		t.Fatalf("expected a per-record hash, got %+v, %v", record, err)
	}
	if got := new(snapshotCache).refresh(home); got.Hash != initial.Hash {
		t.Fatal("unchanged collection hash changed")
	}
	if personalcontext.DiskCacheSupported {
		dir := openCache(home)
		if dir == nil {
			t.Fatal("cache directory not opened")
		}
		defer dir.Close()
		info, err := dir.Stat(snapshotFile)
		if err != nil || !personalcontext.CachePathAllowed(info) {
			t.Fatalf("cache file is absent or accessible to other users: %v", err)
		}
		var restored snapshotCache
		restored.load(dir)
		if restored.Response.Hash != initial.Hash {
			t.Fatal("published snapshot did not round-trip")
		}
	}

	write(guide, "New guidance with a different length.")
	updated := cache.refresh(home)
	if updated.Hash == initial.Hash || updated.Sources[1].Hash == initial.Sources[1].Hash || updated.Sources[0].Hash != initial.Sources[0].Hash {
		t.Fatal("expected only the modified source and collection hashes to change")
	}
	var status bytes.Buffer
	if err := run([]string{"status"}, nil, &status); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(status.Bytes(), []byte("New guidance")) || bytes.Contains(status.Bytes(), []byte("records")) {
		t.Fatal("status disclosed source contents")
	}
	var digest personalcontext.Status
	if err := json.Unmarshal(status.Bytes(), &digest); err != nil || digest.Hash != contentOnly(updated).Hash || len(digest.Sources) != 2 || digest.Sources[0].Status != "ok" {
		t.Fatalf("status does not describe the updated collection: %+v, %v", digest, err)
	}

	var diagnosticStatus bytes.Buffer
	if err := run([]string{"status", "--diagnostics"}, nil, &diagnosticStatus); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(diagnosticStatus.Bytes(), &digest); err != nil || digest.Hash != updated.Hash ||
		len(digest.Sources) != 3 || digest.Sources[2].Status != "failed" {
		t.Fatalf("status should include diagnostics when requested: %+v, %v", digest, err)
	}
	var prompt bytes.Buffer
	if err := run([]string{"prompt"}, nil, &prompt); err != nil {
		t.Fatal(err)
	}
	if got := prompt.String(); !strings.Contains(got, "New guidance") || !strings.Contains(got, "Use complete sentences.") ||
		strings.Contains(got, "Source diagnostics") || strings.Contains(got, "sha256:") {
		t.Fatalf("unexpected prompt: %s", got)
	}

	if err := os.Remove(guide); err != nil {
		t.Fatal(err)
	}
	deleted := cache.refresh(home)
	if len(deleted.Records) != 1 || deleted.Hash == updated.Hash || deleted.Sources[1].Status != "failed" {
		t.Fatalf("deleted source survived refresh: %+v", deleted)
	}
}

func TestUnsafeCacheDirectoryIsIgnored(t *testing.T) {
	if !personalcontext.DiskCacheSupported || runtime.GOOS == "windows" {
		t.Skip("requires POSIX file permissions")
	}
	home := t.TempDir()
	dir := filepath.Join(home, ".aide-loom-cache")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	response := new(snapshotCache).refresh(home)
	if response.Hash == "" {
		t.Fatal("personal context unavailable with insecure cache directory")
	}
	if _, err := os.Stat(filepath.Join(dir, snapshotFile)); !os.IsNotExist(err) {
		t.Fatalf("cache path should be unused, got %v", err)
	}
}
