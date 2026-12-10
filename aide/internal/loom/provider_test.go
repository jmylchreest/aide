package loom

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/jmylchreest/aide/aide/pkg/personalcontext"
)

func TestLoomSourcePoliciesAndConditionalList(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	write := func(name, contents string, mode os.FileMode) {
		t.Helper()
		path := filepath.Join(home, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(contents), mode); err != nil {
			t.Fatal(err)
		}
	}
	write(".aide/config/aide.json", `{
        "loom": {"enabled": true, "includes": [
            {"id":"duplicate","provider":"file","path":"never-read.md","kind":"guidance"},
            {"id":"duplicate","provider":"file","path":"never-read-either.md"},
            {"id":"rules","provider":"file","glob":"rules/**/*.md","kind":"guidance","format":"claude-rules","sort":"path-desc","weight_modifier":45},
            {"id":"note","provider":"file","path":"note.md"},
            {"id":"missing","provider":"file","path":"missing.md"}
        ]}
    }`, 0o600)
	write("rules/00-general.md", "General rule.", 0o600)
	write("rules/10-go.md", "---\npaths: [src/**/*.go]\n---\nGo-specific rule.", 0o600)
	write("rules/20-invalid.md", "---\npaths: [../other/**/*.go]\n---\nInvalid rule.", 0o600)
	write("rules/25-binary.md", "\x00binary", 0o600)
	write("note.md", "# Background", 0o600)
	if runtime.GOOS != "windows" {
		write("rules/30-executable.md", "Executable.", 0o700)
	}
	var out bytes.Buffer
	wire := func(req personalcontext.Request, destination any) {
		t.Helper()
		data, err := json.Marshal(req)
		if err != nil {
			t.Fatal(err)
		}
		out.Reset()
		if err := run(nil, bytes.NewReader(data), &out); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(out.Bytes(), destination); err != nil {
			t.Fatal(err)
		}
	}
	var caps personalcontext.Capabilities
	wire(personalcontext.Request{Method: personalcontext.CapabilitiesMethod}, &caps)
	if !reflect.DeepEqual(caps.Methods[personalcontext.ListMethod], []int{1}) {
		t.Fatal(caps)
	}
	var list personalcontext.ListResponse
	wire(personalcontext.Request{Method: personalcontext.ListMethod, Version: 1}, &list)
	records, diagnostics := personalcontext.DecodeRecords(list)
	if len(records) != 3 || len(list.Sources) != 2 || len(diagnostics) != 0 ||
		records[0].SourcePath != "10-go.md" || records[0].WeightModifier != 20 ||
		records[0].Applicability.Label() != "paths: src/**/*.go" || records[1].SourcePath != "00-general.md" ||
		records[2].Kind != "reference" || records[2].Hash == records[1].Hash {
		t.Fatalf("unexpected records: %+v, diagnostics %v", records, diagnostics)
	}
	var status personalcontext.Status
	wire(personalcontext.Request{Method: personalcontext.StatusMethod, Version: 1}, &status)
	if status.Hash != list.Hash {
		t.Fatal("status and list hashes differ")
	}
	var conditional personalcontext.ListResponse
	wire(personalcontext.Request{Method: personalcontext.ListMethod, Version: 1, IfNoneMatch: status.Hash}, &conditional)
	if !conditional.NotModified || len(conditional.Records) != 0 || conditional.Hash != list.Hash {
		t.Fatal("conditional list returned an unexpected response", conditional)
	}
	var prompt personalcontext.PromptResponse
	wire(personalcontext.Request{Method: personalcontext.PromptMethod, Version: 1, Diagnostics: true}, &prompt)
	if !strings.Contains(prompt.Markdown, "[paths: src/**/*.go] Go-specific rule.") ||
		strings.Contains(prompt.Markdown, "Invalid rule.") || strings.Contains(prompt.Markdown, "missing.md") {
		t.Fatal(prompt.Markdown)
	}
	text := strings.Join(prompt.Diagnostics, "\n")
	if strings.Contains(text, "never-read") {
		t.Fatal("duplicate source attempted file discovery")
	}
	for _, expected := range []string{"duplicate", "capped from 45 to 20", "20-invalid.md", "25-binary.md", "missing.md"} {
		if !strings.Contains(text, expected) {
			t.Errorf("missing %q in diagnostics: %s", expected, text)
		}
	}
}

func TestLoomLocaleSort(t *testing.T) {
	t.Setenv("LC_ALL", "")
	t.Setenv("LC_COLLATE", "sv_SE.UTF-8")
	t.Setenv("LANG", "en_GB.UTF-8")
	relative := func(path string) string { return path }
	for _, test := range []struct {
		sort, locale string
		umlautFirst  bool
	}{
		{"path-asc", "en-GB", false},
		{"locale-asc", "en-GB", true},
		{"locale-asc", "process", false},
	} {
		less, err := pathOrder(fileSource{Sort: test.sort, Locale: test.locale}, relative)
		if err != nil || less("ä.md", "z.md") != test.umlautFirst {
			t.Errorf("unexpected sort for %v: %v", test, err)
		}
	}
}

func TestLoomHomeLocationsAndParentTraversal(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home")
	for name, content := range map[string]string{
		"home/agents.d/something.md":      "First note.",
		"home/agents.d/nested/testing.md": "Nested note.",
		"elsewhere/outside.md":            "Explicit external source.",
	} {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	absolute := filepath.Join(root, "elsewhere", "outside.md")
	includes := []fileSource{
		{ID: "file", Provider: "file", Path: "~/agents.d/something.md"},
		{ID: "glob", Provider: "file", Glob: "~/agents.d/**/*.md"},
		{ID: "absolute", Provider: "file", Path: absolute},
		{ID: "relative-escape", Provider: "file", Path: "../elsewhere/outside.md"},
		{ID: "home-escape", Provider: "file", Glob: "~/../elsewhere/**/*.md"},
		{ID: "absolute-escape", Provider: "file", Path: filepath.ToSlash(home) + "/../elsewhere/outside.md"},
		{ID: "glob-escape", Provider: "file", Glob: "agents.d/**/../../*.md"},
	}
	response := listContext(observeSettings(home, settings{Enabled: true, Includes: includes}))
	records, _ := personalcontext.DecodeRecords(contentOnly(response))
	sources := make([]string, 0, len(records))
	for _, record := range records {
		sources = append(sources, record.SourceID)
	}
	if !reflect.DeepEqual(sources, []string{"file", "glob", "glob", "absolute"}) {
		t.Fatalf("unexpected record sources %v; diagnostics: %v", sources, response.Diagnostics)
	}
	if len(response.Diagnostics) != 4 {
		t.Fatalf("expected one diagnostic per rejected location: %v", response.Diagnostics)
	}
	for _, diagnostic := range response.Diagnostics {
		if !strings.Contains(diagnostic, "parent directory (..)") {
			t.Fatalf("expected a path validation diagnostic, got %q", diagnostic)
		}
	}
	if runtime.GOOS == "windows" {
		for _, location := range []string{`~/.. /elsewhere/outside.md`, `~\..\elsewhere\outside.md`, `C:outside.md`, `\\.\C:\outside.md`} {
			if _, err := resolveSourceLocation(home, location); err == nil {
				t.Errorf("expected to reject %q", location)
			}
		}
	}
}

func TestLoomValidatesSymlinkTargets(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(root, "home")
	for name, content := range map[string]string{
		"dotfiles/AGENTS.md":      "Shared guidance.",
		"dotfiles/next.md":        "Replacement note.",
		"dotfiles/run.exe":        "Executable extension.",
		"dotfiles/nested/hide.md": "Outside nested directory.",
		"home/rules/text/source":  "Glob guidance.",
	} {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	alias := filepath.Join(home, "AGENTS.md")
	if err := os.Symlink(filepath.Join(root, "dotfiles", "AGENTS.md"), alias); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	link := func(name, target string) {
		t.Helper()
		if err := os.Symlink(filepath.Join(root, filepath.FromSlash(target)), filepath.Join(home, filepath.FromSlash(name))); err != nil {
			t.Fatal(err)
		}
	}
	link("rule-link", "home/rules")
	link("rules/inside.md", "home/rules/text/source")
	link("rules/outside.md", "dotfiles/AGENTS.md")
	link("rules/nested", "dotfiles/nested")
	link("executable.md", "dotfiles/run.exe")
	link("broken.md", "dotfiles/missing")
	cfg := settings{Enabled: true, Includes: []fileSource{
		{ID: "exact", Provider: "file", Path: "~/AGENTS.md", Kind: "guidance"},
		{ID: "glob", Provider: "file", Glob: "~/rule-link/**/*.md", Kind: "guidance"},
		{ID: "executable", Provider: "file", Path: "~/executable.md"},
		{ID: "broken", Provider: "file", Path: "~/broken.md"},
	}}
	config := filepath.Join(home, ".aide", "config", "aide.json")
	if err := os.MkdirAll(filepath.Dir(config), 0o700); err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(map[string]settings{"loom": cfg})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(config, data, 0o600); err != nil {
		t.Fatal(err)
	}
	inputs := observeSources(home)
	cache := new(snapshotCache)
	first := cache.refresh(home)
	records, _ := personalcontext.DecodeRecords(contentOnly(first))
	if len(records) != 2 || records[0].SourcePath != "AGENTS.md" || records[0].Content != "Shared guidance." ||
		records[1].SourcePath != "inside.md" || records[1].Content != "Glob guidance." {
		t.Fatalf("unexpected records: %+v, diagnostics: %v", records, first.Diagnostics)
	}
	diagnostics := strings.Join(first.Diagnostics, "\n")
	for _, expected := range []string{"outside the glob root", "non-executable file", "broken.md"} {
		if !strings.Contains(diagnostics, expected) {
			t.Errorf("missing %q diagnostic: %s", expected, diagnostics)
		}
	}
	if err := os.Remove(alias); err != nil {
		t.Fatal(err)
	}
	link("AGENTS.md", "dotfiles/next.md")
	if _, err := readConfiguredFile(inputs.Files[0].Matches[0]); err == nil {
		t.Fatal("read accepted a symlink retargeted after discovery")
	}
	second := cache.refresh(home)
	records, _ = personalcontext.DecodeRecords(contentOnly(second))
	if cache.State != "miss" || first.Hash == second.Hash || len(records) != 2 || records[0].Content != "Replacement note." {
		t.Fatalf("retarget did not invalidate the cached content: %+v", records)
	}
}
