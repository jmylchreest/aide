package harness

import (
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/jmylchreest/aide/aide/pkg/doctor"
)

var release = regexp.MustCompile(`^(?:latest|[0-9]+\.[0-9]+\.[0-9]+(?:[-+][0-9a-zA-Z.+-]+)?)$`)

func (pins pinSet) openCodePin(spec, dir string) string {
	if spec == aidePackage {
		pins[spec] = struct{}{}
		return "unpinned"
	}
	if v, ok := strings.CutPrefix(spec, aidePackage+"@"); ok {
		pins[spec] = struct{}{}
		if release.MatchString(v) {
			return v
		}
		return "custom"
	}
	if root := localPluginRoot(spec, dir); root != "" {
		pins[root] = struct{}{}
		return "local"
	}
	return ""
}

// The installer accepts V1 entry files and V2 package roots. Recognize a
// local install by its package manifest without importing any plugin code.
func localPluginRoot(spec, dir string) string {
	if strings.HasPrefix(spec, "file:") {
		u, err := url.Parse(spec)
		if err != nil || u.Host != "" {
			return ""
		}
		spec = filepath.FromSlash(u.Path)
		if len(spec) > 1 && filepath.VolumeName(spec[1:]) != "" {
			spec = spec[1:]
		}
	}
	spec = filepath.ToSlash(spec)
	if strings.HasPrefix(spec, "./") || strings.HasPrefix(spec, "../") {
		spec = filepath.Join(dir, spec)
	}
	if !filepath.IsAbs(spec) {
		return ""
	}
	spec, err := filepath.EvalSymlinks(spec)
	if err != nil {
		return ""
	}
	st, err := os.Stat(spec)
	if err != nil || (!st.IsDir() && !st.Mode().IsRegular()) {
		return ""
	}
	if !st.IsDir() {
		spec = filepath.Dir(spec)
	}
	for range 5 {
		if obj, ok := readSettings(filepath.Join(spec, "package.json")); ok {
			if obj["name"] == aidePackage {
				return spec
			}
			break
		}
		spec = filepath.Dir(spec)
	}
	return ""
}

func pluginPins(files []settings, pins pinSet) observations {
	o := observations{}
	for _, s := range files {
		for _, key := range []string{"plugin", "plugins"} {
			if entries, present := s.data[key]; present && array(entries) == nil {
				o[s.layer+"."+key] = "invalid"
			}
			for _, entry := range array(s.data[key]) {
				spec := text(entry)
				if parts := array(entry); len(parts) > 0 {
					spec = text(parts[0])
				}
				if obj := table(entry); obj != nil {
					spec = text(obj["package"])
				}
				if version := pins.openCodePin(spec, filepath.Dir(s.path)); version != "" {
					o.record(s.layer+"."+key, version)
				}
			}
		}
	}
	return o
}

func openPlugin(files []settings) doctor.Result {
	pins := pinSet{}
	plugins := pluginPins(files, pins)
	r := plugins.result("OpenCode plugin")
	if len(pins) > 1 {
		r.Level = doctor.Warning
		r.Action = "Compare the OpenCode plugin pins and local builds across settings."
	} else if r.Level == doctor.OK && plugins.has("unpinned") {
		r.Level = doctor.Info
		r.Action = "Use a released installer to pin the OpenCode plugin version."
	}
	return r
}

func invalidSwitch(entry object, key string) bool {
	v, present := entry[key]
	return present && v != true && v != false
}

func validCommand(cmd []any) bool {
	return len(cmd) > 0 && strings.TrimSpace(text(cmd[0])) != "" && !slices.ContainsFunc(cmd, func(v any) bool { _, ok := v.(string); return !ok })
}

func openLauncher(cmd []any, dir string, pins pinSet) string {
	if len(cmd) == 0 {
		return "enabled"
	}
	if spec := launcherPackage(text(cmd[0]), cmd[1:]); spec != "" {
		return pins.openCodePin(spec, dir)
	}
	exe := filepath.Base(text(cmd[0]))
	if len(cmd) == 3 && (exe == "bun" || exe == "bun.exe") && cmd[2] == "mcp" &&
		strings.HasSuffix(filepath.ToSlash(text(cmd[1])), "/src/cli/index.ts") {
		root := localPluginRoot(text(cmd[1]), dir)
		if root == "" {
			return "invalid"
		}
		pins[root] = struct{}{}
		return "local"
	}
	return "enabled"
}

func openEntries(mcp object, dir string, pins pinSet) observations {
	entries := observations{}
	for _, key := range []string{"legacy", "native"} {
		servers := mcp
		if key == "native" {
			servers = table(mcp["servers"])
			_, hasFlag := servers["enabled"].(bool)
			if servers["type"] == "local" || servers["type"] == "remote" || hasFlag {
				continue
			}
		}
		value, ok := servers["aide"]
		if !ok {
			continue
		}
		entry := table(value)
		raw, hasCommand := entry["command"]
		cmd := array(raw)
		switch {
		case invalidSwitch(entry, "enabled") || invalidSwitch(entry, "disabled"):
			entries[key] = "invalid"
		case value == false || entry["enabled"] == false || entry["disabled"] == true:
			entries[key] = "disabled"
		case entry["type"] == "remote" && strings.TrimSpace(text(entry["url"])) == "":
			entries[key] = "invalid"
		case entry == nil || (hasCommand || entry["type"] == "local") && !validCommand(cmd):
			entries[key] = "invalid"
		default:
			entries[key] = openLauncher(cmd, dir, pins)
		}
	}
	return entries
}

func openMCP(files []settings) doctor.Result {
	o := observations{}
	pins := pinSet{}
	for _, s := range files {
		if invalidTable(s.data, "mcp") {
			o[s.layer] = "invalid"
		}
		for key, value := range openEntries(table(s.data["mcp"]), filepath.Dir(s.path), pins) {
			o[s.layer+"."+key] = value
		}
	}
	r := o.result("OpenCode MCP")
	if o.has("invalid") {
		r.Action = "Check the OpenCode MCP registration. Enabled local servers need a command array and remote servers need a URL."
	}
	if r.Level != doctor.OK {
		return r
	}
	plugins := pluginPins(files, pins)
	if len(plugins) == 0 {
		r.Level = doctor.Warning
		r.Action = "MCP is registered without a detected plugin. Check whether another harness synced this entry."
		return r
	}
	if len(pins) > 1 || plugins.has("invalid") || plugins.has("conflict") {
		r.Level = doctor.Warning
		r.Action = "Compare the OpenCode plugin and MCP pins or local builds before restarting sessions."
	} else if o.has("unpinned") {
		r.Level = doctor.Info
		r.Action = "Pin the MCP launcher to the same release as the OpenCode plugin."
	}
	return r
}
