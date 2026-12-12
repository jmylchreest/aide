package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/jmylchreest/aide/aide/pkg/config"
	"github.com/jmylchreest/aide/aide/pkg/store"
)

func doctorFixture(t *testing.T) string {
	t.Helper()
	isolateHome(t)
	before := config.Get()
	t.Cleanup(func() { config.Set(before) })
	t.Setenv("CODEX_HOME", t.TempDir())
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("AIDE_FORCE_INIT", "0")
	t.Setenv("AIDE_INDEX_WORKERS", "1")
	t.Setenv("AIDE_CODE_STORE_ENABLED", "1")
	return t.TempDir()
}

func doctorWrite(t *testing.T, path, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
}

func assertDoctorCheck(t *testing.T, r doctorReport, id, level string) {
	t.Helper()
	for _, c := range r.Checks {
		if c.ID == id && c.Level == level {
			return
		}
	}
	t.Fatalf("missing %s %s in %+v", id, level, r)
}

func TestDoctorReadOnly(t *testing.T) {
	root := doctorFixture(t)
	var out bytes.Buffer
	if err := cmdDoctor(root, true, []string{"--json"}, &out); err != nil {
		t.Fatal(err)
	}
	var report doctorReport
	if err := json.Unmarshal(out.Bytes(), &report); err != nil {
		t.Fatal(err)
	}
	if report.Errors != 0 || report.Warnings < 3 || report.Project != root {
		t.Fatalf("unexpected report %+v", report)
	}
	for _, id := range []string{"memory", "index", "binary"} {
		assertDoctorCheck(t, report, id, "warning")
	}
	assertDoctorCheck(t, report, "daemon", "info")
	if _, err := os.Stat(filepath.Join(root, ".aide")); !os.IsNotExist(err) {
		t.Fatal("diagnosis changed the project")
	}
}

func TestDoctorFixGuardrails(t *testing.T) {
	root := doctorFixture(t)
	for _, args := range [][]string{{"--fix", "--help"}, {"--fix", "--typo"}, {"--fix", "--json"}} {
		var out bytes.Buffer
		err := cmdDoctor(root, false, args, &out)
		if (err == nil) != (args[1] == "--help") {
			t.Fatalf("%v: %v", args, err)
		}
		if _, err := os.Stat(filepath.Join(root, ".aide")); !os.IsNotExist(err) {
			t.Fatal("invalid invocation wrote to project")
		}
	}
	path := filepath.Join(root, ".aide", "bin", "aide")
	doctorWrite(t, path, "keep")
	assertDoctorCheck(t, diagnose(root, true, true), "binary", "warning")
	if data, err := os.ReadFile(path); err != nil || string(data) != "keep" {
		t.Fatal("existing file replaced")
	}
}

func TestDoctorFixLink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink permissions vary")
	}
	root := doctorFixture(t)
	assertDoctorCheck(t, diagnose(root, true, true), "binary", "fixed")
	assertDoctorCheck(t, diagnose(root, true, true), "binary", "ok")
	if _, err := os.Stat(filepath.Join(root, ".aide", "memory")); !os.IsNotExist(err) {
		t.Fatal("fix initialized memory")
	}
	outside := t.TempDir()
	other := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(other, ".aide")); err != nil {
		t.Fatal(err)
	}
	assertDoctorCheck(t, diagnose(other, true, true), "binary", "error")
	if _, err := os.Stat(filepath.Join(outside, "bin")); !os.IsNotExist(err) {
		t.Fatal("repair escaped project")
	}
}

func TestDoctorInvalidConfig(t *testing.T) {
	root := doctorFixture(t)
	doctorWrite(t, config.FilePath(root), `{"secret-value":`)
	var out bytes.Buffer
	if err := cmdDoctor(root, true, []string{"--json", "--fix"}, &out); err == nil {
		t.Fatal("invalid config accepted")
	}
	if !json.Valid(out.Bytes()) || strings.Contains(out.String(), "secret-value") {
		t.Fatalf("unexpected output %s", out.String())
	}
	if _, err := os.Stat(filepath.Join(root, ".aide", "bin")); !os.IsNotExist(err) {
		t.Fatal("repair ran with invalid config")
	}
}

func TestDoctorIntegrationEvidence(t *testing.T) {
	root := doctorFixture(t)
	hooks := `{"hooks":{"SessionStart":[{"hooks":[{"command":"aide-plugin hook session-start private-data"}]}]}}`
	doctorWrite(t, filepath.Join(os.Getenv("CODEX_HOME"), "hooks.json"), hooks)
	doctorWrite(t, filepath.Join(root, ".codex", "hooks.json"), hooks)
	doctorWrite(t, filepath.Join(root, "opencode.json"), `{"mcp":{"servers":{"aide":{"command":["private-data"]}}}}`)
	doctorWrite(t, filepath.Join(os.Getenv("CLAUDE_CONFIG_DIR"), "settings.json"), `{"enabledPlugins":{"aide@aide":true}}`)
	r := diagnose(root, true, false)
	assertDoctorCheck(t, r, "codex", "warning")
	assertDoctorCheck(t, r, "opencode", "ok")
	assertDoctorCheck(t, r, "claude", "ok")
	data, _ := json.Marshal(r)
	if strings.Contains(string(data), "private-data") {
		t.Fatal("configuration values leaked")
	}
}

func TestDoctorLiveDaemon(t *testing.T) {
	doctorFixture(t)
	db := startDaemonForTest(t)
	r := diagnose(store.ProjectRootFromDB(db), true, false)
	assertDoctorCheck(t, r, "memory", "ok")
	assertDoctorCheck(t, r, "daemon", "ok")
}
