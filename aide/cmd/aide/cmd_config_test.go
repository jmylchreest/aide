package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/jmylchreest/aide/aide/pkg/config"
)

// isolateHome points HOME (and USERPROFILE on Windows) at a fresh temp dir so a
// test that triggers a config load sees an empty global ~/.aide/config/aide.json
// rather than the developer's real one. buildKoanf reads the global file on
// every Load/Resolve, so without this any such test would be non-hermetic.
func isolateHome(t *testing.T) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	if runtime.GOOS == "windows" {
		t.Setenv("USERPROFILE", home)
	}
}

// newConfigProject returns a dbPath whose derived project root is an empty temp
// dir. The config subcommands never open the database — they read/write only
// .aide/config/aide.json — so no backend or memory.db is created here. It also
// isolates HOME so the resolved config never reads the developer's real global
// file (buildKoanf layers ~/.aide/config/aide.json on every load).
func newConfigProject(t *testing.T) (dbPath, root string) {
	t.Helper()
	isolateHome(t)
	root = t.TempDir()
	// store.ProjectRootFromDB(dbPath) strips three path segments, so this dbPath maps back
	// to root: <root>/.aide/memory/memory.db.
	return filepath.Join(root, ".aide", "memory", "memory.db"), root
}

// readRawConfig returns the parsed aide.json for a project root, or nil when the
// file is absent.
func readRawConfig(t *testing.T, root string) map[string]any {
	t.Helper()
	data, err := os.ReadFile(config.FilePath(root))
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		t.Fatalf("reading config: %v", err)
	}
	var m map[string]any
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatalf("parsing config: %v", err)
	}
	return m
}

func TestConfigSetScalarPtrBool(t *testing.T) {
	dbPath, root := newConfigProject(t)

	if err := cmdConfigSet(dbPath, []string{"share.decisions.export", "false"}); err != nil {
		t.Fatalf("set: %v", err)
	}

	// File must carry a real nested bool, not a string.
	m := readRawConfig(t, root)
	share := m["share"].(map[string]any)
	dec := share["decisions"].(map[string]any)
	if v, ok := dec["export"].(bool); !ok || v {
		t.Fatalf("export = %#v, want bool false", dec["export"])
	}

	// Reload through Load: the accessor must now report export OFF.
	cfg, err := config.Load(root)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Share.DecisionExportEnabled() {
		t.Error("after set false, DecisionExportEnabled() should be false")
	}
}

func TestConfigSetListMultiArgAndCommaIdentical(t *testing.T) {
	want := []string{"scope:global", "session:*"}

	for _, form := range [][]string{
		{"scope:global", "session:*"}, // multi-arg
		{"scope:global,session:*"},    // single comma-joined arg
	} {
		dbPath, root := newConfigProject(t)
		args := append([]string{"share.memories.export_filter.exclude"}, form...)
		if err := cmdConfigSet(dbPath, args); err != nil {
			t.Fatalf("set %v: %v", form, err)
		}

		// File must store a JSON array of strings.
		m := readRawConfig(t, root)
		exclude := dig(t, m, "share", "memories", "export_filter", "exclude")
		arr, ok := exclude.([]any)
		if !ok {
			t.Fatalf("exclude is %T, want []any", exclude)
		}
		got := make([]string, len(arr))
		for i, e := range arr {
			got[i] = e.(string)
		}
		if strings.Join(got, ",") != strings.Join(want, ",") {
			t.Errorf("form %v stored %v, want %v", form, got, want)
		}

		// Reload: resolved exclude must match.
		cfg, err := config.Load(root)
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		resolved := cfg.Share.MemoryExportFilter().Exclude
		if strings.Join(resolved, ",") != strings.Join(want, ",") {
			t.Errorf("form %v resolved exclude = %v, want %v", form, resolved, want)
		}
	}
}

func TestConfigSetListNoValuesClearsDefault(t *testing.T) {
	dbPath, root := newConfigProject(t)

	if err := cmdConfigSet(dbPath, []string{"share.memories.export_filter.exclude"}); err != nil {
		t.Fatalf("set: %v", err)
	}

	// File must store an explicit empty array.
	m := readRawConfig(t, root)
	exclude := dig(t, m, "share", "memories", "export_filter", "exclude")
	arr, ok := exclude.([]any)
	if !ok || len(arr) != 0 {
		t.Fatalf("exclude = %#v, want empty []any", exclude)
	}

	// Reload: the explicit [] clears the defaulted exclude list.
	cfg, err := config.Load(root)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got := cfg.Share.MemoryExportFilter().Exclude; len(got) != 0 {
		t.Errorf("resolved exclude = %v, want empty", got)
	}
}

func TestConfigUnsetRevertsToDefault(t *testing.T) {
	dbPath, root := newConfigProject(t)

	if err := cmdConfigSet(dbPath, []string{"share.decisions.export", "false"}); err != nil {
		t.Fatalf("set: %v", err)
	}
	if err := cmdConfigUnset(dbPath, []string{"share.decisions.export"}); err != nil {
		t.Fatalf("unset: %v", err)
	}

	// The leaf and its now-empty parents must be pruned from the file.
	m := readRawConfig(t, root)
	if _, ok := m["share"]; ok {
		t.Errorf("share section should be pruned after unset, got %#v", m["share"])
	}

	// Reload: the accessor reverts to its true default.
	cfg, err := config.Load(root)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !cfg.Share.DecisionExportEnabled() {
		t.Error("after unset, DecisionExportEnabled() should revert to the true default")
	}
}

func TestConfigGetResolvedValue(t *testing.T) {
	dbPath, root := newConfigProject(t)
	if err := cmdConfigSet(dbPath, []string{"mode", "autopilot"}); err != nil {
		t.Fatalf("set: %v", err)
	}
	out := captureStdout(t, func() {
		if err := cmdConfigGet(dbPath, []string{"mode"}); err != nil {
			t.Fatalf("get: %v", err)
		}
	})
	if strings.TrimSpace(out) != "autopilot" {
		t.Errorf("get mode = %q, want autopilot", strings.TrimSpace(out))
	}
	_ = root
}

func TestConfigGetPtrBoolDefault(t *testing.T) {
	dbPath, _ := newConfigProject(t)
	// Nothing set: decisions.export defaults to true via the accessor, even
	// though it never appears in any source.
	out := captureStdout(t, func() {
		if err := cmdConfigGet(dbPath, []string{"share.decisions.export"}); err != nil {
			t.Fatalf("get: %v", err)
		}
	})
	if strings.TrimSpace(out) != "true" {
		t.Errorf("get share.decisions.export = %q, want true", strings.TrimSpace(out))
	}
}

func TestConfigGetRespectGitignoreDefault(t *testing.T) {
	dbPath, _ := newConfigProject(t)
	// Nothing set: the gitignore layer is on, so `config get` must say true
	// rather than the nil *bool's zero value.
	out := captureStdout(t, func() {
		if err := cmdConfigGet(dbPath, []string{"code.respect_gitignore"}); err != nil {
			t.Fatalf("get: %v", err)
		}
	})
	if strings.TrimSpace(out) != "true" {
		t.Errorf("get code.respect_gitignore = %q, want true", strings.TrimSpace(out))
	}
}

// TestPtrBoolDefaultsCoverSchema guards the hand-maintained switch in
// ptrBoolDefault against the reflection-driven schema. A *bool leaf missing
// from the switch reports false for an unset key, which is wrong for every
// *bool whose default is on — the exact bug adding code.respect_gitignore hit.
func TestPtrBoolDefaultsCoverSchema(t *testing.T) {
	known := map[string]bool{}
	for _, k := range ptrBoolKeys {
		known[k] = true
	}

	for _, fi := range config.Schema() {
		if fi.Kind != config.KindPtrBool {
			continue
		}
		if !known[fi.Key] {
			t.Errorf("*bool key %q has no case in ptrBoolDefault — unset reads as false", fi.Key)
		}
	}

	for _, k := range ptrBoolKeys {
		if _, ok := config.Lookup(k); !ok {
			t.Errorf("ptrBoolKeys lists %q, which is not in the config schema", k)
		}
	}
}

func TestConfigShowAllHumanAndJSON(t *testing.T) {
	dbPath, root := newConfigProject(t)
	if err := cmdConfigSet(dbPath, []string{"share.decisions.export", "false"}); err != nil {
		t.Fatalf("set: %v", err)
	}

	// Human --all: representative keys with values and a source column.
	human := captureStdout(t, func() {
		if err := cmdConfigShow(dbPath, []string{"--all"}); err != nil {
			t.Fatalf("show --all: %v", err)
		}
	})
	for _, want := range []string{"share.decisions.export", "cleanup.observe_max_age", "index_workers", "mode", "context.injection_token_budget"} {
		if !strings.Contains(human, want) {
			t.Errorf("show --all output missing key %q\n%s", want, human)
		}
	}
	if strings.Contains(human, "memory.injection_token_budget") {
		t.Error("show --all should list the context budget only once under its canonical name")
	}
	if !strings.Contains(human, "file") {
		t.Error("show --all should mark the set key's source as file")
	}

	// JSON --all parses into the stable view shape.
	jsonOut := captureStdout(t, func() {
		if err := cmdConfigShow(dbPath, []string{"--all", "--json"}); err != nil {
			t.Fatalf("show --all --json: %v", err)
		}
	})
	var views []configKeyView
	if err := json.Unmarshal([]byte(jsonOut), &views); err != nil {
		t.Fatalf("--all --json not valid JSON: %v\n%s", err, jsonOut)
	}
	found := false
	for _, v := range views {
		if v.Key == "share.decisions.export" {
			found = true
			if v.Source != "file" {
				t.Errorf("share.decisions.export source = %q, want file", v.Source)
			}
			if b, ok := v.Value.(bool); !ok || b {
				t.Errorf("share.decisions.export value = %#v, want false", v.Value)
			}
		}
	}
	if !found {
		t.Error("--all --json missing share.decisions.export")
	}
	_ = root
}

func TestConfigShowJSONMarshalsResolvedConfig(t *testing.T) {
	dbPath, _ := newConfigProject(t)
	out := captureStdout(t, func() {
		if err := cmdConfigShow(dbPath, []string{"--json"}); err != nil {
			t.Fatalf("show --json: %v", err)
		}
	})
	var cfg config.Config
	if err := json.Unmarshal([]byte(out), &cfg); err != nil {
		t.Fatalf("show --json not valid Config JSON: %v\n%s", err, out)
	}
}

func TestConfigPathPrintsFile(t *testing.T) {
	dbPath, root := newConfigProject(t)
	out := captureStdout(t, func() {
		if err := cmdConfigPath(dbPath, nil); err != nil {
			t.Fatalf("path: %v", err)
		}
	})
	want := config.FilePath(root)
	if strings.TrimSpace(out) != want {
		t.Errorf("path = %q, want %q", strings.TrimSpace(out), want)
	}
}

func TestConfigUnknownKeyErrors(t *testing.T) {
	dbPath, _ := newConfigProject(t)
	for _, fn := range []func() error{
		func() error { return cmdConfigSet(dbPath, []string{"nope.key", "x"}) },
		func() error { return cmdConfigGet(dbPath, []string{"nope.key"}) },
		func() error { return cmdConfigUnset(dbPath, []string{"nope.key"}) },
	} {
		if err := fn(); err == nil {
			t.Error("expected error for unknown key")
		} else if !strings.Contains(err.Error(), "unknown config key") {
			t.Errorf("error = %v, want unknown config key message", err)
		}
	}
}

func TestConfigSetBadBoolErrors(t *testing.T) {
	dbPath, _ := newConfigProject(t)
	err := cmdConfigSet(dbPath, []string{"share.decisions.export", "maybe"})
	if err == nil {
		t.Fatal("expected error for non-bool value")
	}
	if !strings.Contains(err.Error(), "invalid bool") {
		t.Errorf("error = %v, want invalid bool message", err)
	}
}

func TestConfigSetCreatesDirAndFile(t *testing.T) {
	dbPath, root := newConfigProject(t)
	// Confirm the config file does not exist yet.
	if _, err := os.Stat(config.FilePath(root)); !os.IsNotExist(err) {
		t.Fatalf("config file should not exist yet, stat err = %v", err)
	}
	if err := cmdConfigSet(dbPath, []string{"mode", "plan"}); err != nil {
		t.Fatalf("set: %v", err)
	}
	if _, err := os.Stat(config.FilePath(root)); err != nil {
		t.Fatalf("config file should exist after set: %v", err)
	}
	if m := readRawConfig(t, root); m["mode"] != "plan" {
		t.Errorf("mode = %#v, want plan", m["mode"])
	}
}

func TestConfigSetEnvOverrideNote(t *testing.T) {
	dbPath, _ := newConfigProject(t)
	t.Setenv("AIDE_MODE", "autopilot")
	out := captureStdout(t, func() {
		if err := cmdConfigSet(dbPath, []string{"mode", "plan"}); err != nil {
			t.Fatalf("set: %v", err)
		}
	})
	if !strings.Contains(out, "overridden by env AIDE_MODE") {
		t.Errorf("set output should note the env override, got %q", out)
	}
}

// readGlobalConfig returns the parsed global ~/.aide/config/aide.json (under the
// isolated HOME), or nil when it is absent.
func readGlobalConfig(t *testing.T) map[string]any {
	t.Helper()
	path := config.GlobalFilePath()
	if path == "" {
		t.Fatal("GlobalFilePath() empty; isolateHome must run first")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		t.Fatalf("reading global config: %v", err)
	}
	var m map[string]any
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatalf("parsing global config: %v", err)
	}
	return m
}

func TestConfigSetGlobalWritesGlobalNotProject(t *testing.T) {
	dbPath, root := newConfigProject(t)

	if err := cmdConfigSet(dbPath, []string{"--global", "mode", "plan"}); err != nil {
		t.Fatalf("set --global: %v", err)
	}

	// The global file carries the value...
	gm := readGlobalConfig(t)
	if gm == nil || gm["mode"] != "plan" {
		t.Fatalf("global mode = %#v, want plan", gm["mode"])
	}
	// ...and the project file is untouched (never created).
	if _, err := os.Stat(config.FilePath(root)); !os.IsNotExist(err) {
		t.Errorf("project config should not exist after set --global, stat err = %v", err)
	}

	// Resolved Load reflects the global value (no project override, no env).
	cfg, err := config.Load(root)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Mode != "plan" {
		t.Errorf("resolved mode = %q, want plan from global", cfg.Mode)
	}
}

func TestConfigUnsetGlobalRemovesFromGlobal(t *testing.T) {
	dbPath, _ := newConfigProject(t)

	if err := cmdConfigSet(dbPath, []string{"--global", "mode", "plan"}); err != nil {
		t.Fatalf("set --global: %v", err)
	}
	if err := cmdConfigUnset(dbPath, []string{"--global", "mode"}); err != nil {
		t.Fatalf("unset --global: %v", err)
	}

	gm := readGlobalConfig(t)
	if gm != nil {
		if _, ok := gm["mode"]; ok {
			t.Errorf("mode should be removed from global file, got %#v", gm)
		}
	}
}

func TestConfigPathGlobalPrintsGlobal(t *testing.T) {
	dbPath, root := newConfigProject(t)

	// Without --global: project path.
	projOut := captureStdout(t, func() {
		if err := cmdConfigPath(dbPath, nil); err != nil {
			t.Fatalf("path: %v", err)
		}
	})
	if got, want := strings.TrimSpace(projOut), config.FilePath(root); got != want {
		t.Errorf("path = %q, want project path %q", got, want)
	}

	// With --global: global path.
	globOut := captureStdout(t, func() {
		if err := cmdConfigPath(dbPath, []string{"--global"}); err != nil {
			t.Fatalf("path --global: %v", err)
		}
	})
	if got, want := strings.TrimSpace(globOut), config.GlobalFilePath(); got != want {
		t.Errorf("path --global = %q, want global path %q", got, want)
	}
}

func TestConfigInjectionTokenBudget(t *testing.T) {
	db, root := newConfigProject(t)
	prior := config.Get()
	t.Cleanup(func() { config.Set(prior) })
	const key = "context.injection_token_budget"
	const legacy = "memory.injection_token_budget"
	const env = "AIDE_CONTEXT_INJECTION_TOKEN_BUDGET"
	const legacyEnv = "AIDE_MEMORY_INJECTION_TOKEN_BUDGET"
	t.Setenv(env, "")
	t.Setenv(legacyEnv, "")
	check := func(want, source string) {
		t.Helper()
		for _, name := range []string{key, legacy} {
			out := captureStdout(t, func() {
				if err := cmdConfigGet(db, []string{name}); err != nil {
					t.Fatal(err)
				}
			})
			if strings.TrimSpace(out) != want {
				t.Fatalf("get %s under %s = %q, want %s", name, source, out, want)
			}
		}
		views, err := buildConfigKeyViews(root, mustLoad(t, root))
		if err != nil {
			t.Fatal(err)
		}
		for _, view := range views {
			if view.Key == key {
				if view.Source != source || view.Default != 8000 || formatValue(view.Value) != want {
					t.Fatalf("budget under %s: %+v", source, view)
				}
				return
			}
		}
		t.Fatal("missing context budget key")
	}
	check("8000", "default")
	if err := cmdConfigSet(db, []string{"--global", key, "3200"}); err != nil {
		t.Fatal(err)
	}
	check("3200", "global")
	// A project written by an older version still wins over a global setting.
	path := config.FilePath(root)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`{"memory":{"injection_token_budget":4200,"decay_enabled":false}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	check("4200", "file")
	if err := cmdConfigSet(db, []string{legacy, "0"}); err != nil {
		t.Fatal(err)
	}
	raw := readRawConfig(t, root)
	if dig(t, raw, "context", "injection_token_budget") != float64(0) ||
		dig(t, raw, "memory", "decay_enabled") != false || len(raw["memory"].(map[string]any)) != 1 {
		t.Fatalf("expected just the budget to move to context, got %v", raw)
	}
	for _, name := range []string{key, legacy} {
		for _, bad := range []string{"-1", "0.5", "none", "9007199254740992"} {
			if err := cmdConfigSet(db, []string{name, bad}); err == nil {
				t.Fatalf("%s accepted budget %q", name, bad)
			}
		}
	}
	check("0", "file")
	if err := cmdConfigUnset(db, []string{legacy}); err != nil {
		t.Fatal(err)
	}
	check("3200", "global")
	// Unsetting both spellings must not re-expose a stale same-file alias.
	if err := os.WriteFile(path, []byte(`{"context":{"injection_token_budget":1000},"memory":{"injection_token_budget":2000}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	check("1000", "file")
	if err := cmdConfigUnset(db, []string{key}); err != nil {
		t.Fatal(err)
	}
	check("3200", "global")
	if err := os.WriteFile(path, []byte(`{"memory":{}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := cmdConfigSet(db, []string{key, "4300"}); err != nil {
		t.Fatal(err)
	}
	if _, ok := readRawConfig(t, root)["memory"]; !ok {
		t.Error("setting the context budget removed an unrelated empty memory section")
	}
	check("4300", "file")
	t.Setenv(legacyEnv, "3800")
	check("3800", "env ("+legacyEnv+")")
	t.Setenv(env, "6000")
	check("6000", "env ("+env+")")
}

func TestConfigContextSwitches(t *testing.T) {
	db, root := newConfigProject(t)
	prior := config.Get()
	t.Cleanup(func() { config.Set(prior) })
	for _, tc := range []struct{ key, env, alias string }{
		{"context.injection_enabled", "AIDE_CONTEXT_INJECTION_ENABLED", "AIDE_MEMORY_INJECT"},
		{"context.include_codebase_map", "AIDE_CONTEXT_INCLUDE_CODEBASE_MAP", "AIDE_SURVEY_INJECT"},
	} {
		t.Run(tc.key, func(t *testing.T) {
			t.Setenv(tc.env, "")
			t.Setenv(tc.alias, "on")
			out := captureStdout(t, func() {
				if err := cmdConfigSet(db, []string{tc.key, "false"}); err != nil {
					t.Fatal(err)
				}
			})
			if !strings.Contains(out, "overridden by env "+tc.alias) {
				t.Fatalf("missing legacy override note in %q", out)
			}
			t.Setenv(tc.env, "off")
			views, err := buildConfigKeyViews(root, mustLoad(t, root))
			if err != nil {
				t.Fatal(err)
			}
			for _, v := range views {
				if v.Key == tc.key {
					if v.Default != true || v.Value != false || v.Source != "env ("+tc.env+")" {
						t.Fatalf("unexpected context switch: %+v", v)
					}
					return
				}
			}
			t.Fatal("missing context switch")
		})
	}
}

func TestConfigDisclosure(t *testing.T) {
	db, root := newConfigProject(t)
	t.Setenv("AIDE_CONTEXT_DISCLOSURE_MODE", "")
	t.Setenv("AIDE_DISCLOSURE_MODE", "")
	t.Setenv("AIDE_CONTEXT_MODE", "")
	prior := config.Get()
	t.Cleanup(func() { config.Set(prior) })
	const key = "context.disclosure_mode"
	if err := cmdConfigSet(db, []string{key, "brief"}); err == nil {
		t.Fatal("accepted invalid disclosure mode")
	}
	if err := cmdConfigSet(db, []string{"--global", key, "progressive"}); err != nil {
		t.Fatal(err)
	}
	check := func(source string) {
		t.Helper()
		views, err := buildConfigKeyViews(root, mustLoad(t, root))
		if err != nil {
			t.Fatal(err)
		}
		for _, view := range views {
			if view.Key != key {
				continue
			}
			if view.Default != "complete" || view.Value != "progressive" || view.Source != source {
				t.Fatalf("disclosure key under %s: %+v", source, view)
			}
			return
		}
		t.Fatal("missing disclosure key")
	}
	check("global")
	t.Setenv("AIDE_CONTEXT_MODE", "brief")
	check("env (AIDE_CONTEXT_MODE)")
	t.Setenv("AIDE_DISCLOSURE_MODE", "progressive")
	check("env (AIDE_DISCLOSURE_MODE)")
	t.Setenv("AIDE_CONTEXT_DISCLOSURE_MODE", "progressive")
	check("env (AIDE_CONTEXT_DISCLOSURE_MODE)")
}

// TestConfigShowAllSourceLayers exercises the four source labels in their
// resolution-precedence order: env > project file > global file > default.
func TestConfigShowAllSourceLayers(t *testing.T) {
	dbPath, root := newConfigProject(t)

	// global-only key: cleanup.interval set in the global file.
	if err := cmdConfigSet(dbPath, []string{"--global", "cleanup.interval", "30m"}); err != nil {
		t.Fatalf("set --global cleanup.interval: %v", err)
	}
	// project-file key: mode set in the project file.
	if err := cmdConfigSet(dbPath, []string{"mode", "plan"}); err != nil {
		t.Fatalf("set mode: %v", err)
	}
	// env key: cleanup.enabled overridden by env.
	t.Setenv("AIDE_CLEANUP_ENABLED", "0")

	views, err := buildConfigKeyViews(root, mustLoad(t, root))
	if err != nil {
		t.Fatalf("buildConfigKeyViews: %v", err)
	}
	src := map[string]string{}
	for _, v := range views {
		src[v.Key] = v.Source
	}

	if got := src["cleanup.interval"]; got != "global" {
		t.Errorf("cleanup.interval source = %q, want global", got)
	}
	if got := src["mode"]; got != "file" {
		t.Errorf("mode source = %q, want file", got)
	}
	if got := src["cleanup.enabled"]; !strings.HasPrefix(got, "env") {
		t.Errorf("cleanup.enabled source = %q, want env (...)", got)
	}
	// A key set in no source at all reports default.
	if got := src["index_workers"]; got != "default" {
		t.Errorf("index_workers source = %q, want default", got)
	}
}

// mustLoad loads the resolved config for root or fails the test.
func mustLoad(t *testing.T, root string) *config.Config {
	t.Helper()
	cfg, err := config.Load(root)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	return cfg
}

// dig walks a parsed JSON map down a chain of map keys, failing the test if any
// intermediate node is missing or not a map.
func dig(t *testing.T, m map[string]any, path ...string) any {
	t.Helper()
	var cur any = m
	for i, key := range path {
		mp, ok := cur.(map[string]any)
		if !ok {
			t.Fatalf("dig: %q is not a map (at %v)", key, path[:i])
		}
		cur, ok = mp[key]
		if !ok {
			t.Fatalf("dig: key %q missing (at %v)", key, path[:i+1])
		}
	}
	return cur
}
