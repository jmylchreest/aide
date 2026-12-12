package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

// Only report registration evidence. A config entry cannot establish that an
// assistant is running or that it has loaded the plugin.
func (r *doctorReport) integrations(source string) {
	home, err := os.UserHomeDir()
	if err != nil {
		r.add("integrations", "warning", "Cannot locate user configuration", "Check your home directory.")
		return
	}
	codex := os.Getenv("CODEX_HOME")
	if codex == "" {
		codex = filepath.Join(home, ".codex")
	}
	xdg := os.Getenv("XDG_CONFIG_HOME")
	if xdg == "" {
		xdg = filepath.Join(home, ".config")
	}
	claude := os.Getenv("CLAUDE_CONFIG_DIR")
	if claude == "" {
		claude = filepath.Join(home, ".claude")
	}
	r.registration("codex", "SessionStart hook", codexHook,
		filepath.Join(codex, "hooks.json"), filepath.Join(source, ".codex", "hooks.json"))
	r.registration("opencode", "enabled MCP entry", openCodeMCP,
		filepath.Join(xdg, "opencode", "opencode.json"), filepath.Join(source, "opencode.json"))
	r.registration("claude", "enabled plugin", claudePlugin,
		filepath.Join(claude, "settings.json"), filepath.Join(source, ".claude", "settings.json"), filepath.Join(source, ".claude", "settings.local.json"))
}

func (r *doctorReport) registration(id, kind string, matches func(map[string]any) bool, paths ...string) {
	var found []string
	seen := map[string]bool{}
	for _, path := range paths {
		if seen[path] {
			continue
		}
		seen[path] = true
		st, err := os.Stat(path)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil || !st.Mode().IsRegular() || st.Size() > 4<<20 {
			r.add(id, "warning", "Cannot inspect "+path, "Check file type, size and permissions.")
			continue
		}
		data, err := os.ReadFile(path)
		var obj map[string]any
		if err != nil || json.Unmarshal(data, &obj) != nil || obj == nil {
			r.add(id, "warning", "Cannot read JSON in "+path, "Check the assistant configuration.")
			continue
		}
		if matches(obj) {
			found = append(found, path)
		}
	}
	if len(found) == 0 {
		if _, err := exec.LookPath(id); err == nil {
			action := "Check the enabled plugins in Claude Code."
			if id != "claude" {
				action = "Run bunx @jmylchreest/aide-plugin@latest status " + id + " to check registration."
			}
			r.add(id, "info", "No "+kind+" for Aide detected in JSON settings", action)
		}
		return
	}
	if id == "codex" && len(found) > 1 {
		r.add(id, "warning", "Aide SessionStart hooks in both user and project settings", "Check for duplicate hooks in "+strings.Join(found, " and "))
		return
	}
	r.add(id, "ok", "Found "+kind+" in "+strings.Join(found, ", "), "")
}

// Recognise the global executable, bunx package and quoted development
// launcher. A reference to aide-plugin in another command is insufficient.
var codexSessionStart = regexp.MustCompile(`(?:^|[/\\ \t"'])(?:aide-plugin(?:@[^ \t"']+)?|src[/\\]cli[/\\]index\.ts)["']?\s+hook\s+session-start(?:\s|$)`)

func codexHook(obj map[string]any) bool {
	hooks, _ := obj["hooks"].(map[string]any)
	groups, _ := hooks["SessionStart"].([]any)
	for _, group := range groups {
		m, _ := group.(map[string]any)
		commands, _ := m["hooks"].([]any)
		for _, entry := range commands {
			h, _ := entry.(map[string]any)
			cmd, _ := h["command"].(string)
			if codexSessionStart.MatchString(cmd) {
				return true
			}
		}
	}
	return false
}

func openCodeMCP(obj map[string]any) bool {
	mcp, _ := obj["mcp"].(map[string]any)
	servers, _ := mcp["servers"].(map[string]any)
	for _, entries := range []map[string]any{mcp, servers} {
		entry, ok := entries["aide"].(map[string]any)
		if ok && entry["enabled"] != false && entry["disabled"] != true {
			return true
		}
	}
	return false
}

func claudePlugin(obj map[string]any) bool {
	plugins, _ := obj["enabledPlugins"].(map[string]any)
	for key, enabled := range plugins {
		if enabled == true && strings.HasPrefix(key, "aide@") {
			return true
		}
	}
	return false
}
