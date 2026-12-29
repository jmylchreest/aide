// Package surveyrun executes survey analyzers against the stores. It is the
// single implementation behind every entry point — the MCP survey_run tool,
// the CLI `aide survey run`, and the gRPC SurveyService.Run RPC — so a
// daemon, a direct CLI, and a gRPC client all produce identical results.
// Analyzers must run in the process that owns the BoltDB stores; callers on
// the wrong side of a socket delegate here via the RPC.
package surveyrun

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/jmylchreest/aide/aide/pkg/code"
	"github.com/jmylchreest/aide/aide/pkg/store"
	"github.com/jmylchreest/aide/aide/pkg/survey"
)

// Result is one analyzer's outcome.
type Result struct {
	Analyzer string
	Entries  int
	Err      string // non-empty when the analyzer failed
	Summary  string // formatted detail: counts, diff suffix, map changes
}

// AllAnalyzers is the default run set.
func AllAnalyzers() []string {
	return []string{survey.AnalyzerTopology, survey.AnalyzerEntrypoints, survey.AnalyzerChurn, survey.AnalyzerModules}
}

// Run executes the named analyzers (nil/empty = all) and stores their
// entries. codeStore may be nil: entrypoints degrades to file scanning and
// modules reports an error result.
func Run(rootDir string, analyzers []string, surveyStore store.SurveyStore, codeStore store.CodeIndexStore) []Result {
	if len(analyzers) == 0 || (len(analyzers) == 1 && analyzers[0] == "") {
		analyzers = AllAnalyzers()
	}

	results := make([]Result, 0, len(analyzers))
	for _, name := range analyzers {
		results = append(results, runOne(rootDir, name, surveyStore, codeStore))
	}
	return results
}

func runOne(rootDir, name string, surveyStore store.SurveyStore, codeStore store.CodeIndexStore) Result {
	res := Result{Analyzer: name}

	if name == survey.AnalyzerEntrypoints {
		if owner, ok := surveyStore.(interface{ LockEntrypointRun() func() }); ok {
			unlock := owner.LockEntrypointRun()
			defer unlock()
		}
	}
	headCommit := survey.HeadCommit(rootDir)
	switch name {
	case survey.AnalyzerTopology:
		result, err := survey.RunTopology(rootDir)
		if err != nil {
			res.Err = err.Error()
			return res
		}
		return storeEntries(res, surveyStore, name, headCommit, result.Entries, "")

	case survey.AnalyzerEntrypoints:
		var result *survey.EntrypointsResult
		var err error
		if codeStore == nil {
			result, err = survey.RunEntrypoints(rootDir, nil)
		} else {
			result, err = indexedEntrypoints(rootDir, codeStore)
		}
		if err != nil {
			res.Err = err.Error()
			return res
		}
		note := ""
		if codeStore == nil {
			note = " (code index not available — entrypoint detection limited)"
		}
		return storeEntries(res, surveyStore, name, headCommit, result.Entries, note)

	case survey.AnalyzerChurn:
		result, err := survey.RunChurn(rootDir, 0, 0)
		if err != nil {
			res.Err = err.Error()
			return res
		}
		return storeEntries(res, surveyStore, name, headCommit, result.Entries, "")

	case survey.AnalyzerModules:
		if codeStore == nil {
			res.Err = "code index not available — run 'aide code index' first"
			return res
		}
		prevEntries, err := surveyStore.ListEntries(survey.SearchOptions{Analyzer: name, Limit: -1})
		if err != nil {
			res.Err = fmt.Sprintf("read previous module assignments: %v", err)
			return res
		}
		result, err := survey.RunModules(survey.ModulesConfig{
			RootDir:  rootDir,
			Source:   &modulesSource{store: codeStore},
			Previous: survey.PreviousAssignmentFromEntries(prevEntries),
		})
		if err != nil {
			res.Err = err.Error()
			return res
		}
		note := fmt.Sprintf(" [%d modules, %d unclustered, imports resolved %d/%d]",
			result.Communities, result.Singletons, result.ImportsResolved, result.ImportsTotal)
		// Use the same snapshot for ID remapping and both diffs.
		res = replaceEntries(res, surveyStore, name, headCommit, result.Entries, prevEntries, note)
		if res.Err == "" {
			if diff := survey.DiffModules(prevEntries, result.Entries).Summary(); diff != "" {
				res.Summary += "\n  map changes: " + diff
			}
		}
		return res

	default:
		res.Err = fmt.Sprintf("unknown analyzer: %s", name)
		return res
	}
}

// Whole-analyzer replacement needs the complete previous set to count removals.
func storeEntries(res Result, surveyStore store.SurveyStore, analyzer, headCommit string, entries []*survey.Entry, note string) Result {
	oldEntries, err := surveyStore.ListEntries(survey.SearchOptions{Analyzer: analyzer, Limit: -1})
	if err != nil {
		if analyzer == survey.AnalyzerEntrypoints {
			res.Err = fmt.Sprintf("read previous entrypoints: %v", err)
			return res
		}
		oldEntries = nil // diff is best-effort; storing still proceeds
	}
	if analyzer == survey.AnalyzerEntrypoints {
		survey.AssignEntrypointIDs(entries, oldEntries)
	}
	return replaceEntries(res, surveyStore, analyzer, headCommit, entries, oldEntries, note)
}

func replaceEntries(res Result, surveyStore store.SurveyStore, analyzer, headCommit string, entries, oldEntries []*survey.Entry, note string) Result {
	survey.StampRunCommit(entries, headCommit)
	if err := surveyStore.ReplaceEntriesForAnalyzer(analyzer, entries); err != nil {
		res.Err = fmt.Sprintf("store error: %v", err)
		return res
	}

	res.Entries = len(entries)
	var sb strings.Builder
	fmt.Fprintf(&sb, "%d entries", len(entries))
	if d := survey.DiffEntries(oldEntries, entries); d.Added > 0 || d.Removed > 0 {
		fmt.Fprintf(&sb, " (+%d, -%d)", d.Added, d.Removed)
	}
	if headCommit != "" {
		fmt.Fprintf(&sb, " @ %.8s", headCommit)
	}
	sb.WriteString(note)
	res.Summary = sb.String()
	return res
}

// FormatResults renders results as the display block shared by every entry
// point: "analyzer: summary" or "analyzer: error: ...", one per line.
func FormatResults(results []Result) string {
	var sb strings.Builder
	for _, r := range results {
		if r.Err != "" {
			fmt.Fprintf(&sb, "%s: error: %s\n", r.Analyzer, r.Err)
			continue
		}
		fmt.Fprintf(&sb, "%s: %s\n", r.Analyzer, r.Summary)
	}
	return sb.String()
}

// NewCodeGrapher bridges a code index store to the survey call-graph
// interface, for consumers that render call graphs (the web dashboard's
// survey graph endpoint; the CLI and MCP server carry their own bridge).
func NewCodeGrapher(cs store.CodeIndexStore) survey.CodeGrapher {
	return &codeGrapher{codeSearcher{store: cs}}
}

type codeGrapher struct {
	codeSearcher
}

// fileReferenceHits reads a file's references and converts them to survey
// hits. Shared by the two interfaces that each need this under a different
// method name.
func fileReferenceHits(cs store.CodeIndexStore, filePath string) ([]survey.ReferenceHit, error) {
	refs, err := cs.GetFileReferences(filePath)
	return referenceHits(refs, err)
}

func referenceHits(refs []*code.Reference, err error) ([]survey.ReferenceHit, error) {
	if err != nil {
		return nil, err
	}
	hits := make([]survey.ReferenceHit, 0, len(refs))
	for _, r := range refs {
		hits = append(hits, survey.ReferenceHit{Symbol: r.SymbolName, Kind: r.Kind, FilePath: r.FilePath, Line: r.Line})
	}
	return hits, nil
}

func (a *codeGrapher) GetFileReferences(filePath string) ([]survey.ReferenceHit, error) {
	return fileReferenceHits(a.store, filePath)
}

func (a *codeGrapher) GetContainingSymbol(filePath string, line int) (*survey.SymbolHit, error) {
	sym, err := a.store.GetContainingSymbol(filePath, line)
	if err != nil || sym == nil {
		return nil, err
	}
	return &survey.SymbolHit{
		Name:     sym.Name,
		Kind:     sym.Kind,
		FilePath: sym.FilePath,
		Line:     sym.StartLine,
		EndLine:  sym.EndLine,
		Language: sym.Language,
	}, nil
}

// codeSearcher bridges store.CodeIndexStore to survey.CodeSearcher for the
// entrypoints analyzer.
type codeSearcher struct {
	store store.CodeIndexStore
}

func (a *codeSearcher) FindSymbols(query string, kind string, limit int) ([]survey.SymbolHit, error) {
	results, err := a.store.SearchSymbols(query, code.SearchOptions{Kind: kind, Limit: limit})
	if err != nil {
		return nil, err
	}
	hits := make([]survey.SymbolHit, 0, len(results))
	for _, r := range results {
		hits = append(hits, survey.SymbolHit{
			Name:     r.Symbol.Name,
			Kind:     r.Symbol.Kind,
			FilePath: r.Symbol.FilePath,
			Line:     r.Symbol.StartLine,
			EndLine:  r.Symbol.EndLine,
			Language: r.Symbol.Language,
		})
	}
	return hits, nil
}

func (a *codeSearcher) FindReferences(symbolName string, kind string, limit int) ([]survey.ReferenceHit, error) {
	results, err := a.store.SearchReferences(code.ReferenceSearchOptions{SymbolName: symbolName, Kind: kind, Limit: limit})
	if err != nil {
		return nil, err
	}
	hits := make([]survey.ReferenceHit, 0, len(results))
	for _, r := range results {
		hits = append(hits, survey.ReferenceHit{Symbol: r.SymbolName, Kind: r.Kind, FilePath: r.FilePath, Line: r.Line})
	}
	return hits, nil
}

// modulesSource feeds the modules analyzer from the code index.
type modulesSource struct {
	store    store.CodeIndexStore
	symFiles map[string][]string
}

func (a *modulesSource) ListSourceFiles() ([]survey.ModuleFile, error) {
	infos, err := a.store.ListAllFileInfo()
	if err != nil {
		return nil, err
	}
	// A packed catalog can report symbols without listing all their IDs.
	catalog, _ := a.store.(interface{ HasIndexedSymbols(string) bool })
	files := make([]survey.ModuleFile, 0, len(infos))
	for _, fi := range infos {
		lang := code.DetectLanguage(fi.Path, nil)
		if lang == "" {
			continue
		}
		// A file with no symbols and no references (data/config/build
		// artifacts the index swept up) has nothing to cluster by — it can
		// only inflate the singleton count and drag on the run.
		if len(fi.SymbolIDs) == 0 && (catalog == nil || !catalog.HasIndexedSymbols(fi.Path)) {
			refs, rerr := a.FileReferences(fi.Path)
			if rerr != nil || len(refs) == 0 {
				continue
			}
		}
		files = append(files, survey.ModuleFile{Path: fi.Path, Language: lang})
	}
	return files, nil
}

func (a *modulesSource) FileReferences(filePath string) ([]survey.ReferenceHit, error) {
	if local, ok := a.store.(interface {
		ModuleReferences(string) ([]store.ModuleReference, error)
	}); ok {
		refs, err := local.ModuleReferences(filePath)
		if err != nil {
			return nil, err
		}
		hits := make([]survey.ReferenceHit, len(refs))
		for i, ref := range refs {
			hits[i].Symbol = ref.Name
			if ref.Import {
				hits[i].Kind = "import"
			}
		}
		return hits, nil
	}
	return fileReferenceHits(a.store, filePath)
}

func (a *modulesSource) DefiningFiles(symbolName string) ([]string, error) {
	files, err := a.ModuleDefinitions()
	return files[symbolName], err
}

// ModuleDefinitions builds the complete lookup in index order. Keep only
// distinct paths, including one beyond the graph's ambiguity threshold.
func (a *modulesSource) ModuleDefinitions() (map[string][]string, error) {
	if a.symFiles != nil {
		return a.symFiles, nil
	}
	defs := make(map[string][]string)
	// Most names have a single defining file. Share its one-element slice.
	// Its capacity is one, so append always detaches a name's second path.
	singletons := make(map[string][]string)
	visit := func(name, path string) {
		paths := defs[name]
		if len(paths) > survey.MaxSymbolDefiners || slices.Contains(paths, path) {
			return
		}
		one := singletons[path]
		if one == nil {
			one = []string{path}
			singletons[path] = one
		}
		if len(paths) == 0 {
			defs[name] = one
		} else {
			defs[name] = append(paths, one[0])
		}
	}
	if local, ok := a.store.(interface {
		VisitModuleDefinitions(func(name, path string)) error
	}); ok {
		if err := local.VisitModuleDefinitions(visit); err != nil {
			return nil, err
		}
	} else {
		// Older stores expose only the unbounded list API.
		syms, err := a.store.ListAllSymbols(-1)
		if err != nil {
			return nil, err
		}
		for _, s := range syms {
			visit(s.Name, s.FilePath)
		}
	}
	for _, paths := range defs {
		if len(paths) > 1 {
			slices.Sort(paths)
		}
	}
	a.symFiles = defs
	return defs, nil
}

// IndexedFileEntrypoints reads the same per-file grammar matches for explicit and background surveys.
func IndexedFileEntrypoints(cs store.CodeIndexStore, path string) ([]*survey.Entry, error) {
	pack := survey.EntrypointPack(path)
	if pack == nil {
		return nil, nil
	}
	syms, err := cs.GetFileSymbols(path)
	if errors.Is(err, store.ErrNotFound) {
		// Missing symbol data on a tracked file is a read failure. Retire
		// previous entries only after confirming the file itself is absent.
		if _, infoErr := cs.GetFileInfo(path); errors.Is(infoErr, store.ErrNotFound) {
			return nil, nil
		}
		return nil, err
	}
	if err != nil {
		return nil, err
	}
	var hits []survey.ReferenceHit
	if local, ok := cs.(interface {
		FileReferenceCandidates(string, []string) ([]*code.Reference, error)
	}); ok {
		names := make([]string, len(pack.Entrypoints.Refs))
		for i, rule := range pack.Entrypoints.Refs {
			names[i] = rule.Name
		}
		hits, err = referenceHits(local.FileReferenceCandidates(path, names))
	} else {
		hits, err = fileReferenceHits(cs, path)
	}
	if err != nil {
		return nil, err
	}
	symbols := make([]survey.SymbolHit, 0, len(syms))
	for _, s := range syms {
		symbols = append(symbols, survey.SymbolHit{Name: s.Name, Kind: s.Kind, FilePath: path, Line: s.StartLine})
	}
	return survey.FileEntrypoints(pack, symbols, hits), nil
}

func indexedEntrypoints(root string, cs store.CodeIndexStore) (*survey.EntrypointsResult, error) {
	files, err := cs.ListAllFileInfo()
	if err != nil {
		return nil, err
	}
	result := new(survey.EntrypointsResult)
	for _, file := range files {
		entries, err := IndexedFileEntrypoints(cs, file.Path)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", file.Path, err)
		}
		result.Entries = append(result.Entries, entries...)
	}
	survey.AnnotateEstTokens(root, result.Entries)
	return result, nil
}
