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
