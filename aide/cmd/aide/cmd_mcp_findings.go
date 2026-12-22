package main

import (
	"context"
	"fmt"
	"strings"

	"github.com/jmylchreest/aide/aide/pkg/findings"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// =============================================================================
// Findings MCP Tool Input Types
// =============================================================================

type FindingsSearchInput struct {
	CheckoutInput
	Query           string `json:"query" jsonschema:"Search query for finding titles and details. Supports Bleve query syntax."`
	Analyzer        string `json:"analyzer,omitempty" jsonschema:"Filter by analyzer: complexity, coupling, secrets, clones, security, deadcode, todos, review"`
	Severity        string `json:"severity,omitempty" jsonschema:"Filter by severity: critical, warning, info"`
	FilePath        string `json:"file,omitempty" jsonschema:"Filter by file path pattern (substring match)"`
	Category        string `json:"category,omitempty" jsonschema:"Filter by category"`
	Limit           int    `json:"limit,omitempty" jsonschema:"Maximum results (default 20)"`
	IncludeAccepted bool   `json:"include_accepted,omitempty" jsonschema:"Include accepted/acknowledged findings (hidden by default)"`
}

type FindingsListInput struct {
	CheckoutInput
	Analyzer        string `json:"analyzer,omitempty" jsonschema:"Filter by analyzer: complexity, coupling, secrets, clones, security, deadcode, todos, review"`
	Severity        string `json:"severity,omitempty" jsonschema:"Filter by severity: critical, warning, info"`
	FilePath        string `json:"file,omitempty" jsonschema:"Filter by file path pattern (substring match)"`
	Category        string `json:"category,omitempty" jsonschema:"Filter by category"`
	Limit           int    `json:"limit,omitempty" jsonschema:"Maximum results (default 100)"`
	IncludeAccepted bool   `json:"include_accepted,omitempty" jsonschema:"Include accepted/acknowledged findings (hidden by default)"`
}

type FindingsStatsInput struct {
	CheckoutInput
	IncludeAccepted bool `json:"include_accepted,omitempty" jsonschema:"Include accepted/acknowledged findings in counts (hidden by default)"`
}

type FindingsAcceptInput struct {
	CheckoutInput
	IDs      []string `json:"ids,omitempty" jsonschema:"List of finding IDs to accept"`
	All      bool     `json:"all,omitempty" jsonschema:"Accept all findings (optionally filtered by analyzer, severity, file, category)"`
	Analyzer string   `json:"analyzer,omitempty" jsonschema:"Filter by analyzer: complexity, coupling, secrets, clones, security, deadcode, todos, review"`
	Severity string   `json:"severity,omitempty" jsonschema:"Filter by severity: critical, warning, info"`
	FilePath string   `json:"file,omitempty" jsonschema:"Filter by file path pattern (substring match)"`
	Category string   `json:"category,omitempty" jsonschema:"Filter by category"`
}

// =============================================================================
// Findings MCP Tool Registration
// =============================================================================

func (s *MCPServer) registerFindingsTools() {
	mcpLog.Printf("findings tools: registered")
	addCheckoutTool(s, &mcp.Tool{
		Name:        "findings_report",
		Description: "Record one evidence-backed review issue at a file and line. Include a relevant decision topic when known. Do not duplicate scanner results or record speculation. Review findings survive scans.",
	}, s.handleFindingsReport)
	addCheckoutTool(s, &mcp.Tool{
		Name:        "findings_resolve",
		Description: "Remove one review finding by ID only after verifying the fix. Does not accept risk or suppress future reports. Scanner findings require a rescan.",
	}, s.handleFindingsResolve)

	addCheckoutTool(s, &mcp.Tool{
		Name:        "findings_search",
		Annotations: readOnlyToolAnnotations(),
		Description: `Search static analysis and review findings by keyword using full-text search.

Searches finding titles and details — use when you need to find findings
about a specific function, pattern, or issue type by name.

**Examples:**
- "AWS" → finds hardcoded AWS credentials
- "complexity" → finds high-complexity functions
- "clone" → finds duplicated code regions

Filter by analyzer (complexity, coupling, secrets, clones, security, deadcode, todos, review),
severity (critical, warning, info), file path, or category.

**Tip:** Use findings_list instead when browsing by category without a specific keyword.
Use findings_report to record review evidence alongside scanner results.`,
	}, s.handleFindingsSearch)

	addCheckoutTool(s, &mcp.Tool{
		Name:        "findings_list",
		Annotations: readOnlyToolAnnotations(),
		Description: `List static analysis and review findings with optional filters.

Returns findings filtered by analyzer, severity, file path, or category.
Does not require a search query — use this to browse or get all findings for a file.

**When to use:**
- "What issues are in src/auth?" → filter by file
- "Show me all critical findings" → filter by severity
- "Any secrets in the codebase?" → filter by analyzer=secrets
- "What's duplicated?" → filter by analyzer=clones

**Analyzers:** complexity, coupling, secrets, clones, security, deadcode, todos, review
**Severities:** critical (act now), warning (should fix), info (consider)`,
	}, s.handleFindingsList)

	addCheckoutTool(s, &mcp.Tool{
		Name:        "findings_stats",
		Annotations: readOnlyToolAnnotations(),
		Description: `Get a health overview of the codebase from static analysis.

Returns total finding count with breakdowns by analyzer and severity.
Analyzers detect: complexity hotspots, hardcoded secrets, code duplication, import coupling, security vulnerabilities, and dead code (unreferenced symbols).

**Start here** — call this first when asked about code quality, technical debt,
security concerns, or before a code review. Then use findings_list or findings_search
to drill into specific areas.

If counts are zero, findings need to be generated — they are populated automatically
by the file watcher, or manually via 'aide findings run <analyzer>'.`,
	}, s.handleFindingsStats)

	addCheckoutTool(s, &mcp.Tool{
		Name: "findings_accept",
		Description: `Accept (acknowledge) findings so they are hidden from list/search/stats output.

Accepted findings remain in the database but are excluded by default.
Use this to mark known issues as reviewed or intentionally accepted.

**Usage:**
- Pass specific finding IDs to accept individual findings
- Set "all" to true (with optional filters) to bulk-accept findings
- Cannot combine explicit IDs with the "all" flag

**Examples:**
- Accept by IDs: {"ids": ["ABC123", "DEF456"]}
- Accept all complexity: {"all": true, "analyzer": "complexity"}
- Accept all critical: {"all": true, "severity": "critical"}`,
	}, s.handleFindingsAccept)
}

// =============================================================================
// Findings MCP Tool Handlers
// =============================================================================

func (s *MCPServer) handleFindingsSearch(ctx context.Context, req *mcp.CallToolRequest, input FindingsSearchInput) (*mcp.CallToolResult, any, error) {
	scoped, release, routeErr := s.requestCheckout(ctx, req)
	if routeErr != nil {
		return checkoutToolError(routeErr)
	}
	defer release()
	s = scoped
	mcpLog.Printf("tool: findings_search query=%q analyzer=%s severity=%s", input.Query, input.Analyzer, input.Severity)

	if s.findingsStore() == nil {
		return errorResult("findings store not available"), nil, nil
	}

	opts := findings.SearchOptions{
		Analyzer:        input.Analyzer,
		Severity:        input.Severity,
		FilePath:        input.FilePath,
		Category:        input.Category,
		Limit:           input.Limit,
		IncludeAccepted: input.IncludeAccepted,
	}

	results, err := s.findingsStore().SearchFindings(input.Query, opts)
	if err != nil {
		return errorResult(fmt.Sprintf("search failed: %v", err)), nil, nil
	}

	if len(results) == 0 {
		return textResult("No findings found."), nil, nil
	}

	var sb strings.Builder
	fmt.Fprintf(&sb, "Found %d findings:\n\n", len(results))
	for _, r := range results {
		f := r.Finding
		sb.WriteString(formatFindingLine(f))
	}

	return textResult(sb.String()), nil, nil
}

func (s *MCPServer) handleFindingsList(ctx context.Context, req *mcp.CallToolRequest, input FindingsListInput) (*mcp.CallToolResult, any, error) {
	scoped, release, routeErr := s.requestCheckout(ctx, req)
	if routeErr != nil {
		return checkoutToolError(routeErr)
	}
	defer release()
	s = scoped
	mcpLog.Printf("tool: findings_list analyzer=%s severity=%s file=%s", input.Analyzer, input.Severity, input.FilePath)

	if s.findingsStore() == nil {
		return errorResult("findings store not available"), nil, nil
	}

	opts := findings.SearchOptions{
		Analyzer:        input.Analyzer,
		Severity:        input.Severity,
		FilePath:        input.FilePath,
		Category:        input.Category,
		Limit:           input.Limit,
		IncludeAccepted: input.IncludeAccepted,
	}

	results, err := s.findingsStore().ListFindings(opts)
	if err != nil {
		return errorResult(fmt.Sprintf("list failed: %v", err)), nil, nil
	}

	if len(results) == 0 {
		return textResult("No findings found."), nil, nil
	}

	var sb strings.Builder
	fmt.Fprintf(&sb, "Found %d findings:\n\n", len(results))
	for _, f := range results {
		sb.WriteString(formatFindingLine(f))
	}

	return textResult(sb.String()), nil, nil
}

func (s *MCPServer) handleFindingsStats(ctx context.Context, req *mcp.CallToolRequest, input FindingsStatsInput) (*mcp.CallToolResult, any, error) {
	scoped, release, routeErr := s.requestCheckout(ctx, req)
	if routeErr != nil {
		return checkoutToolError(routeErr)
	}
	defer release()
	s = scoped
	mcpLog.Printf("tool: findings_stats")

	if s.findingsStore() == nil {
		return errorResult("findings store not available"), nil, nil
	}

	stats, err := s.findingsStore().Stats(findings.SearchOptions{IncludeAccepted: input.IncludeAccepted})
	if err != nil {
		return errorResult(fmt.Sprintf("stats failed: %v", err)), nil, nil
	}

	var sb strings.Builder
	fmt.Fprintf(&sb, "Total findings: %d\n\n", stats.Total)

	if len(stats.ByAnalyzer) > 0 {
		sb.WriteString("By analyser:\n")
		for name, count := range stats.ByAnalyzer {
			fmt.Fprintf(&sb, "  %-12s %d\n", name, count)
		}
		sb.WriteString("\n")
	}

	if len(stats.BySeverity) > 0 {
		sb.WriteString("By severity:\n")
		for sev, count := range stats.BySeverity {
			fmt.Fprintf(&sb, "  %-12s %d\n", sev, count)
		}
	}

	return textResult(sb.String()), nil, nil
}

func (s *MCPServer) handleFindingsAccept(ctx context.Context, req *mcp.CallToolRequest, input FindingsAcceptInput) (*mcp.CallToolResult, any, error) {
	scoped, release, routeErr := s.requestCheckout(ctx, req)
	if routeErr != nil {
		return checkoutToolError(routeErr)
	}
	defer release()
	s = scoped
	mcpLog.Printf("tool: findings_accept ids=%v all=%v analyzer=%s severity=%s", input.IDs, input.All, input.Analyzer, input.Severity)

	if s.findingsStore() == nil {
		return errorResult("findings store not available"), nil, nil
	}

	hasFilter := input.All || input.Analyzer != "" || input.Severity != "" || input.FilePath != "" || input.Category != ""

	if len(input.IDs) == 0 && !hasFilter {
		return errorResult("provide finding IDs or set 'all' to true with optional filters"), nil, nil
	}
	if len(input.IDs) > 0 && hasFilter {
		return errorResult("cannot combine explicit IDs with filter flags (all, analyzer, etc.)"), nil, nil
	}

	var count int
	var err error
	if len(input.IDs) > 0 {
		count, err = s.findingsStore().AcceptFindings(input.IDs)
	} else {
		opts := findings.SearchOptions{
			Analyzer: input.Analyzer,
			Severity: input.Severity,
			FilePath: input.FilePath,
			Category: input.Category,
		}
		count, err = s.findingsStore().AcceptFindingsByFilter(opts)
	}
	if err != nil {
		return errorResult(fmt.Sprintf("accept failed: %v", err)), nil, nil
	}

	return textResult(fmt.Sprintf("Accepted %d findings.", count)), nil, nil
}

// =============================================================================
// Formatting Helpers
// =============================================================================

func formatFindingLine(f *findings.Finding) string {
	severity := strings.ToUpper(f.Severity)
	if f.Accepted {
		severity += " accepted"
	}
	loc := f.FilePath
	if f.Line > 0 {
		loc = fmt.Sprintf("%s:%d", f.FilePath, f.Line)
	}
	if f.Analyzer == findings.AnalyzerReview {
		topic := ""
		if t := f.Metadata["decision"]; t != "" {
			topic = ", decision " + t
		}
		return fmt.Sprintf("[%s] %s - %s (review via %s%s, ID %s)\n  %s\n", severity, loc, f.Title, f.Category, topic, f.ID, f.Detail)
	}
	return fmt.Sprintf("[%s] %s - %s (%s)\n", severity, loc, f.Title, f.Analyzer)
}
