package harness

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jmylchreest/aide/aide/pkg/doctor"
)

func TestDoctorRegistrationEvidence(t *testing.T) {
	for _, tc := range []struct {
		command string
		want    bool
	}{
		{"aide-plugin hook session-start", true},
		{"bunx -y @jmylchreest/aide-plugin@0.2.4 hook session-start", true},
		{`bun "/path with spaces/src/cli/index.ts" hook session-start`, true},
		{`bun "C:\repo\src\cli\index.ts" hook session-start`, true},
		{"other-aide-plugin hook session-start", false},
		{"echo aide-plugin", false},
		{"echo aide-plugin hook session-start", false},
		{"aide-plugin hook session-end", false},
	} {
		if got := codexSessionStart.MatchString(tc.command); got != tc.want {
			t.Errorf("command %q matched = %v", tc.command, got)
		}
	}
	for _, tc := range []struct {
		data string
		want bool
	}{
		{`{"mcp":{"servers":{"enabled":{},"aide":{"enabled":true}}}}`, true},
		{`{"mcp":{"aide":false}}`, false},
		{`{"mcp":{"aide":{"enabled":false}}}`, false},
		{`{"mcp":{"servers":{"aide":{"disabled":true}}}}`, false},
		{`{"mcp":{"aide":{"enabled":true}}}`, true},
		{`{"mcp":{"aide":{"enabled":false},"servers":{"aide":{"disabled":false}}}}`, true},
	} {
		var obj map[string]any
		if err := json.Unmarshal([]byte(tc.data), &obj); err != nil {
			t.Fatal(err)
		}
		got := false
		for _, state := range openEntries(table(obj["mcp"])) {
			if state != "disabled" && state != "invalid" {
				got = true
			}
		}
		if got != tc.want {
			t.Errorf("config %s matched = %v", tc.data, got)
		}
	}
}

func TestHarnessEvidence(t *testing.T) {
	root := t.TempDir()
	nested := filepath.Join(root, "nested")
	write := func(path, data string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	user := t.TempDir()
	t.Setenv("CODEX_HOME", user)
	t.Setenv("CLAUDE_CONFIG_DIR", user)
	t.Setenv("XDG_CONFIG_HOME", user)
	write(filepath.Join(user, "config.toml"), "[features]\nhooks=false\n[plugins.\"aide@aide\"]\nenabled=true\n")
	write(filepath.Join(root, ".codex", "config.toml"), "[mcp_servers.aide]\ncommand=\"private-command\"\n")
	write(filepath.Join(user, "hooks.json"), `{"hooks":{"SessionStart":[{"hooks":[{"command":"aide-plugin hook session-start"}]}]}}`)
	write(filepath.Join(user, "settings.json"), `{"enabledPlugins":{"aide@aide":true}}`)
	write(filepath.Join(root, ".claude", "settings.local.json"), `{"enabledPlugins":{"aide@aide":false}}`)
	write(filepath.Join(nested, "opencode.json"), `{"plugins":[{"package":"@jmylchreest/aide-plugin@0.2.5"}],"mcp":{"servers":{"aide":{"command":["bunx","-y","@jmylchreest/aide-plugin@0.2.4","mcp"]}}}}`)
	t.Chdir(nested)
	checks, err := Checks(root, "all")
	if err != nil {
		t.Fatal(err)
	}
	r, err := doctor.New(checks...)
	if err != nil {
		t.Fatal(err)
	}
	report, err := r.Run(t.Context(), doctor.Options{})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]doctor.Level{"codex.hooks": doctor.Warning, "codex.mcp": doctor.Warning, "claude.plugin": doctor.Warning, "opencode.plugin": doctor.OK, "opencode.mcp": doctor.Warning}
	for _, f := range report {
		if level, ok := want[f.ID]; ok && level != f.Level {
			t.Errorf("%s: %+v", f.ID, f)
		}
		delete(want, f.ID)
	}
	data, err := json.Marshal(report)
	if err != nil || len(want) > 0 || strings.Contains(string(data), "private-command") {
		t.Fatal(err, want, string(data))
	}
}

func TestCodexAlias(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, ".codex")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "hooks.json")
	if err := os.WriteFile(path, []byte(`{"hooks":{"SessionStart":[{"hooks":[{"command":"aide-plugin hook session-start"}]}]}}`), 0600); err != nil {
		t.Fatal(err)
	}
	user := t.TempDir()
	if err := os.Link(path, filepath.Join(user, "hooks.json")); err != nil {
		t.Skip(err)
	}
	t.Setenv("CODEX_HOME", user)
	files := snapshot(root, "codex").Evidence.([]settings)
	if got := codexHooks(files); got.Level != doctor.OK {
		t.Fatal(got)
	}
}

func TestOpenCodePartialInstall(t *testing.T) {
	for _, tc := range []struct {
		body        string
		plugin, mcp doctor.Level
	}{
		{`{"plugin":["@jmylchreest/aide-plugin"],"mcp":{"aide":{"command":"bunx"}}}`, doctor.OK, doctor.Warning},
		{`{"plugin":["@jmylchreest/aide-plugin"],"mcp":{"aide":{"command":[]}}}`, doctor.OK, doctor.Warning},
		{`{"plugin":[["@jmylchreest/aide-plugin@0.2.5",{}]]}`, doctor.OK, doctor.Info},
		{`{"mcp":{"aide":{"enabled":true}}}`, doctor.Info, doctor.Warning},
		{`{"plugin":["@jmylchreest/aide-plugin"],"mcp":{"aide":{"enabled":true},"servers":{"aide":{"disabled":true}}}}`, doctor.OK, doctor.Warning},
	} {
		var obj object
		if err := json.Unmarshal([]byte(tc.body), &obj); err != nil {
			t.Fatal(err)
		}
		files := []settings{{data: obj, layer: "user"}}
		if openPlugin(files).Level != tc.plugin || openMCP(files).Level != tc.mcp {
			t.Fatal(tc.body)
		}
	}
}

func TestConflictingRegistrations(t *testing.T) {
	for _, tc := range []struct {
		name  string
		check func([]settings) doctor.Result
		body  string
		want  doctor.Level
	}{
		{"dev disables marketplace MCP only", codexMCP, `{"plugins":{"aide@aide":{"enabled":true,"mcp_servers":{"aide":{"enabled":false}}}},"mcp_servers":{"aide":{"command":"bun"}}}`, doctor.OK},
		{"disabled nested MCP", codexMCP, `{"plugins":{"aide@aide":{"mcp_servers":{"aide":{"enabled":false}}}}}`, doctor.Info},
		{"invalid MCP flag", codexMCP, `{"mcp_servers":{"aide":{"command":"aide","enabled":"false"}}}`, doctor.Warning},
		{"two Claude marketplaces", claudePlugin, `{"enabledPlugins":{"aide@a":true,"aide@b":false}}`, doctor.Warning},
		{"two OpenCode versions", openPlugin, `{"plugin":["@jmylchreest/aide-plugin@1.0.0","@jmylchreest/aide-plugin@2.0.0"]}`, doctor.Warning},
		{"invalid OpenCode flag", openMCP, `{"plugin":["@jmylchreest/aide-plugin"],"mcp":{"aide":{"enabled":"false"}}}`, doctor.Warning},
		{"invalid Codex groups", codexHooks, `{"hooks":{"SessionStart":{}}}`, doctor.Warning},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var obj object
			if err := json.Unmarshal([]byte(tc.body), &obj); err != nil {
				t.Fatal(err)
			}
			path := "config.toml"
			if tc.name == "invalid Codex groups" {
				path = "hooks.json"
			}
			result := tc.check([]settings{{layer: "user", path: path, data: obj}})
			if result.Level != tc.want {
				t.Errorf("got %+v, want %v", result, tc.want)
			}
		})
	}
}

func TestCodexDirectConflict(t *testing.T) {
	files := []settings{
		{layer: "user", path: "config.toml", data: object{"mcp_servers": object{"aide": object{"command": "aide"}}}},
		{layer: "project", path: "config.toml", data: object{"mcp_servers": object{"aide": object{"enabled": false}}}},
	}
	if got := codexMCP(files); got.Level != doctor.Warning {
		t.Fatal(got)
	}
}

func TestBrokenSettingsSymlink(t *testing.T) {
	user := t.TempDir()
	t.Setenv("CODEX_HOME", user)
	if err := os.Symlink("missing", filepath.Join(user, "hooks.json")); err != nil {
		t.Skip(err)
	}
	if got := snapshot(t.TempDir(), "codex"); got.Level != doctor.Warning {
		t.Fatal(got)
	}
}

func TestLocalPluginEntry(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "package.json"), []byte(`{"name":"@jmylchreest/aide-plugin"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if !localPlugin(dir, dir) || localPlugin("./missing.ts", dir) {
		t.Fatal("check both the entry and manifest")
	}
}

func TestExplicitUserConfigWithoutHome(t *testing.T) {
	t.Setenv("HOME", "")
	t.Setenv("USERPROFILE", "")
	dir := t.TempDir()
	t.Setenv("CODEX_HOME", dir)
	if err := os.WriteFile(filepath.Join(dir, "config.toml"), []byte("[features]\nhooks=true"), 0600); err != nil {
		t.Fatal(err)
	}
	result := snapshot("", "codex")
	if result.Level != doctor.Info || len(result.Evidence.([]settings)) != 1 {
		t.Fatal(result)
	}
}

func TestParentExcludesNestedRepository(t *testing.T) {
	root := t.TempDir()
	child := filepath.Join(root, "child")
	if err := os.MkdirAll(filepath.Join(child, ".git"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Chdir(child)
	if err := os.WriteFile("opencode.json", []byte(`{"plugin":["@jmylchreest/aide-plugin"]}`), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	if files := snapshot(root, "opencode").Evidence.([]settings); len(files) != 0 {
		t.Fatal("read nested repository settings")
	}
}
