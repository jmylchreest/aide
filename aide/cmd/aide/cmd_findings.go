package main

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/jmylchreest/aide/aide/pkg/aideignore"
	"github.com/jmylchreest/aide/aide/pkg/findings"
	"github.com/jmylchreest/aide/aide/pkg/findings/clone"
	"github.com/jmylchreest/aide/aide/pkg/grammar"
	"github.com/jmylchreest/aide/aide/pkg/store"
)

// getFindingsStorePath returns the directory for findings data.
func getFindingsStorePath(dbPath string) (string, error) {
	dir, err := analysisDir(dbPath, store.CheckoutRoot(dbPath))
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "findings"), nil
}

// cmdFindingsDispatcher routes findings subcommands.
func cmdFindingsDispatcher(dbPath string, args []string) error {
	return dispatchSubcmd("findings", args, printFindingsUsage, []subcmd{
		{name: "report", handler: func(a []string) error { return cmdReview(dbPath, a, false) }},
		{name: "resolve", handler: func(a []string) error { return cmdReview(dbPath, a, true) }},
		{name: "run", handler: func(a []string) error { return cmdFindingsRun(dbPath, a) }},
		{name: "search", handler: func(a []string) error { return cmdFindingsSearch(dbPath, a) }},
		{name: "list", handler: func(a []string) error { return cmdFindingsList(dbPath, a) }},
		{name: "stats", handler: func(a []string) error { return cmdFindingsStats(dbPath, a) }},
		{name: "accept", handler: func(a []string) error { return cmdFindingsAccept(dbPath, a) }},
		{name: "clear", handler: func(a []string) error { return cmdFindingsClear(dbPath, a) }},
	})
}

func printFindingsUsage() {
	fmt.Printf(`aide findings - Run analysers and manage scan and review findings

Usage:
  aide findings <subcommand> [arguments]

Subcommands:
  report     Record a review with --file=PATH --line=N --title=TEXT --evidence=TEXT
             [--decision=TOPIC] [--severity=warning|info|critical] [--json]
  resolve    Remove a verified fixed review by ID
  run        Run one or more static analysers
  search     Search findings by keyword
  list       List findings with optional filters
  stats      Show finding statistics
  accept     Mark findings as accepted/acknowledged
  clear      Clear findings (all or by analyser)

Options:
  run <analyser> [paths...]:
    Analysers: complexity, coupling, secrets, clones, security, deadcode, todos, all
    --threshold=N    Complexity threshold (default %d)
    --fan-out=N      Coupling fan-out threshold (default %d)
    --fan-in=N       Coupling fan-in threshold (default %d)
    --window=N          Clone window size in tokens (default %d)
    --min-lines=N       Clone minimum line span (default %d)
    --min-match-count=N Clone minimum matching windows per region (default %d)
    --max-bucket=N      Clone max locations per hash bucket (default %d, 0=unlimited)
    --min-similarity=F  Clone minimum similarity ratio 0.0-1.0 (default %.1f)
    --min-severity=SEV  Clone minimum severity to emit: info, warning, critical
                        (default %s — info-level clones are dropped)
    --include-exported  Deadcode: also analyse symbols flagged as exported by the
                        language pack (default skips them; exported symbols are
                        public API and can be referenced from outside the index)
    --no-validate       Secrets: skip live validation (default)

  search <query>:
    --analyser=NAME     Filter by analyser (complexity, coupling, secrets, clones, security, deadcode, todos, review)
    --severity=LEVEL    Filter by severity (critical, warning, info)
    --file=PATH         Filter by file path pattern (substring)
    --category=CAT      Filter by category
    --limit=N           Max results (default %d, 0 for no limit)
    --include-accepted  Include accepted findings (hidden by default)
    --json              Output as JSON

  list:
    --analyser=NAME     Filter by analyser
    --severity=LEVEL    Filter by severity
    --file=PATH         Filter by file path pattern
    --category=CAT      Filter by category
    --limit=N           Max results (default %d, 0 for no limit)
    --include-accepted  Include accepted findings (hidden by default)
    --json              Output as JSON

  stats:
    --include-accepted  Include accepted findings in counts

  accept [IDs...]:
    Accept (acknowledge) findings so they are hidden from list/search/stats.
    --all               Accept all findings
    --analyser=NAME     Accept findings for this analyser
    --severity=LEVEL    Accept findings with this severity
    --file=PATH         Accept findings matching this file path
    --category=CAT      Accept findings matching this category

  clear [--analyser=NAME]:
    Clears all findings, or only findings for the specified analyser.

Note: --analyzer is accepted as an alias for --analyser.

Examples:
  aide findings run complexity .
  aide findings run all src/
  aide findings run secrets --no-validate .
  aide findings stats
  aide findings list --analyser=complexity --severity=critical
  aide findings search "cyclomatic"
  aide findings list --file=src/auth
  aide findings accept ABCDEF123456 GHIJKL789012
  aide findings accept --all --analyser=complexity
  aide findings clear --analyser=secrets
`, findings.DefaultComplexityThreshold, findings.DefaultFanOutThreshold, findings.DefaultFanInThreshold,
		clone.DefaultWindowSize, clone.DefaultMinCloneLines, clone.DefaultMinMatchCount,
		clone.DefaultMaxBucketSize, clone.DefaultMinSimilarity, clone.DefaultMinSeverity,
		findings.DefaultSearchLimit, findings.DefaultListLimit)
}

// findingsRunOpts groups parsed CLI options for cmdFindingsRun.
type findingsRunOpts struct {
	threshold       int
	fanOut, fanIn   int
	windowSize      int
	minCloneLines   int
	minMatchCount   int
	maxBucket       int
	minSimilarity   float64
	minSeverity     string
	includeExported bool
}

func parseFindingsRunOpts(subargs []string, cfg findingsConfig) (findingsRunOpts, error) {
	var o findingsRunOpts
	var err error
	if o.threshold, err = resolveIntOpt(subargs, "--threshold=", cfg.Complexity.Threshold, findings.DefaultComplexityThreshold); err != nil {
		return o, err
	}
	if o.fanOut, err = resolveIntOpt(subargs, "--fan-out=", cfg.Coupling.FanOut, findings.DefaultFanOutThreshold); err != nil {
		return o, err
	}
	if o.fanIn, err = resolveIntOpt(subargs, "--fan-in=", cfg.Coupling.FanIn, findings.DefaultFanInThreshold); err != nil {
		return o, err
	}
	if o.windowSize, err = resolveIntOpt(subargs, "--window=", cfg.Clones.WindowSize, clone.DefaultWindowSize); err != nil {
		return o, err
	}
	if o.minCloneLines, err = resolveIntOpt(subargs, "--min-lines=", cfg.Clones.MinLines, clone.DefaultMinCloneLines); err != nil {
		return o, err
	}
	// 0 fallback → clone.Config.defaults() resolves zero → default at runtime.
	if o.minMatchCount, err = resolveIntOpt(subargs, "--min-match-count=", cfg.Clones.MinMatchCount, 0); err != nil {
		return o, err
	}
	if o.maxBucket, err = resolveIntOpt(subargs, "--max-bucket=", cfg.Clones.MaxBucketSize, 0); err != nil {
		return o, err
	}
	if o.minSimilarity, err = resolveFloatOpt(subargs, "--min-similarity=", cfg.Clones.MinSimilarity, 0.0); err != nil {
		return o, err
	}
	if o.minSeverity, err = resolveSeverityOpt(subargs, "--min-severity=", cfg.Clones.MinSeverity, clone.DefaultMinSeverity); err != nil {
		return o, err
	}
	o.includeExported = hasFlag(subargs, "--include-exported")
	return o, nil
}

// cmdFindingsRun runs one or more static analyzers and stores findings.
func cmdFindingsRun(dbPath string, args []string) error {
	if len(args) < 1 {
		return fmt.Errorf("usage: aide findings run <analyser|all> [paths...] [options]")
	}

	analyzerName := args[0]
	subargs := args[1:]

	// Parse paths (non-flag arguments).
	var paths []string
	for _, arg := range subargs {
		if !strings.HasPrefix(arg, "--") {
			paths = append(paths, arg)
		}
	}
	if len(paths) == 0 {
		paths = []string{"."}
	}

	// Defaults come from .aide/config/aide.json, falling back to hardcoded values.
	// CLI flags override everything.
	projectRoot := store.CheckoutRoot(dbPath)
	cfg := loadFindingsConfig(projectRoot)

	opts, err := parseFindingsRunOpts(subargs, cfg)
	if err != nil {
		return err
	}

	// Determine which analyzers to run.
	analyzers := []string{analyzerName}
	if analyzerName == "all" {
		analyzers = []string{
			findings.AnalyzerComplexity,
			findings.AnalyzerCoupling,
			findings.AnalyzerSecrets,
			findings.AnalyzerClones,
			findings.AnalyzerSecurity,
			findings.AnalyzerDeadCode,
			findings.AnalyzerTodos,
		}
	}

	// Open backend for storing results.
	backend, err := NewBackend(dbPath)
	if err != nil {
		return fmt.Errorf("failed to create backend: %w", err)
	}
	defer backend.Close()

	// Load .aideignore from project root.
	ignore, err := aideignore.New(projectRoot)
	if err != nil {
		return fmt.Errorf("failed to load .aideignore: %w", err)
	}

	// Create a properly-configured grammar loader for analysers that need tree-sitter.
	loader := newGrammarLoader(dbPath, nil)

	totalFindings := 0

	for _, name := range analyzers {
		switch name {
		case findings.AnalyzerComplexity:
			n, err := runComplexityAnalyzer(backend, paths, opts.threshold, ignore, loader, projectRoot)
			if err != nil {
				return fmt.Errorf("complexity analyser failed: %w", err)
			}
			totalFindings += n

		case findings.AnalyzerCoupling:
			n, err := runCouplingAnalyzer(backend, paths, opts.fanOut, opts.fanIn, ignore, projectRoot)
			if err != nil {
				return fmt.Errorf("coupling analyser failed: %w", err)
			}
			totalFindings += n

		case findings.AnalyzerSecrets:
			n, err := runSecretsAnalyzer(backend, paths, ignore)
			if err != nil {
				return fmt.Errorf("secrets analyser failed: %w", err)
			}
			totalFindings += n

		case findings.AnalyzerClones:
			n, err := runClonesAnalyzer(backend, paths, opts.windowSize, opts.minCloneLines, opts.minMatchCount, opts.maxBucket, opts.minSimilarity, opts.minSeverity, ignore, loader)
			if err != nil {
				return fmt.Errorf("clones analyser failed: %w", err)
			}
			totalFindings += n

		case findings.AnalyzerSecurity:
			n, err := runSecurityAnalyzer(backend, paths, ignore, projectRoot)
			if err != nil {
				return fmt.Errorf("security analyser failed: %w", err)
			}
			totalFindings += n

		case findings.AnalyzerDeadCode:
			n, err := runDeadCodeAnalyzer(backend, opts.includeExported)
			if err != nil {
				return fmt.Errorf("deadcode analyser failed: %w", err)
			}
			totalFindings += n

		case findings.AnalyzerTodos:
			n, err := runTodosAnalyzer(backend, paths, ignore, projectRoot)
			if err != nil {
				return fmt.Errorf("todos analyser failed: %w", err)
			}
			totalFindings += n

		default:
			return fmt.Errorf("unknown analyser: %s (valid: complexity, coupling, secrets, clones, security, deadcode, todos, all)", name)
		}
	}

	fmt.Printf("\nTotal: %d findings stored\n", totalFindings)
	return nil
}

func runComplexityAnalyzer(backend *Backend, paths []string, threshold int, ignore *aideignore.Matcher, loader grammar.Loader, root string) (int, error) {
	fmt.Printf("Running complexity analyser (threshold=%d)...\n", threshold)

	cfg := findings.ComplexityConfig{
		Threshold:   threshold,
		Paths:       paths,
		ProjectRoot: root,
		Ignore:      ignore,
		Loader:      loader,
		ProgressFn: func(path string, count int) {
			if count > 0 {
				fmt.Printf("  %s: %d findings\n", path, count)
			}
		},
	}

	ff, result, err := findings.AnalyzeComplexity(cfg)
	if err != nil {
		return 0, err
	}

	fmt.Printf("  Analysed %d files, skipped %d, found %d issues (%s)\n",
		result.FilesAnalyzed, result.FilesSkipped, result.FindingsCount, result.Duration.Round(1_000_000))

	if err := backend.ReplaceFindingsForAnalyzer(findings.AnalyzerComplexity, ff); err != nil {
		return 0, fmt.Errorf("failed to store findings: %w", err)
	}

	return len(ff), nil
}

func runCouplingAnalyzer(backend *Backend, paths []string, fanOut, fanIn int, ignore *aideignore.Matcher, root string) (int, error) {
	fmt.Printf("Running coupling analyser (fan-out=%d, fan-in=%d)...\n", fanOut, fanIn)

	cfg := findings.CouplingConfig{
		FanOutThreshold: fanOut,
		FanInThreshold:  fanIn,
		Paths:           paths,
		ProjectRoot:     root,
		Ignore:          ignore,
	}

	ff, result, err := findings.AnalyzeCoupling(cfg)
	if err != nil {
		return 0, err
	}

	fmt.Printf("  Analysed %d files, found %d issues, %d cycles (%s)\n",
		result.FilesAnalyzed, result.FindingsCount, result.CyclesFound, result.Duration.Round(1_000_000))

	if err := backend.ReplaceFindingsForAnalyzer(findings.AnalyzerCoupling, ff); err != nil {
		return 0, fmt.Errorf("failed to store findings: %w", err)
	}

	return len(ff), nil
}

func runSecretsAnalyzer(backend *Backend, paths []string, ignore *aideignore.Matcher) (int, error) {
	fmt.Printf("Running secrets analyser...\n")

	cfg := findings.SecretsConfig{
		Paths:          paths,
		ProjectRoot:    store.CheckoutRoot(backend.dbPath),
		SkipValidation: true,
		Ignore:         ignore,
	}

	ff, result, err := findings.AnalyzeSecrets(cfg)
	if err != nil {
		return 0, err
	}

	fmt.Printf("  Scanned %d files (skipped %d), %d rules, found %d secrets (%s)\n",
		result.FilesScanned, result.FilesSkipped, result.RulesLoaded, result.FindingsCount, result.Duration.Round(1_000_000))

	if err := backend.ReplaceFindingsForAnalyzer(findings.AnalyzerSecrets, ff); err != nil {
		return 0, fmt.Errorf("failed to store findings: %w", err)
	}

	return len(ff), nil
}

func runTodosAnalyzer(backend *Backend, paths []string, ignore *aideignore.Matcher, root string) (int, error) {
	fmt.Printf("Running todos analyser...\n")

	cfg := findings.TodosConfig{
		Paths:       paths,
		ProjectRoot: root,
		Ignore:      ignore,
	}

	ff, result, err := findings.AnalyzeTodos(cfg)
	if err != nil {
		return 0, err
	}

	fmt.Printf("  Analysed %d files (skipped %d), found %d todos (%s)\n",
		result.FilesAnalyzed, result.FilesSkipped, result.FindingsCount, result.Duration.Round(1_000_000))

	if err := backend.ReplaceFindingsForAnalyzer(findings.AnalyzerTodos, ff); err != nil {
		return 0, fmt.Errorf("failed to store findings: %w", err)
	}

	return len(ff), nil
}

func runSecurityAnalyzer(backend *Backend, paths []string, ignore *aideignore.Matcher, root string) (int, error) {
	fmt.Printf("Running security analyser...\n")

	cfg := findings.SecurityConfig{
		Paths:       paths,
		ProjectRoot: root,
		Ignore:      ignore,
		ProgressFn: func(path string, count int) {
			if count > 0 {
				fmt.Printf("  %s: %d findings\n", path, count)
			}
		},
	}

	ff, result, err := findings.AnalyzeSecurity(cfg)
	if err != nil {
		return 0, err
	}

	fmt.Printf("  Analysed %d files (skipped %d), found %d issues (%s)\n",
		result.FilesAnalyzed, result.FilesSkipped, result.FindingsCount, result.Duration.Round(1_000_000))

	if err := backend.ReplaceFindingsForAnalyzer(findings.AnalyzerSecurity, ff); err != nil {
		return 0, fmt.Errorf("failed to store findings: %w", err)
	}

	return len(ff), nil
}

func runClonesAnalyzer(backend *Backend, paths []string, windowSize, minLines, minMatchCount, maxBucket int, minSimilarity float64, minSeverity string, ignore *aideignore.Matcher, loader grammar.Loader) (int, error) {
	// Show effective values (clone.Config.defaults() resolves zero → default).
	effWindow, effMinLines := windowSize, minLines
	if effWindow <= 0 {
		effWindow = clone.DefaultWindowSize
	}
	if effMinLines <= 0 {
		effMinLines = clone.DefaultMinCloneLines
	}
	effMinMatch := minMatchCount
	if effMinMatch <= 0 {
		effMinMatch = clone.DefaultMinMatchCount
	}
	effMaxBucket := maxBucket
	if effMaxBucket <= 0 {
		effMaxBucket = clone.DefaultMaxBucketSize
	}
	effMinSev := minSeverity
	if effMinSev == "" {
		effMinSev = clone.DefaultMinSeverity
	}
	fmt.Printf("Running clone detection (window=%d, min-lines=%d, min-match-count=%d, max-bucket=%d, min-similarity=%.2f, min-severity=%s)...\n",
		effWindow, effMinLines, effMinMatch, effMaxBucket, minSimilarity, effMinSev)

	cfg := clone.Config{
		WindowSize:    windowSize,
		MinCloneLines: minLines,
		MinMatchCount: minMatchCount,
		MaxBucketSize: maxBucket,
		MinSimilarity: minSimilarity,
		MinSeverity:   minSeverity,
		Paths:         paths,
		Ignore:        ignore,
		Loader:        loader,
	}

	ff, result, err := clone.DetectClones(cfg)
	if err != nil {
		return 0, err
	}

	fmt.Printf("  Analysed %d files (skipped %d), %d clone groups, %d findings (%s)\n",
		result.FilesAnalyzed, result.FilesSkipped, result.CloneGroups, result.FindingsCount, result.Duration.Round(1_000_000))
	if result.BucketsSkipped > 0 || result.CollisionsFiltered > 0 {
		fmt.Printf("  Noise reduction: %d boilerplate buckets skipped, %d hash collisions filtered\n",
			result.BucketsSkipped, result.CollisionsFiltered)
	}

	if err := backend.ReplaceFindingsForAnalyzer(findings.AnalyzerClones, ff); err != nil {
		return 0, fmt.Errorf("failed to store findings: %w", err)
	}

	return len(ff), nil
}

func cmdFindingsSearch(dbPath string, args []string) error {
	if len(args) < 1 {
		return fmt.Errorf("usage: aide findings search <query> [--analyser=NAME] [--severity=LEVEL] [--limit=N]")
	}

	// Parse query (first non-flag argument)
	var query string
	for _, arg := range args {
		if !strings.HasPrefix(arg, "--") {
			query = arg
			break
		}
	}
	if query == "" {
		return fmt.Errorf("query is required")
	}

	// Parse options
	analyzer := parseFlag(args, "--analyzer=")
	severity := parseFlag(args, "--severity=")
	filePath := parseFlag(args, "--file=")
	category := parseFlag(args, "--category=")
	limit, err := parseIntFlag(args, "--limit=", findings.DefaultSearchLimit)
	if err != nil {
		return err
	}
	jsonOutput := hasFlag(args, "--json")
	includeAccepted := hasFlag(args, "--include-accepted")

	backend, err := NewBackend(dbPath)
	if err != nil {
		return fmt.Errorf("failed to create backend: %w", err)
	}
	defer backend.Close()

	// limit=0 means no limit; negative values from the store mean unlimited.
	var storeLimit int
	if limit <= 0 {
		storeLimit = -1
	} else {
		storeLimit = limit + 1 // Fetch one extra to detect truncation.
	}

	opts := findings.SearchOptions{
		Analyzer:        analyzer,
		Severity:        severity,
		FilePath:        filePath,
		Category:        category,
		Limit:           storeLimit,
		IncludeAccepted: includeAccepted,
	}

	results, err := backend.SearchFindings(query, opts)
	if err != nil {
		return fmt.Errorf("search failed: %w", err)
	}

	if len(results) == 0 {
		fmt.Println("No findings found")
		return nil
	}

	truncated := limit > 0 && len(results) > limit
	if truncated {
		results = results[:limit]
	}

	if jsonOutput {
		findingsOnly := make([]*findings.Finding, len(results))
		for i, r := range results {
			findingsOnly[i] = r.Finding
		}
		return printJSON(findingsOnly)
	} else {
		if truncated {
			fmt.Printf("Found more than %d findings. Showing the first %d (use --limit=N to see more):\n\n", limit, limit)
		} else {
			fmt.Printf("Found %d findings:\n\n", len(results))
		}
		for _, r := range results {
			printFindingLine(r.Finding)
		}
	}

	return nil
}

func cmdFindingsList(dbPath string, args []string) error {
	analyzer := parseFlag(args, "--analyzer=")
	severity := parseFlag(args, "--severity=")
	filePath := parseFlag(args, "--file=")
	category := parseFlag(args, "--category=")
	limit, err := parseIntFlag(args, "--limit=", findings.DefaultListLimit)
	if err != nil {
		return err
	}
	jsonOutput := hasFlag(args, "--json")
	includeAccepted := hasFlag(args, "--include-accepted")

	backend, err := NewBackend(dbPath)
	if err != nil {
		return fmt.Errorf("failed to create backend: %w", err)
	}
	defer backend.Close()

	// limit=0 means no limit; negative values from the store mean unlimited.
	var storeLimit int
	if limit <= 0 {
		storeLimit = -1
	} else {
		storeLimit = limit + 1 // Fetch one extra to detect truncation.
	}

	opts := findings.SearchOptions{
		Analyzer:        analyzer,
		Severity:        severity,
		FilePath:        filePath,
		Category:        category,
		Limit:           storeLimit,
		IncludeAccepted: includeAccepted,
	}

	results, err := backend.ListFindings(opts)
	if err != nil {
		return fmt.Errorf("list failed: %w", err)
	}

	if len(results) == 0 {
		fmt.Println("No findings found")
		return nil
	}

	truncated := limit > 0 && len(results) > limit
	if truncated {
		results = results[:limit]
	}

	if jsonOutput {
		return printJSON(results)
	} else {
		if truncated {
			fmt.Printf("Found more than %d findings. Showing the first %d (use --limit=N to see more):\n\n", limit, limit)
		} else {
			fmt.Printf("Found %d findings:\n\n", len(results))
		}
		for _, f := range results {
			printFindingLine(f)
		}
	}

	return nil
}

func cmdFindingsStats(dbPath string, args []string) error {
	includeAccepted := hasFlag(args, "--include-accepted")

	backend, err := NewBackend(dbPath)
	if err != nil {
		return fmt.Errorf("failed to create backend: %w", err)
	}
	defer backend.Close()

	stats, err := backend.GetFindingsStats(findings.SearchOptions{IncludeAccepted: includeAccepted})
	if err != nil {
		return fmt.Errorf("failed to get stats: %w", err)
	}

	fmt.Printf("Findings Statistics:\n")
	fmt.Printf("  Total: %d\n\n", stats.Total)

	if len(stats.ByAnalyzer) > 0 {
		fmt.Printf("  By analyser:\n")
		for name, count := range stats.ByAnalyzer {
			fmt.Printf("    %-12s %d\n", name, count)
		}
		fmt.Println()
	}

	if len(stats.BySeverity) > 0 {
		fmt.Printf("  By severity:\n")
		for sev, count := range stats.BySeverity {
			fmt.Printf("    %-12s %d\n", sev, count)
		}
	}

	return nil
}

func cmdFindingsAccept(dbPath string, args []string) error {
	acceptAll := hasFlag(args, "--all")
	analyzer := parseFlag(args, "--analyzer=")
	severity := parseFlag(args, "--severity=")
	filePath := parseFlag(args, "--file=")
	category := parseFlag(args, "--category=")

	// Collect positional IDs (non-flag arguments), supporting comma separation.
	var ids []string
	for _, arg := range args {
		if strings.HasPrefix(arg, "--") {
			continue
		}
		for _, part := range strings.Split(arg, ",") {
			part = strings.TrimSpace(part)
			if part != "" {
				ids = append(ids, part)
			}
		}
	}

	hasFilter := acceptAll || analyzer != "" || severity != "" || filePath != "" || category != ""

	if len(ids) == 0 && !hasFilter {
		return fmt.Errorf("usage: aide findings accept <ID,...> | --all [--analyzer=NAME] [--severity=LEVEL] [--file=PATH] [--category=CAT]")
	}
	if len(ids) > 0 && hasFilter {
		return fmt.Errorf("cannot combine explicit IDs with filter flags (--all, --analyzer, etc.)")
	}

	backend, err := NewBackend(dbPath)
	if err != nil {
		return fmt.Errorf("failed to create backend: %w", err)
	}
	defer backend.Close()

	var count int
	if len(ids) > 0 {
		count, err = backend.AcceptFindings(ids)
	} else {
		opts := findings.SearchOptions{
			Analyzer:        analyzer,
			Severity:        severity,
			FilePath:        filePath,
			Category:        category,
			IncludeAccepted: false, // Only accept non-accepted findings.
		}
		count, err = backend.AcceptFindingsByFilter(opts)
	}
	if err != nil {
		return fmt.Errorf("failed to accept findings: %w", err)
	}

	fmt.Printf("Accepted %d findings\n", count)
	return nil
}

func cmdFindingsClear(dbPath string, args []string) error {
	analyzer := parseFlag(args, "--analyzer=")

	backend, err := NewBackend(dbPath)
	if err != nil {
		return fmt.Errorf("failed to create backend: %w", err)
	}
	defer backend.Close()

	if analyzer != "" {
		count, err := backend.ClearFindingsAnalyzer(analyzer)
		if err != nil {
			return fmt.Errorf("failed to clear analyser findings: %w", err)
		}
		fmt.Printf("Cleared %d findings for analyser '%s'\n", count, analyzer)
	} else {
		if err := backend.ClearFindings(); err != nil {
			return fmt.Errorf("failed to clear findings: %w", err)
		}
		fmt.Println("All findings cleared")
	}

	return nil
}

func runDeadCodeAnalyzer(backend *Backend, includeExported bool) (int, error) {
	if includeExported {
		fmt.Printf("Running dead code analyser (including exported symbols)...\n")
	} else {
		fmt.Printf("Running dead code analyser...\n")
	}

	opts := DeadCodeAnalysisOptions{
		IncludeExported: includeExported,
		Progress: func(checked, found int) {
			fmt.Printf("  checked %d symbols, %d unreferenced so far\n", checked, found)
		},
	}

	result, err := backend.RunDeadCodeAnalysis(opts)
	if err != nil {
		return 0, err
	}

	fmt.Printf("  Checked %d symbols (skipped %d), found %d unreferenced (%dms)\n",
		result.SymbolsChecked, result.SymbolsSkipped, result.FindingsCount, result.DurationMs)

	return result.FindingsCount, nil
}

// printFindingLine prints a human-readable single-line summary of a finding.
func printFindingLine(f *findings.Finding) {
	if f.Analyzer == findings.AnalyzerReview || f.Accepted {
		fmt.Print(formatFindingLine(f))
		return
	}
	sev := strings.ToUpper(f.Severity)
	loc := f.FilePath
	if f.Line > 0 {
		loc = fmt.Sprintf("%s:%d", f.FilePath, f.Line)
	}
	sevPad := padString(fmt.Sprintf("[%s]", sev), 12)
	locPad := padString(loc, 40)
	fmt.Printf("  %s %s %s (%s)\n", sevPad, locPad, f.Title, f.Analyzer)
}
