package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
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
	t.Setenv("AIDE_PROJECT_ROOT", "")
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
		if c.ID == id && string(c.Level) == level {
			return
		}
	}
	t.Fatalf("missing %s %s in %+v", id, level, r)
}

func TestDoctorReadOnly(t *testing.T) {
	root := doctorFixture(t)
	var out bytes.Buffer
	if err := cmdDoctor(anchorInfo{Root: root, HasMarker: true}, []string{"--json"}, &out); err != nil {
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
		err := cmdDoctor(anchorInfo{Root: root}, args, &out)
		if (err == nil) != (args[1] == "--help") {
			t.Fatalf("%v: %v", args, err)
		}
		if _, err := os.Stat(filepath.Join(root, ".aide")); !os.IsNotExist(err) {
			t.Fatal("invalid invocation wrote to project")
		}
	}
	path := filepath.Join(root, projectBinaryPath(runtime.GOOS))
	doctorWrite(t, path, "keep")
	assertDoctorCheck(t, diagnose(root, true), "binary", "warning")
	if data, err := os.ReadFile(path); err != nil || string(data) != "keep" {
		t.Fatal("existing file replaced")
	}
}

func TestDoctorFixLink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink permissions vary")
	}
	root := doctorFixture(t)
	assertDoctorCheck(t, diagnose(root, true), "binary", "fixed")
	assertDoctorCheck(t, diagnose(root, true), "binary", "ok")
	if _, err := os.Stat(filepath.Join(root, ".aide", "memory")); !os.IsNotExist(err) {
		t.Fatal("fix initialized memory")
	}
	outside := t.TempDir()
	other := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(other, ".aide")); err != nil {
		t.Fatal(err)
	}
	assertDoctorCheck(t, diagnose(other, true), "binary", "error")
	if _, err := os.Stat(filepath.Join(outside, "bin")); !os.IsNotExist(err) {
		t.Fatal("repair escaped project")
	}
}

func TestDoctorInvalidConfig(t *testing.T) {
	root := doctorFixture(t)
	doctorWrite(t, config.FilePath(root), `{"secret-value":`)
	var out bytes.Buffer
	if err := cmdDoctor(anchorInfo{Root: root, HasMarker: true}, []string{"--json", "--fix"}, &out); err == nil {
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
	r := diagnose(root, false)
	assertDoctorCheck(t, r, "codex.hooks", "warning")
	assertDoctorCheck(t, r, "opencode.mcp", "warning")
	assertDoctorCheck(t, r, "claude.plugin", "ok")
	data, _ := json.Marshal(r)
	if strings.Contains(string(data), "private-data") {
		t.Fatal("configuration values leaked")
	}
}

func TestDoctorLiveDaemon(t *testing.T) {
	doctorFixture(t)
	db := startDaemonForTest(t)
	r := diagnose(store.ProjectRootFromDB(db), false)
	assertDoctorCheck(t, r, "memory", "ok")
	assertDoctorCheck(t, r, "daemon", "info")
}

func TestDoctorRejectsFallbackProject(t *testing.T) {
	root := doctorFixture(t)
	t.Setenv("AIDE_PROJECT_ROOT", filepath.Join(root, "missing"))
	fallback := anchorInfo{Root: root, HasMarker: true, Source: "walk"}
	for _, args := range [][]string{{"--json"}, {"--json", "--fix"}} {
		var out bytes.Buffer
		if err := cmdDoctor(fallback, args, &out); err == nil {
			t.Fatal("accepted fallback project")
		}
		var r doctorReport
		if err := json.Unmarshal(out.Bytes(), &r); err != nil {
			t.Fatal(err)
		}
		assertDoctorCheck(t, r, "project", "error")
		if _, err := os.Stat(filepath.Join(root, ".aide")); !os.IsNotExist(err) {
			t.Fatal("wrote into fallback project")
		}
	}
}

func diagnose(root string, fix bool) doctorReport {
	args := []string{"--json"}
	if fix {
		args = append(args, "--fix")
	}
	var out bytes.Buffer
	_ = cmdDoctor(anchorInfo{Root: root, HasMarker: true}, args, &out)
	var report doctorReport
	if err := json.Unmarshal(out.Bytes(), &report); err != nil {
		panic(err)
	}
	return report
}

func TestDoctorEntryPointSkipsNormalStartup(t *testing.T) {
	root := doctorFixture(t)
	dir := filepath.Join(root, ".aide")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", t.TempDir())
	t.Setenv("AIDE_CODE_STORE_ENABLED", "0")
	old := os.Args
	defer func() { os.Args = old }()
	os.Args = []string{"aide", "--project-root", root, "doctor", "--store=self"}
	text := captureStdout(t, main)
	for _, want := range []string{root, "Bun unavailable", "aide doctor --fix", "Code store disabled", "0 errors"} {
		if !strings.Contains(text, want) {
			t.Fatalf("missing %q in %s", want, text)
		}
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Fatalf("normal startup ran: %v, %v", entries, err)
	}
}

func TestDoctorDamagedProject(t *testing.T) {
	root := doctorFixture(t)
	doctorWrite(t, filepath.Join(root, legacyDBName), "")
	doctorWrite(t, filepath.Join(root, ".aide", "local", "aide-checkout-id"), "broken")
	if runtime.GOOS != "windows" {
		path := filepath.Join(root, projectBinaryPath(runtime.GOOS))
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink("missing", path); err != nil {
			t.Fatal(err)
		}
	}
	r := diagnose(root, true)
	assertDoctorCheck(t, r, "memory", "warning")
	assertDoctorCheck(t, r, "index", "error")
	if runtime.GOOS != "windows" {
		assertDoctorCheck(t, r, "binary", "warning")
		if target, err := os.Readlink(filepath.Join(root, projectBinaryPath(runtime.GOOS))); err != nil || target != "missing" {
			t.Fatal("doctor changed an existing link")
		}
	}
}

func TestDoctorDefaultConfigPaths(t *testing.T) {
	root := doctorFixture(t)
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"CODEX_HOME", "XDG_CONFIG_HOME", "CLAUDE_CONFIG_DIR"} {
		t.Setenv(key, "")
	}
	doctorWrite(t, filepath.Join(home, ".codex", "hooks.json"), `{"hooks":`)
	doctorWrite(t, filepath.Join(home, ".config", "opencode", "opencode.json"), `{"mcp":{"aide":{"enabled":true}}}`)
	doctorWrite(t, filepath.Join(home, ".claude", "settings.json"), `{"enabledPlugins":{"aide@aide":false}}`)
	doctorWrite(t, filepath.Join(root, ".codex", "hooks.json"), `{"hooks":{"SessionStart":[{"hooks":[{"command":"other"}]}]}}`)
	r := diagnose(root, false)
	assertDoctorCheck(t, r, "codex.settings", "warning")
	assertDoctorCheck(t, r, "opencode.mcp", "warning")
	for _, c := range r.Checks {
		if (c.ID == "claude.plugin" || c.ID == "codex.hooks") && c.Level == "ok" {
			t.Fatalf("unexpected registration: %+v", c)
		}
	}
}
func TestDoctorSelection(t *testing.T) {
	root := doctorFixture(t)
	project := anchorInfo{Root: root, HasMarker: true}
	var out bytes.Buffer
	if err := cmdDoctor(project, []string{"--list", "--json"}, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), `"fix":"Create a missing`) {
		t.Fatal(out.String())
	}
	for _, args := range [][]string{{"--fix", "--list"}, {"--fix", "--check", "daemon"}, {"--fix", "--check="}, {"--fix", "--harness", "unknown"}, {"--fix", "--check", "typo"}} {
		if err := cmdDoctor(project, args, &out); err == nil {
			t.Fatal(args)
		}
	}
	if _, err := os.Stat(filepath.Join(root, ".aide")); !os.IsNotExist(err) {
		t.Fatal("selection wrote to project")
	}
	out.Reset()
	if err := cmdDoctor(project, []string{"--check", "index", "--json"}, &out); err != nil {
		t.Fatal(err)
	}
	var report doctorReport
	if err := json.Unmarshal(out.Bytes(), &report); err != nil {
		t.Fatal(err)
	}
	if len(report.Checks) != 3 || report.Schema != 1 {
		t.Fatal(report)
	}
	assertDoctorCheck(t, report, "config", "ok")
	assertDoctorCheck(t, report, "project", "ok")
	assertDoctorCheck(t, report, "index", "warning")
	out.Reset()
	if err := cmdDoctor(project, []string{"--harness", "codex"}, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "codex.mcp") || strings.Contains(out.String(), "opencode.") {
		t.Fatal(out.String())
	}
}

func TestDoctorProjectBinaryPath(t *testing.T) {
	for platform, name := range map[string]string{"windows": "aide.exe", "linux": "aide", "darwin": "aide"} {
		if got := projectBinaryPath(platform); got != filepath.Join(".aide", "bin", name) {
			t.Errorf("%s: %s", platform, got)
		}
	}
}

func TestDoctorEmptyOverride(t *testing.T) {
	if os.Getenv("AIDE_TEST_DOCTOR_CHILD") == "1" {
		os.Args = append([]string{"aide", "doctor", "--json", "--fix"}, os.Args[3:]...)
		main()
		return
	}
	root := doctorFixture(t)
	doctorWrite(t, filepath.Join(root, ".aide", "marker"), "")
	for _, args := range [][]string{{"--project-root="}, {"--project-root", ""}} {
		cmd := exec.Command(os.Args[0], append([]string{"-test.run=^TestDoctorEmptyOverride$", "--"}, args...)...)
		cmd.Dir = root
		cmd.Env = append(os.Environ(), "AIDE_TEST_DOCTOR_CHILD=1")
		data, err := cmd.Output()
		if err == nil || !json.Valid(data) || !bytes.Contains(data, []byte("Invalid project root override")) {
			t.Fatalf("%s: %v", data, err)
		}
		if _, err := os.Stat(filepath.Join(root, ".aide", "bin")); !os.IsNotExist(err) {
			t.Fatal("wrote to fallback")
		}
	}
}

func TestDoctorListWithInvalidOverride(t *testing.T) {
	root := doctorFixture(t)
	t.Setenv("AIDE_PROJECT_ROOT", filepath.Join(root, "missing"))
	var out bytes.Buffer
	if err := cmdDoctor(anchorInfo{Source: "invalid"}, []string{"--list"}, &out); err != nil || !strings.Contains(out.String(), "binary") {
		t.Fatalf("list: %v %s", err, out.String())
	}
}

func TestDoctorOtherDatabase(t *testing.T) {
	doctorFixture(t)
	db := startDaemonForTest(t)
	root := store.ProjectRootFromDB(db)
	// Both file names share a socket. A legacy store appearing after startup
	// changes which database the CLI selects.
	doctorWrite(t, filepath.Join(root, legacyDBName), "legacy")
	assertDoctorCheck(t, diagnose(root, false), "daemon", "warning")
}

func TestDoctorConfigErrorInNamedDirectory(t *testing.T) {
	root := filepath.Join(doctorFixture(t), "no such file")
	doctorWrite(t, filepath.Join(root, ".aide", "config", "aide.json", "child"), "")
	assertDoctorCheck(t, diagnose(root, false), "config", "error")
}

func TestDoctorGoRunLink(t *testing.T) {
	root := t.TempDir()
	link := projectBinaryPath(runtime.GOOS)
	stable := filepath.Join(root, "bin", "aide")
	doctorWrite(t, stable, "binary")
	if err := os.Chmod(stable, 0755); err != nil {
		t.Fatal(err)
	}
	if transientExecutable(stable) || transientExecutable(filepath.Join(root, "go-build123", "bin", "aide")) {
		t.Fatal("stable binary treated as temporary")
	}
	work := filepath.Join(root, "go-build123", "b001", "exe", "aide")
	cached := filepath.Join(root, "a7", "a7"+strings.Repeat("0", 62)+"-d", "aide.exe")
	for _, self := range []string{work, cached} {
		if r := inspectBinaryTarget(root, link, self); r.Repairable || r.Level != "warning" {
			t.Fatalf("temporary CLI offered a repair: %+v", r)
		}
	}
	if r := inspectBinaryTarget(root, link, stable); !r.Repairable {
		t.Fatal(r)
	}
	if err := os.MkdirAll(filepath.Dir(filepath.Join(root, link)), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(stable, filepath.Join(root, link)); err != nil {
		t.Skip(err)
	}
	if r := inspectBinaryTarget(root, link, work); r.Level != "info" {
		t.Fatal(r)
	}
	if r := inspectBinaryTarget(root, link, filepath.Join(root, "other")); r.Level != "warning" {
		t.Fatal(r)
	}
	if runtime.GOOS != "windows" {
		if err := os.Chmod(stable, 0644); err != nil {
			t.Fatal(err)
		}
		if r := inspectBinaryTarget(root, link, work); r.Level != "warning" {
			t.Fatal(r)
		}
	}
	if err := os.Remove(stable); err != nil {
		t.Fatal(err)
	}
	if r := inspectBinaryTarget(root, link, work); r.Level != "warning" {
		t.Fatal(r)
	}
	if err := os.Mkdir(stable, 0755); err != nil {
		t.Fatal(err)
	}
	if r := inspectBinaryTarget(root, link, work); r.Level != "warning" {
		t.Fatal(r)
	}
}

func TestDoctorCheckoutAlias(t *testing.T) {
	root := t.TempDir()
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(root, alias); err != nil {
		t.Skip(err)
	}
	for _, checkout := range []string{alias, t.TempDir()} {
		report := doctorReport{Project: root, Checkout: checkout}
		var out bytes.Buffer
		if err := printDoctor(&out, false, report); err != nil || strings.Contains(out.String(), "Checkout:") != (checkout != alias) {
			t.Fatal(out.String(), err)
		}
		out.Reset()
		if err := printDoctor(&out, true, report); err != nil {
			t.Fatal(err)
		}
		var got doctorReport
		if err := json.Unmarshal(out.Bytes(), &got); err != nil || got.Checkout != checkout {
			t.Fatal(out.String(), err)
		}
	}
}
