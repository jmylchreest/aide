// Package harness reads assistant configuration without loading a plugin,
// executing launcher commands or assuming a running session uses those settings.
package harness

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/jmylchreest/aide/aide/pkg/anchor"
	"github.com/jmylchreest/aide/aide/pkg/doctor"
	"github.com/pelletier/go-toml/v2"
)

type object = map[string]any

type settings struct {
	layer, path string
	data        object
}

type assessment struct {
	name    string
	inspect func([]settings) doctor.Result
}

// Checks declares independent harnesses. Each settings snapshot is shared
// only within the current run, even when several checks examine the same file.
func Checks(source, host string) ([]doctor.Check, error) {
	var checks []doctor.Check
	for _, provider := range []struct {
		name  string
		tests []assessment
	}{
		{"codex", []assessment{{"hooks", codexHooks}, {"mcp", codexMCP}}},
		{"opencode", []assessment{{"plugin", openPlugin}, {"mcp", openMCP}}},
		{"claude", []assessment{{"plugin", claudePlugin}}},
	} {
		name := provider.name
		if host != "all" && host != name {
			continue
		}
		id := name + ".settings"
		checks = append(checks, doctor.Check{ID: id, Description: "Read " + name + " user and project settings", Run: func(context.Context, doctor.Inputs) doctor.Result { return snapshot(source, name) }})
		for _, test := range provider.tests {
			checks = append(checks, doctor.Check{ID: name + "." + test.name, Description: "Inspect " + name + " " + test.name + " registration", Requires: []string{id}, Run: func(_ context.Context, in doctor.Inputs) doctor.Result {
				r := test.inspect(in[id].Evidence.([]settings))
				if in[id].Level == doctor.Warning && r.Level != doctor.Warning {
					r.Level = doctor.Info
					r.Message += " (incomplete settings)"
				}
				if r.Fields == nil {
					r.Fields = map[string]string{}
				}
				r.Fields["harness"] = name
				return r
			}})
		}
	}
	if len(checks) == 0 {
		return nil, fmt.Errorf("unknown harness %q", host)
	}
	return checks, nil
}

func userDir(name string) string {
	home, _ := os.UserHomeDir()
	configDir := func(key, fallback string) string {
		if value := os.Getenv(key); value != "" {
			return value
		}
		if home == "" {
			return ""
		}
		return filepath.Join(home, fallback)
	}
	switch name {
	case "codex":
		return configDir("CODEX_HOME", ".codex")
	case "opencode":
		if dir := configDir("XDG_CONFIG_HOME", ".config"); dir != "" {
			return filepath.Join(dir, "opencode")
		}
	case "claude":
		return configDir("CLAUDE_CONFIG_DIR", ".claude")
	}
	return ""
}

func candidates(source, name, user string) []settings {
	var paths []settings
	add := func(layer, dir string) {
		switch name {
		case "codex":
			for _, file := range []string{"config.toml", "hooks.json"} {
				paths = append(paths, settings{layer: layer, path: filepath.Join(dir, file)})
			}
		case "opencode":
			paths = append(paths, settings{layer: layer, path: filepath.Join(dir, "opencode.json")})
		case "claude":
			paths = append(paths, settings{layer: layer, path: filepath.Join(dir, "settings.json")})
			if layer != "user" {
				paths = append(paths, settings{layer: layer + ".local", path: filepath.Join(dir, "settings.local.json")})
			}
		}
	}
	if user != "" {
		add("user", user)
	}
	project := func(layer, dir string) {
		if dir == "" {
			return
		}
		if name != "opencode" {
			dir = filepath.Join(dir, "."+name)
		}
		add(layer, dir)
	}
	project("project", source)
	// The installer writes relative to cwd. Never import an unrelated cwd
	// when the caller directs doctor at another project.
	if cwd, err := os.Getwd(); err == nil && nestedDirectory(source, cwd) {
		project("cwd", cwd)
	}
	return paths
}

// A parent store can contain independent repositories. Only include the
// installer directory if walking up reaches the checkout before another VCS.
func nestedDirectory(source, cwd string) bool {
	if source == "" {
		return false
	}
	root, dir := anchor.RealPath(source), anchor.RealPath(cwd)
	if root == dir || !anchor.Contains(root, dir) {
		return false
	}
	for dir != root {
		if marker, _ := anchor.ClassifyDir(dir); marker != "" && marker != ".aide" {
			return false
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return false
		}
		dir = parent
	}
	return true
}

func snapshot(source, name string) doctor.Result {
	var files []settings
	var seen []os.FileInfo
	var failed []string
	fields := map[string]string{"harness": name}
	user := userDir(name)
	if user == "" {
		failed = append(failed, "user home")
	}
	for _, s := range candidates(source, name, user) {
		st, err := os.Stat(s.path)
		if os.IsNotExist(err) {
			// A dangling settings link is a broken registration, not a missing profile.
			if _, linkErr := os.Lstat(s.path); os.IsNotExist(linkErr) {
				continue
			}
		}
		if err == nil && slices.ContainsFunc(seen, func(prev os.FileInfo) bool { return os.SameFile(st, prev) }) {
			continue
		}
		fields[s.layer+"."+filepath.Base(s.path)] = s.path
		if err != nil || !st.Mode().IsRegular() {
			failed = append(failed, s.path)
			continue
		}
		seen = append(seen, st)
		data, ok := readSettings(s.path)
		if !ok {
			failed = append(failed, s.path)
			continue
		}
		s.data = data
		files = append(files, s)
	}
	r := doctor.Result{Level: doctor.Info, Message: fmt.Sprintf("Read %d settings files", len(files)), Evidence: files, Fields: fields}
	if len(failed) > 0 {
		r.Level = doctor.Warning
		r.Message = "Cannot inspect " + strings.Join(failed, ", ")
		r.Action = "Check syntax, size and permissions."
	}
	return r
}

func readSettings(path string) (object, bool) {
	const limit = 4 << 20
	st, err := os.Stat(path)
	if err != nil || !st.Mode().IsRegular() || st.Size() > limit {
		return nil, false
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, false
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || len(b) > limit {
		return nil, false
	}
	var obj object
	if filepath.Ext(path) == ".toml" {
		err = toml.Unmarshal(b, &obj)
	} else {
		err = json.Unmarshal(b, &obj)
	}
	return obj, err == nil && obj != nil
}

func table(v any) object { m, _ := v.(object); return m }
func array(v any) []any  { a, _ := v.([]any); return a }
func text(v any) string  { s, _ := v.(string); return s }

const aidePackage = "@jmylchreest/aide-plugin"

// Compare full package specs and resolved roots privately. Findings only
// contain normalized labels, never the keys of this set.
type pinSet map[string]struct{}

// Recognize the package operand of a bunx/npx MCP launcher without
// evaluating commands or searching arbitrary arguments for package names.
func launcherPackage(command string, args []any) string {
	switch filepath.Base(command) {
	case "bunx", "npx", "bunx.exe", "bunx.cmd", "npx.exe", "npx.cmd":
	default:
		return ""
	}
	if len(args) < 2 || args[len(args)-1] != "mcp" {
		return ""
	}
	for _, arg := range args[:len(args)-2] {
		if !strings.HasPrefix(text(arg), "-") {
			return "" // Another package or script precedes the Aide argument.
		}
	}
	spec := text(args[len(args)-2])
	if spec == aidePackage || strings.HasPrefix(spec, aidePackage+"@") {
		return spec
	}
	return ""
}

// Record only normalized states, never raw settings, commands or arguments.
type observations map[string]string

// Preserve disagreements even when multiple entries share a layer.
// Never expose marketplace names or rely on Go map iteration order.
func (o observations) record(key, state string) {
	if previous, ok := o[key]; ok && state != previous {
		state = "conflict"
	}
	o[key] = state
}

func (o observations) has(state string) bool {
	for _, value := range o {
		if value == state {
			return true
		}
	}
	return false
}

func invalidTable(o object, key string) bool {
	v, ok := o[key]
	return ok && table(v) == nil
}

func (o observations) result(kind string) doctor.Result {
	r := doctor.Result{Level: doctor.Info, Message: "No " + kind + " detected", Fields: o}
	if len(o) == 0 {
		return r
	}
	labels := make([]string, 0, len(o))
	var first string
	conflict := false
	for layer, value := range o {
		labels = append(labels, layer+" "+value)
		if first == "" {
			first = value
		}
		if first != value {
			conflict = true
		}
	}
	slices.Sort(labels)
	r.Message = kind + " (" + strings.Join(labels, ", ") + ")"
	switch {
	case conflict || first == "conflict":
		r.Level = doctor.Warning
		r.Action = "Review conflicting settings and launcher versions."
	case first == "disabled":
		r.Level = doctor.Info
	case first == "invalid":
		r.Level = doctor.Warning
		r.Action = "Check the registration format."
	default:
		r.Level = doctor.OK
	}
	return r
}

func claudePlugin(files []settings) doctor.Result {
	o := observations{}
	for _, s := range files {
		if invalidTable(s.data, "enabledPlugins") {
			o[s.layer] = "invalid"
		}
		for key, enabled := range table(s.data["enabledPlugins"]) {
			if strings.HasPrefix(key, "aide@") {
				o.record(s.layer, toggle(enabled))
			}
		}
	}
	return o.result("Claude Code plugin")
}

func toggle(v any) string {
	switch v {
	case true:
		return "enabled"
	case false:
		return "disabled"
	default:
		return "invalid"
	}
}
