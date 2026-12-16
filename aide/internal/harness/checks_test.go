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
		{"bun /repo/src/cli/index.ts hook session-start", true},
		{"bun '/path with spaces/src/cli/index.ts' hook session-start", true},
		{"bun run build && echo /repo/src/cli/index.ts hook session-start", false},
		{"bun run /repo/src/cli/index.ts hook session-start", false},
		{"bun x;echo/repo/src/cli/index.ts hook session-start", false},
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
		for _, state := range openEntries(table(obj["mcp"]), "", pinSet{}) {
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
		if f.ID == "codex.mcp" && (!strings.Contains(f.Action, filepath.Join(user, "config.toml")) || !strings.Contains(f.Action, filepath.Join(root, ".codex", "config.toml"))) {
			t.Fatal(f.Action)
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
		{`{"plugin":["@jmylchreest/aide-plugin"],"mcp":{"aide":{"command":"bunx"}}}`, doctor.Info, doctor.Warning},
		{`{"plugin":["@jmylchreest/aide-plugin"],"mcp":{"aide":{"command":[]}}}`, doctor.Info, doctor.Warning},
		{`{"plugin":["@jmylchreest/aide-plugin"],"mcp":{"aide":{"type":"local","enabled":true}}}`, doctor.Info, doctor.Warning},
		{`{"plugins":["@jmylchreest/aide-plugin"],"mcp":{"servers":{"aide":{"type":"local","disabled":false}}}}`, doctor.Info, doctor.Warning},
		{`{"plugin":["@jmylchreest/aide-plugin"],"mcp":{"aide":{"type":"local","enabled":false}}}`, doctor.Info, doctor.Info},
		{`{"plugins":["@jmylchreest/aide-plugin"],"mcp":{"servers":{"aide":{"type":"remote","url":"https://example.org"}}}}`, doctor.Info, doctor.OK},
		{`{"plugin":["@jmylchreest/aide-plugin"],"mcp":{"aide":{"type":"remote"}}}`, doctor.Info, doctor.Warning},
		{`{"plugins":["@jmylchreest/aide-plugin"],"mcp":{"servers":{"aide":{"type":"remote","url":"  "}}}}`, doctor.Info, doctor.Warning},
		{`{"plugin":["@jmylchreest/aide-plugin"],"mcp":{"aide":{"type":"remote","enabled":false}}}`, doctor.Info, doctor.Info},
		{`{"plugin":[["@jmylchreest/aide-plugin@0.2.5",{}]]}`, doctor.OK, doctor.Info},
		{`{"mcp":{"aide":{"enabled":true}}}`, doctor.Info, doctor.Warning},
		{`{"plugin":["@jmylchreest/aide-plugin"],"mcp":{"aide":{"enabled":true},"servers":{"aide":{"disabled":true}}}}`, doctor.Info, doctor.Warning},
		{`{"plugin":["@jmylchreest/aide-plugin"],"mcp":{"aide":{"command":["bunx","@jmylchreest/aide-plugin","mcp"]}}}`, doctor.Info, doctor.Info},
		{`{"plugin":["@jmylchreest/aide-plugin"],"mcp":{"aide":{"command":["bunx","@jmylchreest/aide-plugin@1.0.0","mcp"]}}}`, doctor.Info, doctor.Warning},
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

func TestCodexDirectPins(t *testing.T) {
	config := func(layer, body string) settings {
		t.Helper()
		path := filepath.Join(t.TempDir(), "config.toml")
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		data, ok := readSettings(path)
		if !ok {
			t.Fatal("could not read test config")
		}
		return settings{layer: layer, path: path, data: data}
	}
	const direct = `[mcp_servers.aide]
command = "bunx"
args = ["-y", "@jmylchreest/aide-plugin@0.2.4", "mcp"]
`
	const dev = `[plugins."aide@aide".mcp_servers.aide]
enabled = false
`
	newer := strings.ReplaceAll(direct, "0.2.4", "0.2.5")
	for _, tc := range []struct {
		name, user, project string
		want                doctor.Level
	}{
		{"different releases", direct, newer, doctor.Warning},
		{"dev with different releases", dev + direct, newer, doctor.Warning},
		{"same release", dev + direct, strings.ReplaceAll(direct, "bunx", "npx"), doctor.OK},
		{"unknown launcher", direct, strings.ReplaceAll(newer, "bunx", "private-launcher"), doctor.OK},
		{"another package", direct, strings.ReplaceAll(newer, "-y", "private-launcher"), doctor.OK},
		{"no explicit pin", direct, strings.ReplaceAll(newer, "@0.2.5", ""), doctor.OK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := codexMCP([]settings{config("user", tc.user), config("project", tc.project)})
			if r.Level != tc.want || r.Fields["user.mcp"] != "direct" || r.Fields["project.mcp"] != "direct" {
				t.Fatalf("got %+v, want %s with both direct registrations", r, tc.want)
			}
			assertPrivatePins(t, r, "private-launcher")
		})
	}
}

func assertPrivatePins(t *testing.T, r doctor.Result, private string) {
	t.Helper()
	data, err := json.Marshal(r)
	if err != nil || strings.Contains(string(data), private) || strings.Contains(string(data), aidePackage) {
		t.Fatalf("unexpected report %s: %v", data, err)
	}
}

func TestOpenCodeCustomPins(t *testing.T) {
	for _, tc := range []struct {
		spec string
		want doctor.Level
	}{
		{"^1.0.0", doctor.OK},
		{"^2.0.0", doctor.Warning},
	} {
		cmd := []any{"bunx", "-y", aidePackage + "@" + tc.spec, "mcp"}
		user := settings{layer: "user", data: object{
			"plugin": []any{aidePackage + "@^1.0.0"},
			"mcp":    object{"aide": object{"type": "local", "command": cmd}},
		}}
		r := openMCP([]settings{user})
		if r.Level != tc.want {
			t.Errorf("got %+v for %s, want %s", r, tc.spec, tc.want)
		}
		assertPrivatePins(t, r, "^")
		project := settings{layer: "project", data: object{"plugins": []any{object{"package": aidePackage + "@" + tc.spec}}}}
		if got := openPlugin([]settings{user, project}); got.Level != tc.want {
			t.Errorf("plugin layers: got %+v, want %s", got, tc.want)
		}
	}
}

func TestOpenCodeLocalBuilds(t *testing.T) {
	root := t.TempDir()
	for _, build := range []string{"build-a", "build-b"} {
		for file, body := range map[string]string{
			"package.json":          `{"name":"@jmylchreest/aide-plugin"}`,
			"src/opencode/index.ts": "",
			"src/cli/index.ts":      "",
		} {
			path := filepath.Join(root, build, file)
			if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(body), 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
	check := func(launcher, plugin, build string, want doctor.Level) {
		t.Helper()
		cmd := []any{launcher, filepath.Join(root, build, "src/cli/index.ts"), "mcp"}
		files := []settings{{layer: "project", path: filepath.Join(root, "opencode.json"), data: object{
			"plugin": []any{plugin},
			"mcp":    object{"servers": object{"aide": object{"type": "local", "command": cmd}}},
		}}}
		r := openMCP(files)
		if r.Level != want {
			t.Errorf("launcher %q, plugin %q and build %q: got %+v, want %s", launcher, plugin, build, r, want)
		}
		assertPrivatePins(t, r, "build-")
	}
	for _, launcher := range []string{"bun", filepath.Join(root, "bin", "bun"), "bun.exe", filepath.Join(root, "Bun Install", "bun.exe")} {
		check(launcher, "./build-a/src/opencode/index.ts", "build-a", doctor.OK)
		check(launcher, "./build-a", "build-b", doctor.Warning)
	}
	check("other-bun", "./build-a", "build-b", doctor.OK)
	if err := os.Symlink(filepath.Join(root, "build-a"), filepath.Join(root, "alias")); err == nil {
		check("bun", "./alias", "build-a", doctor.OK)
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
	if localPluginRoot(dir, dir) == "" || localPluginRoot("./missing.ts", dir) != "" {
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
