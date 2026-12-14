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

const aidePackage = "@jmylchreest/aide-plugin"

var release = regexp.MustCompile(`^(?:latest|[0-9]+\.[0-9]+\.[0-9]+(?:[-+][0-9a-zA-Z.+-]+)?)$`)

func pin(spec string) string {
	if spec == aidePackage {
		return "unpinned"
	}
	if v, ok := strings.CutPrefix(spec, aidePackage+"@"); ok {
		if release.MatchString(v) {
			return v
		}
		return "custom"
	}
	return ""
}

// The installer accepts V1 entry files and V2 package roots. Recognize a
// local install by its package manifest without importing any plugin code.
func localPlugin(spec, dir string) bool {
	if strings.HasPrefix(spec, "file:") {
		u, err := url.Parse(spec)
		if err != nil || u.Host != "" {
			return false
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
		return false
	}
	st, err := os.Stat(spec)
	if err != nil || (!st.IsDir() && !st.Mode().IsRegular()) {
		return false
	}
	if !st.IsDir() {
		spec = filepath.Dir(spec)
	}
	for range 5 {
		if obj, ok := readSettings(filepath.Join(spec, "package.json")); ok {
			return obj["name"] == aidePackage
		}
		spec = filepath.Dir(spec)
	}
	return false
}

func pluginPins(files []settings) observations {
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
				version := pin(spec)
				if version == "" && localPlugin(spec, filepath.Dir(s.path)) {
					version = "local"
				}
				if version != "" {
					o.record(s.layer+"."+key, version)
				}
			}
		}
	}
	return o
}

func openPlugin(files []settings) doctor.Result {
	return pluginPins(files).result("OpenCode plugin")
}

func invalidSwitch(entry object, key string) bool {
	v, present := entry[key]
	return present && v != true && v != false
}

func validCommand(cmd []any) bool {
	return len(cmd) > 0 && text(cmd[0]) != "" && !slices.ContainsFunc(cmd, func(v any) bool { _, ok := v.(string); return !ok })
}

func openEntries(mcp object) observations {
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
		case entry == nil || hasCommand && !validCommand(cmd):
			entries[key] = "invalid"
		default:
			entries[key] = "enabled"

			if len(cmd) >= 3 && text(cmd[len(cmd)-1]) == "mcp" {
				if v := pin(text(cmd[len(cmd)-2])); v != "" && (text(cmd[0]) == "bunx" || text(cmd[0]) == "npx") {
					entries[key] = v
				} else if text(cmd[0]) == "bun" && strings.HasSuffix(filepath.ToSlash(text(cmd[1])), "/src/cli/index.ts") {
					entries[key] = "local"
				}
			}
		}
	}
	return entries
}

func openMCP(files []settings) doctor.Result {
	o := observations{}
	for _, s := range files {
		if invalidTable(s.data, "mcp") {
			o[s.layer] = "invalid"
		}
		for key, value := range openEntries(table(s.data["mcp"])) {
			o[s.layer+"."+key] = value
		}
	}
	r := o.result("OpenCode MCP")
	if r.Level != doctor.OK {
		return r
	}
	plugins := pluginPins(files)
	if len(plugins) == 0 {
		r.Level = doctor.Warning
		r.Action = "MCP is registered without a detected plugin. Check whether another harness synced this entry."
		return r
	}
	for _, v := range o {
		for _, p := range plugins {
			if v != "enabled" && v != p {
				r.Level = doctor.Warning
				r.Action = "Compare the OpenCode plugin and MCP pins before restarting sessions."
			}
		}
	}
	return r
}
