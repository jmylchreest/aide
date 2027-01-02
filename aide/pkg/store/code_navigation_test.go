package store

import (
	"testing"

	"github.com/jmylchreest/aide/aide/pkg/code"
)

// Use known targets so that two engines returning the same wrong answer
// cannot pass by agreement. No ranking assumptions for later matches.
func TestCodeNavigationTargets(t *testing.T) {
	cs, cleanup := setupTestCodeStore(t)
	defer cleanup()
	for _, s := range []*code.Symbol{
		{Name: "RotateKey", Kind: code.KindFunction, Language: "go", FilePath: "auth/keys.go", Signature: "func RotateKey(version int)", DocComment: "Replace expired credentials"},
		{Name: "rotate_key", Kind: code.KindFunction, Language: "python", FilePath: "auth/keys.py", Signature: "def rotate_key(version)", DocComment: "Publish active key"},
		{Name: "KeyRing", Kind: code.KindClass, Language: "typescript", FilePath: "client/keys.ts", DocComment: "Collect signing material"},
		{Name: "Cancel", Kind: code.KindMethod, Language: "go", FilePath: "client/session.go", DocComment: "Stop pending rotation"},
	} {
		if err := cs.AddSymbol(s); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		q, want string
		opts    code.SearchOptions
	}{
		{"rotatekey", "RotateKey", code.SearchOptions{}},
		{"tate_ke", "rotate_key", code.SearchOptions{}},
		{"keyring", "KeyRing", code.SearchOptions{Kind: code.KindClass}},
		{"expired credentials", "RotateKey", code.SearchOptions{}},
		{"version", "rotate_key", code.SearchOptions{Language: "python"}},
		{"pending", "Cancel", code.SearchOptions{FilePath: "client/"}},
		{"missing_symbol_xyz", "", code.SearchOptions{}},
	} {
		t.Run(tc.q, func(t *testing.T) {
			hits, err := cs.SearchSymbols("*"+tc.q+"*", tc.opts)
			if err != nil {
				t.Fatal(err)
			}
			if tc.want == "" {
				if len(hits) > 0 {
					t.Errorf("unexpected match %s", hits[0].Symbol.Name)
				}
				return
			}
			if len(hits) == 0 {
				t.Fatalf("missing %s", tc.want)
			}
			if got := hits[0].Symbol.Name; got != tc.want {
				t.Fatalf("first result %s, want %s", got, tc.want)
			}
		})
	}
}
