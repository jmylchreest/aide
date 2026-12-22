package main

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/jmylchreest/aide/aide/pkg/code"
	"github.com/jmylchreest/aide/aide/pkg/grpcapi"
	"github.com/jmylchreest/aide/aide/pkg/observe"
	"github.com/jmylchreest/aide/aide/pkg/store"
	"github.com/jmylchreest/aide/aide/pkg/survey"
	"github.com/jmylchreest/aide/aide/pkg/surveyrun"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// =============================================================================
// Survey MCP Tool Input Types
// =============================================================================

type SurveySearchInput struct {
	CheckoutInput
	Query    string `json:"query" jsonschema:"Search query for survey entry names, titles, and details. Supports Bleve query syntax."`
	Analyzer string `json:"analyzer,omitempty" jsonschema:"Filter by analyzer: topology, entrypoints, churn"`
	Kind     string `json:"kind,omitempty" jsonschema:"Filter by kind: module, entrypoint, dependency, tech_stack, churn, submodule, subproject, workspace, arch_pattern"`
	FilePath string `json:"file,omitempty" jsonschema:"Filter by file path pattern (substring match)"`
	Limit    int    `json:"limit,omitempty" jsonschema:"Maximum results (default 20)"`
}

type SurveyListInput struct {
	CheckoutInput
	Analyzer string `json:"analyzer,omitempty" jsonschema:"Filter by analyzer: topology, entrypoints, churn"`
	Kind     string `json:"kind,omitempty" jsonschema:"Filter by kind: module, entrypoint, dependency, tech_stack, churn, submodule, subproject, workspace, arch_pattern"`
	FilePath string `json:"file,omitempty" jsonschema:"Filter by file path pattern (substring match)"`
	Limit    int    `json:"limit,omitempty" jsonschema:"Maximum results (default 100)"`
}

type SurveyStatsInput struct{ CheckoutInput }

type SurveyRunInput struct {
	CheckoutInput
	Analyzer string `json:"analyzer,omitempty" jsonschema:"Run a specific analyzer: topology, entrypoints, churn, modules. Omit to run all."`
}

type SurveyGraphInput struct {
	CheckoutInput
	Symbol    string `json:"symbol" jsonschema:"Name of the symbol to start traversal from (e.g. 'BuildCallGraph', 'handleSurveyRun')."`
	Direction string `json:"direction,omitempty" jsonschema:"Traversal direction: both (default), callers, callees"`
	MaxDepth  int    `json:"max_depth,omitempty" jsonschema:"Maximum BFS hops from root (default 2)"`
	MaxNodes  int    `json:"max_nodes,omitempty" jsonschema:"Maximum nodes in graph (default 50)"`
}

// =============================================================================
// Survey MCP Tool Registration
// =============================================================================

func (s *MCPServer) registerSurveyTools() {
	mcpLog.Printf("survey tools: registered")

	addCheckoutTool(s, &mcp.Tool{
		Name:        "survey_search",
		Annotations: readOnlyToolAnnotations(),
		Description: `Search codebase survey entries by keyword using full-text search.

Searches entry names, titles, and details — use when you need to find
structural information about a specific module, package, or technology.

**What survey describes:** WHAT the codebase IS — its structure, modules,
entry points, tech stack, and hotspots. NOT code problems (use findings_search
for issues like complexity or security).

**Examples:**
- "auth" → finds modules/entrypoints related to authentication
- "React" → finds tech stack entries for React framework
- "main" → finds main() entry points

Filter by analyzer (topology, entrypoints, churn),
kind (module, entrypoint, dependency, tech_stack, churn, etc.), or file path.

**Tip:** Use survey_list to browse by kind without a search keyword.
Use survey_stats first to see what has been analyzed.`,
	}, s.handleSurveySearch)

	addCheckoutTool(s, &mcp.Tool{
		Name:        "survey_list",
		Annotations: readOnlyToolAnnotations(),
		Description: `List codebase survey entries with optional filters.

Returns structural information about the codebase filtered by analyzer,
kind, or file path. Does not require a search query.

**What survey describes:** WHAT the codebase IS — its structure, modules,
entry points, tech stack, and hotspots. NOT code problems (use findings_list
for code health issues).

**When to use:**
- "What modules are in this codebase?" → kind=module
- "Where are the entry points?" → kind=entrypoint
- "What technologies does this use?" → kind=tech_stack
- "What files change most?" → kind=churn
- "What's in src/auth/?" → filter by file path

**Kinds:** module, entrypoint, dependency, tech_stack, churn, submodule, subproject, workspace, arch_pattern
**Analyzers:** topology (structure), entrypoints (entry points), churn (git history)`,
	}, s.handleSurveyList)

	addCheckoutTool(s, &mcp.Tool{
		Name:        "survey_stats",
		Annotations: readOnlyToolAnnotations(),
		Description: `Get an overview of what has been surveyed in the codebase.

Returns total entry count with breakdowns by analyzer and kind.

**Start here** — call this first when asked about codebase structure,
architecture, or technology stack. Then use survey_list or survey_search
to drill into specific areas.

Includes a freshness section showing which git commit each analyzer last
ran at and how many commits behind HEAD it is — if analyzers are stale,
re-run survey_run before trusting the data.

**What survey describes:** WHAT the codebase IS — its structure, modules,
entry points, tech stack, and hotspots. For code PROBLEMS (complexity,
security, duplication), use findings_stats instead.

If counts are zero, run 'aide survey run' or use survey_run to populate.`,
	}, s.handleSurveyStats)

	addCheckoutTool(s, &mcp.Tool{
		Name: "survey_run",
		Description: `Run codebase survey analyzers to populate structural information.

Analyzers scan the codebase to discover:
- **topology**: Packages, workspaces, build systems, tech stack (filesystem view)
- **entrypoints**: main() functions, HTTP handler mounts, CLI roots
- **churn**: Git history hotspots (files/dirs that change most often)
- **modules**: Structural modules found by clustering the import/reference
  graph — what files actually BELONG together, which directory layout can
  hide. Requires the code index ('aide code index').

Run all analyzers (omit analyzer param) or a specific one.
Results are cached and tagged with the git commit at run time — re-run to
refresh after significant changes (survey_stats shows staleness). Output
includes an added/removed diff against the previous run.

**Note:** This is a survey of codebase STRUCTURE. For code health analysis
(complexity, security, duplication), use 'aide findings run' instead.`,
	}, s.handleSurveyRun)

	addCheckoutTool(s, &mcp.Tool{
		Name:        "survey_graph",
		Annotations: readOnlyToolAnnotations(),
		Description: `Build a call graph for a symbol showing callers and callees.

Performs BFS traversal over the code index starting from the named symbol.
Returns a graph of nodes (symbols) and edges (call/type_ref relationships).

**Use cases:**
- "Who calls this function?" → direction=callers
- "What does this function call?" → direction=callees
- "Show the call neighborhood" → direction=both (default)
- "What breaks if I change this?" → direction=callers, max_depth=3 (impact analysis)

**Impact analysis:** Use direction=callers with a higher max_depth to trace the
full blast radius of a change. All transitive callers are potential breakage points.

**How it works:**
- Callees: found by scanning references within the symbol's body line range
- Callers: found by looking up call-site references to the symbol name

**Parameters:**
- symbol (required): Function/method name to start from
- direction: "both" (default), "callers", "callees"
- max_depth: BFS hops from root (default 2, increase for impact analysis)
- max_nodes: Cap on total graph nodes (default 50)

**Note:** Requires the code index to be populated (run 'aide code index').
Computed on demand — not stored. Results reflect the current code index state.`,
	}, s.handleSurveyGraph)
}

// =============================================================================
// Survey MCP Tool Handlers
// =============================================================================

func (s *MCPServer) handleSurveySearch(ctx context.Context, req *mcp.CallToolRequest, input SurveySearchInput) (*mcp.CallToolResult, any, error) {
	scoped, release, routeErr := s.requestCheckout(ctx, req)
	if routeErr != nil {
		return checkoutToolError(routeErr)
	}
	defer release()
	s = scoped
	mcpLog.Printf("tool: survey_search query=%q analyzer=%s kind=%s", input.Query, input.Analyzer, input.Kind)
	span := observe.FromContext(ctx)

	if s.surveyStore() == nil {
		return errorResult("survey store not available"), nil, nil
	}

	opts := survey.SearchOptions{
		Analyzer: input.Analyzer,
		Kind:     input.Kind,
		FilePath: input.FilePath,
		Limit:    input.Limit,
	}

	results, err := s.surveyStore().SearchEntries(input.Query, opts)
	if err != nil {
		return errorResult(fmt.Sprintf("search failed: %v", err)), nil, nil
	}

	if len(results) == 0 {
		return textResult("No survey entries found."), nil, nil
	}

	var sb strings.Builder
	fmt.Fprintf(&sb, "Found %d entries:\n\n", len(results))
	entries := make([]*survey.Entry, 0, len(results))
	for _, r := range results {
		sb.WriteString(formatSurveyEntryLine(r.Entry))
		entries = append(entries, r.Entry)
	}

	respText := sb.String()
	counterfactual := survey.CounterfactualTokensForEntries(s.sourceRoot(), entries)
	recordSurveySavings(span, respText, counterfactual)
	return textResult(respText), nil, nil
}

func (s *MCPServer) handleSurveyList(ctx context.Context, req *mcp.CallToolRequest, input SurveyListInput) (*mcp.CallToolResult, any, error) {
	scoped, release, routeErr := s.requestCheckout(ctx, req)
	if routeErr != nil {
		return checkoutToolError(routeErr)
	}
	defer release()
	s = scoped
	mcpLog.Printf("tool: survey_list analyzer=%s kind=%s file=%s", input.Analyzer, input.Kind, input.FilePath)
	span := observe.FromContext(ctx)

	if s.surveyStore() == nil {
		return errorResult("survey store not available"), nil, nil
	}

	opts := survey.SearchOptions{
		Analyzer: input.Analyzer,
		Kind:     input.Kind,
		FilePath: input.FilePath,
		Limit:    input.Limit,
	}

	results, err := s.surveyStore().ListEntries(opts)
	if err != nil {
		return errorResult(fmt.Sprintf("list failed: %v", err)), nil, nil
	}

	if len(results) == 0 {
		return textResult("No survey entries found."), nil, nil
	}

	var sb strings.Builder
	fmt.Fprintf(&sb, "Found %d entries:\n\n", len(results))
	for _, e := range results {
		sb.WriteString(formatSurveyEntryLine(e))
	}

	respText := sb.String()
	counterfactual := survey.CounterfactualTokensForEntries(s.sourceRoot(), results)
	recordSurveySavings(span, respText, counterfactual)
	return textResult(respText), nil, nil
}

func (s *MCPServer) handleSurveyStats(ctx context.Context, req *mcp.CallToolRequest, input SurveyStatsInput) (*mcp.CallToolResult, any, error) {
	scoped, release, routeErr := s.requestCheckout(ctx, req)
	if routeErr != nil {
		return checkoutToolError(routeErr)
	}
	defer release()
	s = scoped
	mcpLog.Printf("tool: survey_stats")

	if s.surveyStore() == nil {
		return errorResult("survey store not available"), nil, nil
	}

	stats, err := s.surveyStore().Stats(survey.SearchOptions{})
	if err != nil {
		return errorResult(fmt.Sprintf("stats failed: %v", err)), nil, nil
	}

	var sb strings.Builder
	fmt.Fprintf(&sb, "Total survey entries: %d\n\n", stats.Total)

	if len(stats.ByAnalyzer) > 0 {
		sb.WriteString("By analyzer:\n")
		for name, count := range stats.ByAnalyzer {
			fmt.Fprintf(&sb, "  %-14s %d\n", name, count)
		}
		sb.WriteString("\n")
	}

	if len(stats.ByKind) > 0 {
		sb.WriteString("By kind:\n")
		for kind, count := range stats.ByKind {
			fmt.Fprintf(&sb, "  %-14s %d\n", kind, count)
		}
	}

	if lines := surveyFreshnessLines(s.sourceRoot(), stats.ByAnalyzer, func(analyzer string) []*survey.Entry {
		entries, err := s.surveyStore().ListEntries(survey.SearchOptions{Analyzer: analyzer, Limit: 1})
		if err != nil {
			return nil
		}
		return entries
	}); len(lines) > 0 {
		sb.WriteString("\nFreshness (vs git HEAD):\n")
		for _, line := range lines {
			sb.WriteString(line)
			sb.WriteString("\n")
		}
	}

	return textResult(sb.String()), nil, nil
}

// surveyFreshnessLines renders one staleness line per analyzer that has
// stored entries. Whole-analyzer runs share a commit across all rows.
// Analyzers stored before run-commit stamping existed report "unknown".
func surveyFreshnessLines(rootDir string, byAnalyzer map[string]int, listOne func(analyzer string) []*survey.Entry) []string {
	names := make([]string, 0, len(byAnalyzer))
	for name := range byAnalyzer {
		names = append(names, name)
	}
	sort.Strings(names)

	var lines []string
	for _, name := range names {
		if name == survey.AnalyzerEntrypoints {
			lines = append(lines, fmt.Sprintf("  %-14s per file (run_commit on each entry)", name))
			continue
		}
		entries := listOne(name)
		if len(entries) == 0 {
			continue
		}
		runCommit := survey.RunCommitForEntries(entries)
		if runCommit == "" {
			lines = append(lines, fmt.Sprintf("  %-14s unknown — re-run to stamp the current commit", name))
			continue
		}
		f, err := survey.ComputeFreshness(rootDir, runCommit)
		if err != nil || f == nil {
			continue
		}
		lines = append(lines, fmt.Sprintf("  %-14s %.8s — %s", name, runCommit, f))
	}
	return lines
}

func (s *MCPServer) handleSurveyRun(ctx context.Context, req *mcp.CallToolRequest, input SurveyRunInput) (*mcp.CallToolResult, any, error) {
	scoped, release, routeErr := s.requestCheckout(ctx, req)
	if routeErr != nil {
		return checkoutToolError(routeErr)
	}
	defer release()
	s = scoped
	mcpLog.Printf("tool: survey_run analyzer=%s", input.Analyzer)

	// Client mode: analyzers must execute on the daemon, where the stores
	// live — delegate over gRPC.
	if s.grpcClient() != nil {
		runCtx, cancel := context.WithTimeout(ctx, 5*time.Minute)
		defer cancel()
		resp, err := s.grpcClient().Survey.Run(runCtx, &grpcapi.SurveyRunRequest{Analyzer: input.Analyzer})
		if err != nil {
			return errorResult(fmt.Sprintf("survey run on daemon failed: %v", err)), nil, nil
		}
		results := make([]surveyrun.Result, 0, len(resp.Results))
		for _, r := range resp.Results {
			results = append(results, surveyrun.Result{Analyzer: r.Analyzer, Entries: int(r.Entries), Err: r.Error, Summary: r.Summary})
		}
		return surveyRunResult(results), nil, nil
	}

	if s.surveyStore() == nil {
		return errorResult("survey store not available"), nil, nil
	}
	var analyzers []string
	if input.Analyzer != "" {
		analyzers = []string{input.Analyzer}
	}
	results := surveyrun.Run(s.sourceRoot(), analyzers, s.surveyStore(), s.getCodeStore())
	return surveyRunResult(results), nil, nil
}

// Keep successful analyzer output visible when a run is partial, while making
// any analyzer or storage failure part of the MCP result contract as well.
func surveyRunResult(results []surveyrun.Result) *mcp.CallToolResult {
	result := textResult(surveyrun.FormatResults(results))
	for _, analyzer := range results {
		if analyzer.Err != "" {
			result.IsError = true
			break
		}
	}
	return result
}

func (s *MCPServer) handleSurveyGraph(ctx context.Context, req *mcp.CallToolRequest, input SurveyGraphInput) (*mcp.CallToolResult, any, error) {
	scoped, release, routeErr := s.requestCheckout(ctx, req)
	if routeErr != nil {
		return checkoutToolError(routeErr)
	}
	defer release()
	s = scoped
	mcpLog.Printf("tool: survey_graph symbol=%q direction=%s depth=%d nodes=%d", input.Symbol, input.Direction, input.MaxDepth, input.MaxNodes)
	span := observe.FromContext(ctx)

	if input.Symbol == "" {
		return errorResult("symbol name is required"), nil, nil
	}

	codeStore := s.getCodeStore()
	if codeStore == nil {
		return errorResult("code index not available — run 'aide code index' first"), nil, nil
	}

	cg := &codeGrapherAdapter{codeSearcherAdapter: codeSearcherAdapter{store: codeStore}}
	opts := survey.GraphOptions{
		MaxDepth:  input.MaxDepth,
		MaxNodes:  input.MaxNodes,
		Direction: input.Direction,
	}

	graph, err := survey.BuildCallGraph(cg, input.Symbol, opts)
	if err != nil {
		return errorResult(fmt.Sprintf("graph traversal failed: %v", err)), nil, nil
	}

	var sb strings.Builder
	fmt.Fprintf(&sb, "Call graph for %q (depth=%d, direction=%s)\n", graph.Root, graph.Depth, input.Direction)
	if input.Direction == "" {
		// Amend display since BuildCallGraph defaults "" to "both"
		sb.Reset()
		fmt.Fprintf(&sb, "Call graph for %q (depth=%d, direction=both)\n", graph.Root, graph.Depth)
	}
	fmt.Fprintf(&sb, "Nodes: %d, Edges: %d\n\n", len(graph.Nodes), len(graph.Edges))

	if len(graph.Nodes) > 0 {
		sb.WriteString("Nodes:\n")
		for _, n := range graph.Nodes {
			marker := " "
			if n.Name == graph.Root {
				marker = "*"
			}
			fmt.Fprintf(&sb, "  %s %-30s %-10s %s:%d\n", marker, n.Name, n.Kind, n.FilePath, n.Line)
		}
		sb.WriteString("\n")
	}

	if len(graph.Edges) > 0 {
		sb.WriteString("Edges:\n")
		for _, e := range graph.Edges {
			fmt.Fprintf(&sb, "  %s -> %s  (%s at %s:%d)\n", e.From, e.To, e.Kind, e.FilePath, e.Line)
		}
	}

	if len(graph.Nodes) == 0 {
		sb.WriteString("No call relationships found.\n")
	}

	// Counterfactual for a graph query: tokens the agent would have paid to
	// trace this neighbourhood manually via code_references + file reads.
	// Approximated by summing token estimates for distinct files appearing
	// in the graph's nodes — that's the read workload the graph replaces.
	counterfactual := graphCounterfactualTokens(s.sourceRoot(), graph.Nodes)
	respText := sb.String()
	recordSurveySavings(span, respText, counterfactual)
	return textResult(respText), nil, nil
}

// =============================================================================
// Savings attribution for survey handlers
// =============================================================================

// recordSurveySavings stamps the span with response size (Tokens) and the
// counterfactual delta (Saved) — mirroring the pattern established by
// code_outline / code_read_symbol at cmd_mcp_code.go:477. Passing no file path
// to EstimateTokens falls back to the default chars-per-token ratio, which is
// appropriate for aide-generated response text.
func recordSurveySavings(span *observe.Span, respText string, counterfactual int) {
	respTokens := code.EstimateTokens("", len(respText))
	saved := counterfactual - respTokens
	if saved < 0 {
		saved = 0
	}
	span.Tokens(respTokens).Saved(saved)
}

// graphCounterfactualTokens estimates the cost of deriving a call graph
// manually — reading each distinct file the graph nodes reference. Graph
// nodes come from the code index rather than the survey store, so they
// never carry cached est_tokens; CounterfactualTokensForEntries falls back
// to a live file-stat for each one.
func graphCounterfactualTokens(rootDir string, nodes []survey.GraphNode) int {
	if len(nodes) == 0 {
		return 0
	}
	seen := make(map[string]struct{}, len(nodes))
	entries := make([]*survey.Entry, 0, len(nodes))
	for _, n := range nodes {
		if n.FilePath == "" {
			continue
		}
		if _, dup := seen[n.FilePath]; dup {
			continue
		}
		seen[n.FilePath] = struct{}{}
		entries = append(entries, &survey.Entry{FilePath: n.FilePath})
	}
	return survey.CounterfactualTokensForEntries(rootDir, entries)
}

// =============================================================================
// CodeSearcher Adapter — bridges store.CodeIndexStore to survey.CodeSearcher
// =============================================================================

// codeSearcherAdapter wraps a store.CodeIndexStore to implement survey.CodeSearcher.
// This lives in cmd/aide/ because it can import both pkg/store and pkg/survey
// without creating an import cycle.
type codeSearcherAdapter struct {
	store store.CodeIndexStore
}

func (a *codeSearcherAdapter) FindSymbols(query string, kind string, limit int) ([]survey.SymbolHit, error) {
	opts := code.SearchOptions{
		Kind:  kind,
		Limit: limit,
	}
	results, err := a.store.SearchSymbols(query, opts)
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
			EndLine:  r.Symbol.EndLine, // callee scans need the body range; 0 = empty range = no callees
			Language: r.Symbol.Language,
		})
	}
	return hits, nil
}

func (a *codeSearcherAdapter) FindReferences(symbolName string, kind string, limit int) ([]survey.ReferenceHit, error) {
	opts := code.ReferenceSearchOptions{
		SymbolName: symbolName,
		Kind:       kind,
		Limit:      limit,
	}
	results, err := a.store.SearchReferences(opts)
	if err != nil {
		return nil, err
	}
	hits := make([]survey.ReferenceHit, 0, len(results))
	for _, r := range results {
		hits = append(hits, survey.ReferenceHit{
			Symbol:   r.SymbolName,
			Kind:     r.Kind,
			FilePath: r.FilePath,
			Line:     r.Line,
		})
	}
	return hits, nil
}

// =============================================================================
// CodeGrapher Adapter — extends codeSearcherAdapter for call-graph traversal
// =============================================================================

// codeGrapherAdapter wraps a store.CodeIndexStore to implement survey.CodeGrapher.
// It embeds codeSearcherAdapter for FindSymbols/FindReferences, and adds
// GetFileReferences and GetContainingSymbol needed by BuildCallGraph.
type codeGrapherAdapter struct {
	codeSearcherAdapter
}

func (a *codeGrapherAdapter) GetFileReferences(filePath string) ([]survey.ReferenceHit, error) {
	refs, err := a.store.GetFileReferences(filePath)
	if err != nil {
		return nil, err
	}
	hits := make([]survey.ReferenceHit, 0, len(refs))
	for _, r := range refs {
		hits = append(hits, survey.ReferenceHit{
			Symbol:   r.SymbolName,
			Kind:     r.Kind,
			FilePath: r.FilePath,
			Line:     r.Line,
		})
	}
	return hits, nil
}

func (a *codeGrapherAdapter) GetContainingSymbol(filePath string, line int) (*survey.SymbolHit, error) {
	sym, err := a.store.GetContainingSymbol(filePath, line)
	if err != nil {
		return nil, err
	}
	if sym == nil {
		return nil, nil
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

// =============================================================================
// Formatting Helpers
// =============================================================================

func formatSurveyEntryLine(e *survey.Entry) string {
	kind := strings.ToUpper(e.Kind)
	loc := e.Name
	if e.FilePath != "" {
		loc = e.FilePath
	}
	return fmt.Sprintf("[%s] %s - %s (%s)\n", kind, loc, e.Title, e.Analyzer)
}
