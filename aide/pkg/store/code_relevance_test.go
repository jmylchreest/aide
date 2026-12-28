package store

import (
	"testing"

	"github.com/jmylchreest/aide/aide/pkg/code"
)

func TestSymbolDefinitionAndCandidateFilters(t *testing.T) {
	cs, cleanup := setupTestCodeStore(t)
	defer cleanup()
	for i := 0; i < 50; i++ {
		s := &code.Symbol{Name: "widget", Kind: code.KindClass, Language: "c", FilePath: "other/h1.h", StartLine: i + 1, EndLine: i + 1}
		if err := cs.AddSymbol(s); err != nil {
			t.Fatal(err)
		}
	}
	for _, s := range []*code.Symbol{
		{Name: "widget", Kind: code.KindClass, Language: "c", FilePath: "src/h[1].h", StartLine: 5, EndLine: 100},
		{Name: "widget", Kind: code.KindFunction, Language: "go", FilePath: "src/main.go", StartLine: 3, EndLine: 3},
	} {
		if err := cs.AddSymbol(s); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		opts code.SearchOptions
		want string
	}{
		{code.SearchOptions{}, "src/h[1].h"},
		{code.SearchOptions{FilePath: "h[1]"}, "src/h[1].h"},
		{code.SearchOptions{Language: "go"}, "src/main.go"},
		{code.SearchOptions{Kind: code.KindFunction}, "src/main.go"},
		{code.SearchOptions{Kind: code.KindClass, Language: "go"}, ""},
	} {
		tc.opts.Limit = 1
		got, err := cs.SearchSymbols("*widget*", tc.opts)
		if err != nil {
			t.Fatal(err)
		}
		if tc.want == "" && len(got) == 0 {
			continue
		}
		if len(got) != 1 || got[0].Symbol.FilePath != tc.want {
			t.Errorf("%+v expected %q, got %v", tc.opts, tc.want, got)
		}
	}
}
