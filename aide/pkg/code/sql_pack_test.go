package code

import (
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/jmylchreest/aide/aide/pkg/grammar"
)

func TestReleaseSQLGrammarIndexesDefinitions(t *testing.T) {
	archive := os.Getenv("AIDE_TEST_SQL_ARCHIVE")
	if archive == "" {
		t.Skip("requires a packaged native SQL grammar")
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.ServeFile(w, r, archive)
	}))
	defer server.Close()

	loader := grammar.NewCompositeLoader(grammar.WithGrammarDir(t.TempDir()), grammar.WithBaseURL(server.URL+"/{asset}"))
	parser := NewParser(loader)
	defer parser.Close()
	sql := []byte("CREATE TABLE app.events (id int);\nCREATE FUNCTION app.answer() RETURNS int LANGUAGE SQL AS 'SELECT 42';")
	symbols, err := parser.ParseContent(sql, "sql", "schema.sql")
	if err != nil {
		t.Fatal(err)
	}
	if len(symbols) != 2 {
		t.Fatalf("got %d symbols, want a table and a function", len(symbols))
	}
	for i, want := range []struct{ name, kind string }{{"events", KindClass}, {"answer", KindFunction}} {
		if got := symbols[i]; got.Name != want.name || got.Kind != want.kind {
			t.Errorf("symbol %d = %s %s, want %s %s", i, got.Kind, got.Name, want.kind, want.name)
		}
	}
}
