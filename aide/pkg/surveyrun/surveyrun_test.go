package surveyrun

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jmylchreest/aide/aide/pkg/code"
	"github.com/jmylchreest/aide/aide/pkg/store"
	"github.com/jmylchreest/aide/aide/pkg/survey"
)

type unreadableAssignments struct {
	store.SurveyStore
	replaced bool
}

type priorSurvey struct {
	store.SurveyStore
	calls    []survey.SearchOptions
	replaced bool
}

func (s *priorSurvey) ListEntries(opts survey.SearchOptions) ([]*survey.Entry, error) {
	s.calls = append(s.calls, opts)
	return []*survey.Entry{{Analyzer: opts.Analyzer, Name: "gone", FilePath: "gone.go"}}, nil
}

func (s *priorSurvey) ReplaceEntriesForAnalyzer(string, []*survey.Entry) error {
	s.replaced = true
	return nil
}

func TestPreviousSurveyReadOnceAndComplete(t *testing.T) {
	cs, err := store.NewCodeStore(filepath.Join(t.TempDir(), "code.db"), filepath.Join(t.TempDir(), "search"))
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	for _, analyzer := range AllAnalyzers() {
		t.Run(analyzer, func(t *testing.T) {
			prior := &priorSurvey{}
			results := Run(t.TempDir(), []string{analyzer}, prior, cs)
			if len(results) != 1 || results[0].Err != "" || !prior.replaced || !strings.Contains(results[0].Summary, ", -1)") {
				t.Fatalf("expected removal of the previous entry, got %+v", results)
			}
			if len(prior.calls) != 1 || prior.calls[0].Analyzer != analyzer || prior.calls[0].Limit != -1 {
				t.Fatalf("expected one complete read, got %+v", prior.calls)
			}
		})
	}
}

func (s *unreadableAssignments) ListEntries(survey.SearchOptions) ([]*survey.Entry, error) {
	return nil, errors.New("assignment read failed")
}

func (s *unreadableAssignments) ReplaceEntriesForAnalyzer(string, []*survey.Entry) error {
	s.replaced = true
	return nil
}

func TestModuleRunPreservesStoreWhenAssignmentsCannotBeRead(t *testing.T) {
	ss := &unreadableAssignments{}
	cs, err := store.NewCodeStore(filepath.Join(t.TempDir(), "code.db"), filepath.Join(t.TempDir(), "search"))
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	results := Run(t.TempDir(), []string{survey.AnalyzerModules}, ss, cs)
	if len(results) != 1 || !strings.Contains(results[0].Err, "assignment read failed") {
		t.Fatalf("expected prior assignment read failure, got %+v", results)
	}
	if ss.replaced {
		t.Fatal("replaced existing assignments after a failed read")
	}
}

func TestRunAllWithoutCodeIndex(t *testing.T) {
	root := t.TempDir()
	for rel, content := range map[string]string{
		"go.mod":  "module example.com/proj\n",
		"main.go": "package main\n\nfunc main() {}\n",
	} {
		if err := os.WriteFile(filepath.Join(root, rel), []byte(content), 0o644); err != nil {
			t.Fatalf("WriteFile: %v", err)
		}
	}

	ss, err := store.NewSurveyStore(filepath.Join(t.TempDir(), "survey"))
	if err != nil {
		t.Fatalf("NewSurveyStore: %v", err)
	}
	defer ss.Close()

	results := Run(root, nil, ss, nil)
	if len(results) != len(AllAnalyzers()) {
		t.Fatalf("expected %d results, got %d", len(AllAnalyzers()), len(results))
	}

	byName := map[string]Result{}
	for _, r := range results {
		byName[r.Analyzer] = r
	}

	if r := byName[survey.AnalyzerTopology]; r.Err != "" || r.Entries == 0 {
		t.Errorf("topology = %+v, want entries with no error", r)
	}
	// Not a git repo: churn degrades to zero entries without failing.
	if r := byName[survey.AnalyzerChurn]; r.Err != "" {
		t.Errorf("churn on non-git dir errored: %+v", r)
	}
	// No code index: modules reports the error instead of guessing.
	if r := byName[survey.AnalyzerModules]; r.Err == "" {
		t.Errorf("modules without code index should error, got %+v", r)
	}

	stored, err := ss.ListEntries(survey.SearchOptions{Analyzer: survey.AnalyzerTopology, Limit: 500})
	if err != nil || len(stored) == 0 {
		t.Fatalf("topology entries not stored: %v", err)
	}

	out := FormatResults(results)
	if !strings.Contains(out, "topology: ") || !strings.Contains(out, "modules: error:") {
		t.Errorf("FormatResults output unexpected:\n%s", out)
	}
}

func TestRunUnknownAnalyzer(t *testing.T) {
	ss, err := store.NewSurveyStore(filepath.Join(t.TempDir(), "survey"))
	if err != nil {
		t.Fatalf("NewSurveyStore: %v", err)
	}
	defer ss.Close()

	results := Run(t.TempDir(), []string{"nonsense"}, ss, nil)
	if len(results) != 1 || results[0].Err == "" {
		t.Errorf("unknown analyzer should produce an error result, got %+v", results)
	}
}

type moduleCatalog struct {
	store.CodeIndexStore
	referenceReads []string
}

func (c *moduleCatalog) ListAllFileInfo() ([]*code.FileInfo, error) {
	return []*code.FileInfo{
		{Path: "inline.go", SymbolIDs: []string{"id"}},
		{Path: "packed.go"},
		{Path: "refs.go"},
		{Path: "empty.go"},
	}, nil
}

func (c *moduleCatalog) HasIndexedSymbols(path string) bool {
	return path == "packed.go"
}

func (c *moduleCatalog) GetFileReferences(path string) ([]*code.Reference, error) {
	c.referenceReads = append(c.referenceReads, path)
	if path == "refs.go" {
		return []*code.Reference{{SymbolName: "target"}}, nil
	}
	return nil, nil
}

func TestModuleSourceFilesWithPackedCatalog(t *testing.T) {
	cs := new(moduleCatalog)
	source := modulesSource{store: cs}
	got, err := source.ListSourceFiles()
	want := []survey.ModuleFile{
		{Path: "inline.go", Language: "go"},
		{Path: "packed.go", Language: "go"},
		{Path: "refs.go", Language: "go"},
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v, err %v", got, want, err)
	}
	if !reflect.DeepEqual(cs.referenceReads, []string{"refs.go", "empty.go"}) {
		t.Fatalf("unexpected reference reads %v", cs.referenceReads)
	}
}

type listedDefinitions struct {
	store.CodeIndexStore
	rows []*code.Symbol
}

func (s listedDefinitions) ListAllSymbols(limit int) ([]*code.Symbol, error) {
	if limit != -1 {
		return nil, errors.New("expected an unbounded symbol scan")
	}
	return s.rows, nil
}

type streamedDefinitions struct {
	store.CodeIndexStore
	rows  []*code.Symbol
	calls int
	err   error
}

func (s *streamedDefinitions) VisitModuleDefinitions(visit func(name, path string)) error {
	s.calls++
	for _, row := range s.rows {
		visit(row.Name, row.FilePath)
	}
	return s.err
}

func TestModuleDefinitions(t *testing.T) {
	rows := []*code.Symbol{
		{Name: "shared", FilePath: "z.go"},
		{Name: "shared", FilePath: "z.go"},
		{Name: "single", FilePath: "z.go"},
		{Name: "shared", FilePath: "c.go"},
		{Name: "shared", FilePath: "b.go"},
		{Name: "shared", FilePath: "d.go"},
		{Name: "shared", FilePath: "a.go"},
		{Name: "tail", FilePath: "e.go"},
	}
	want := map[string][]string{
		// Retain the first four distinct paths in index order, then sort
		// that subset as the original per-symbol lookup did.
		"shared": {"b.go", "c.go", "d.go", "z.go"},
		"single": {"z.go"},
		"tail":   {"e.go"},
	}
	stream := &streamedDefinitions{rows: rows}
	for _, cs := range []store.CodeIndexStore{stream, listedDefinitions{rows: rows}} {
		source := &modulesSource{store: cs}
		got, err := source.ModuleDefinitions()
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("%T definitions %v, want %v, err %v", cs, got, want, err)
		}
		if paths, err := source.DefiningFiles("unknown"); err != nil || len(paths) != 0 {
			t.Fatalf("%T unexpected definition for missing name: %v, err %v", cs, paths, err)
		}
	}
	if stream.calls != 1 {
		t.Fatalf("visited definitions %d times", stream.calls)
	}
}

func TestModuleDefinitionsDiscardPartialTable(t *testing.T) {
	stream := &streamedDefinitions{
		rows: []*code.Symbol{{Name: "stale", FilePath: "bad.go"}},
		err:  errors.New("failed to read next page"),
	}
	source := &modulesSource{store: stream}
	if got, err := source.ModuleDefinitions(); !errors.Is(err, stream.err) || got != nil {
		t.Fatalf("expected a failed scan, got %v, err %v", got, err)
	}
	stream.rows = []*code.Symbol{{Name: "new", FilePath: "good.go"}}
	stream.err = nil
	got, err := source.ModuleDefinitions()
	if err != nil || len(got) != 1 || !reflect.DeepEqual(got["new"], []string{"good.go"}) {
		t.Fatalf("cached a partial definition table: %v, err %v", got, err)
	}
}

type originalReferences struct{ store.CodeIndexStore }

func TestEntrypointReferencePrefilter(t *testing.T) {
	dir := t.TempDir()
	cs, err := store.NewCodeStore(filepath.Join(dir, "code.db"), filepath.Join(dir, "search"))
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	refs := []*code.Reference{
		{SymbolName: "unrelated", Kind: "call", Line: 7},
		{SymbolName: "net.listen", Kind: "call", Line: 8},
		{SymbolName: "bind", Kind: "import", Line: 9},
		{SymbolName: "accept", Kind: "call", Line: 10},
	}
	if err = cs.IndexFileBatch("server.c", nil, refs, time.Now(), 1); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		names []string
		n     int
	}{{nil, 4}, {[]string{}, 0}, {[]string{"listen", "listen", "bind"}, 2}, {[]string{""}, 4}} {
		got, err := cs.FileReferenceCandidates("server.c", tc.names)
		if err != nil || len(got) != tc.n {
			t.Fatalf("names %v got %d %v", tc.names, len(got), err)
		}
	}
	want, err := IndexedFileEntrypoints(originalReferences{cs}, "server.c")
	if err != nil || len(want) == 0 {
		t.Fatalf("baseline %v %v", want, err)
	}
	got, err := IndexedFileEntrypoints(cs, "server.c")
	if err != nil || len(got) != len(want) {
		t.Fatalf("filtered %v %v", got, err)
	}
	for i, entry := range got {
		entry.ID, want[i].ID = "", ""
		entry.CreatedAt, want[i].CreatedAt = time.Time{}, time.Time{}
		if !reflect.DeepEqual(entry, want[i]) {
			t.Fatalf("entry %d %+v vs %+v", i, entry, want[i])
		}
	}
}
