package code

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/jmylchreest/aide/aide/pkg/grammar"
	tree_sitter "github.com/tree-sitter/go-tree-sitter"
)

// Each parser must accept real source. When a pack supplies tags, the same
// fixture must exercise the query through AIDE's symbol indexer.
func TestGrammarPacks(t *testing.T) {
	type symbol struct{ name, kind string }
	type fixture struct {
		source  string
		symbols []symbol
	}
	fixtures := map[string]fixture{
		"bash":       {"answer() { echo 42; }", []symbol{{"answer", KindFunction}}},
		"c":          {"int answer(void) { return helper(); }", []symbol{{"answer", KindFunction}}},
		"clojure":    {"(defn answer [] (helper))", []symbol{{"answer", KindFunction}}},
		"cpp":        {"int answer() { return helper(); }", []symbol{{"answer", KindFunction}}},
		"csharp":     {"using System.Text; class Answer {}", []symbol{{"Answer", KindClass}}},
		"css":        {".answer { color: red; }", nil},
		"dart":       {"class Answer { int method() => 42; }\nint top() => 42;", []symbol{{"Answer", KindClass}, {"method", KindMethod}, {"top", KindFunction}}},
		"elixir":     {"defmodule Answer do\n  alias Helper\n  def answer(x) when is_integer(x), do: x\nend", []symbol{{"Answer", KindType}, {"answer", KindFunction}}},
		"elm":        {"module Example exposing (answer)\n\nanswer arg = helper arg", []symbol{{"answer", KindFunction}}},
		"erlang":     {"answer() -> helper().", []symbol{{"answer", KindFunction}}},
		"go":         {"package example\nfunc answer() int { return helper() }", []symbol{{"answer", KindFunction}}},
		"groovy":     {"class Answer { def answer() { return helper(); } }", []symbol{{"Answer", KindClass}}},
		"haskell":    {"answer x = helper x", []symbol{{"answer", KindFunction}}},
		"hcl":        {"variable \"answer\" {}", []symbol{{"\"answer\"", KindType}}},
		"html":       {"<p>answer</p>", nil},
		"java":       {"class Answer { int answer() { return helper(); } }", []symbol{{"Answer", KindClass}}},
		"javascript": {"function answer() { return helper(); }", []symbol{{"answer", KindFunction}}},
		"kotlin":     {"fun answer() = 42", []symbol{{"answer", KindFunction}}},
		"lua":        {"function answer() return 42 end", []symbol{{"answer", KindFunction}}},
		"ocaml":      {"let answer arg = helper arg", []symbol{{"answer", KindFunction}}},
		"php":        {"<?php function answer() { return helper(); }", []symbol{{"answer", KindFunction}}},
		"protobuf":   {"syntax = \"proto3\"; message Answer {} service Api { rpc Get (Answer) returns (Answer); }", []symbol{{"Answer", KindClass}, {"Api", KindInterface}, {"Get", KindMethod}}},
		"python":     {"def answer():\n    return helper()", []symbol{{"answer", KindFunction}}},
		"r":          {"answer <- function() helper()", []symbol{{"answer", KindFunction}}},
		"ruby":       {"def answer\n helper()\nend", []symbol{{"answer", KindMethod}}},
		"rust":       {"fn answer() -> i32 { helper() }", []symbol{{"answer", KindFunction}}},
		"scala":      {"class Answer {}", []symbol{{"Answer", KindClass}}},
		"solidity":   {"function answer() pure returns (uint) { return helper(); }", []symbol{{"answer", KindFunction}}},
		"sql":        {"CREATE TABLE app.events (id int);\nCREATE FUNCTION app.answer() RETURNS int LANGUAGE SQL AS 'SELECT 42';", []symbol{{"events", KindClass}, {"answer", KindFunction}}},
		"swift":      {"struct Answer {}\nenum Result { case ok }\nfunc answer() -> Int { return 42 }", []symbol{{"Answer", KindClass}, {"Result", KindClass}, {"answer", KindFunction}}},
		"toml":       {"answer = 42", nil},
		"tsx":        {"function Answer() { return <div>{helper()}</div>; }", []symbol{{"Answer", KindFunction}}},
		"typescript": {"function answer(): number { return helper(); }", []symbol{{"answer", KindFunction}}},
		"yaml":       {"answer: 42", nil},
		"zig":        {"pub fn answer() u32 { return 42; }", nil},
	}

	// A positive capture catches syntactically valid queries that target the
	// wrong child or field in the native parser's syntax tree.
	wantRefs := map[string]symbol{
		"c":          {"helper", RefKindCall},
		"clojure":    {"helper", RefKindCall},
		"cpp":        {"helper", RefKindCall},
		"csharp":     {"System.Text", RefKindImport},
		"elixir":     {"Helper", RefKindImport},
		"elm":        {"helper", RefKindCall},
		"erlang":     {"helper", RefKindCall},
		"go":         {"helper", RefKindCall},
		"groovy":     {"helper", RefKindCall},
		"haskell":    {"helper", RefKindCall},
		"java":       {"helper", RefKindCall},
		"javascript": {"helper", RefKindCall},
		"ocaml":      {"helper", RefKindCall},
		"php":        {"helper", RefKindCall},
		"python":     {"helper", RefKindCall},
		"r":          {"helper", RefKindCall},
		"ruby":       {"helper", RefKindCall},
		"rust":       {"helper", RefKindCall},
		"solidity":   {"helper", RefKindCall},
		"tsx":        {"helper", RefKindCall},
		"typescript": {"helper", RefKindCall},
	}

	dir := os.Getenv("AIDE_TEST_GRAMMAR_DIR")
	installedDir := t.TempDir()
	options := []grammar.CompositeLoaderOption{grammar.WithGrammarDir(installedDir), grammar.WithAutoDownload(dir != "")}
	if dir != "" {
		version := os.Getenv("AIDE_TEST_GRAMMAR_VERSION")
		if version == "" {
			version = "snapshot"
		}
		server := httptest.NewServer(http.FileServer(http.Dir(dir)))
		t.Cleanup(server.Close)
		options = append(options, grammar.WithBaseURL(server.URL+"/{asset}"), grammar.WithVersion(version))
	}
	loader := grammar.NewCompositeLoader(options...)
	t.Cleanup(func() {
		if err := loader.Close(); err != nil {
			t.Errorf("close grammar loader: %v", err)
		}
	})
	parser := NewParser(loader)
	defer parser.Close()
	builtins := grammar.NewBuiltinRegistry()
	reg := grammar.DefaultPackRegistry()
	for _, name := range reg.All() {
		pack := reg.Get(name)
		if !pack.HasParser() {
			continue
		}
		t.Run(name, func(t *testing.T) {
			tc, ok := fixtures[name]
			if !ok {
				t.Fatalf("missing parser fixture for %s", name)
			}
			if !builtins.Has(name) && dir == "" {
				t.Skip("requires native release archives in AIDE_TEST_GRAMMAR_DIR")
			}
			lang, err := loader.Load(t.Context(), name)
			if err != nil {
				t.Fatal(err)
			}
			pack := reg.Get(name)
			// Dynamic loading can fall back to the embedded metadata. Ensure that
			// the release actually shipped the query set being exercised.
			if !builtins.Has(name) {
				data, err := os.ReadFile(filepath.Join(installedDir, name, "pack.json"))
				if err != nil {
					t.Fatal(err)
				}
				var shipped grammar.Pack
				if err := json.Unmarshal(data, &shipped); err != nil {
					t.Fatal(err)
				}
				if shipped.Name != name || shipped.Queries != pack.Queries {
					t.Fatal("installed pack differs from the grammar being tested")
				}
			}
			if (pack.Queries.Tags != "") != (len(tc.symbols) != 0) {
				t.Fatal("fixture's expected symbols do not match the pack's tag-query coverage")
			}
			for field, pattern := range map[string]string{"tags": pack.Queries.Tags, "refs": pack.Queries.Refs} {
				if pattern == "" {
					continue
				}
				q, err := tree_sitter.NewQuery(lang, pattern)
				if err != nil {
					t.Errorf("%s query: %v", field, err)
					continue
				}
				q.Close()
			}
			source := []byte(tc.source + "\n")
			_, err = parser.parseTree(source, name, func(root *tree_sitter.Node) (any, error) {
				if root.HasError() || root.NamedChildCount() == 0 {
					t.Errorf("unexpected syntax tree: %s", root.ToSexp())
				}
				return nil, nil
			})
			if err != nil {
				t.Fatal(err)
			}
			symbols, err := parser.ParseContent(source, name, "sample")
			if err != nil {
				t.Fatal(err)
			}
			got := make(map[symbol]bool)
			for _, s := range symbols {
				got[symbol{s.Name, s.Kind}] = true
			}
			for _, want := range tc.symbols {
				if !got[want] {
					t.Errorf("missing %s %q in %v", want.kind, want.name, got)
				}
			}
			wantRef, checkRef := wantRefs[name]
			if checkRef != (pack.Queries.Refs != "") {
				t.Fatal("fixture's expected reference does not match the pack's reference-query coverage")
			}
			if checkRef {
				refs, err := parser.ParseContentReferences(source, name, "sample")
				if err != nil {
					t.Fatal(err)
				}
				gotRefs := make(map[symbol]bool)
				for _, ref := range refs {
					gotRefs[symbol{ref.SymbolName, ref.Kind}] = true
				}
				if (name == "elm" || name == "ocaml") && gotRefs[symbol{"arg", RefKindCall}] {
					t.Error("a function argument was indexed as a call")
				}
				if !gotRefs[wantRef] {
					t.Errorf("missing %s reference %q in %v", wantRef.kind, wantRef.name, gotRefs)
				}
			}
		})
	}
}
