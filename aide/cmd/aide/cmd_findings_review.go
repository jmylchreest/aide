package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode"

	"github.com/jmylchreest/aide/aide/pkg/checkout"
	"github.com/jmylchreest/aide/aide/pkg/findings"
	"github.com/jmylchreest/aide/aide/pkg/grpcapi/adapter"
	"github.com/jmylchreest/aide/aide/pkg/store"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type FindingsReportInput struct {
	CheckoutInput
	File     string `json:"file" jsonschema:"Existing source file in this checkout"`
	Line     int    `json:"line" jsonschema:"First affected line (1-based)"`
	Title    string `json:"title" jsonschema:"Short issue summary"`
	Evidence string `json:"evidence" jsonschema:"Observed behaviour and impact. Omit credentials and secrets."`
	Severity string `json:"severity,omitempty" jsonschema:"info, warning (default), or critical"`
	Decision string `json:"decision,omitempty" jsonschema:"Optional related decision topic"`
}

type FindingsResolveInput struct {
	CheckoutInput
	ID string `json:"id" jsonschema:"ID of a verified fixed review finding"`
}

func reportReview(fs store.FindingsStore, root, via string, in FindingsReportInput) (*findings.Finding, error) {
	if fs == nil {
		return nil, fmt.Errorf("findings store not available")
	}
	abs, rel, err := checkout.SourcePath(root, in.File)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(abs)
	if err != nil || !info.Mode().IsRegular() {
		return nil, fmt.Errorf("review requires an existing file in the checkout")
	}
	if in.Line < 1 || in.Line > 2147483647 {
		return nil, fmt.Errorf("line must be a positive 32-bit integer")
	}
	if in.Severity == "" {
		in.Severity = findings.SevWarning
	}
	if findings.SeverityRank(in.Severity) < 0 {
		return nil, fmt.Errorf("severity must be info, warning or critical")
	}
	in.Title = strings.TrimSpace(in.Title)
	in.Evidence = strings.TrimSpace(in.Evidence)
	in.Decision = strings.TrimSpace(in.Decision)
	if in.Title == "" || in.Evidence == "" || len(in.Title) > 240 || len(in.Evidence) > 4096 || len(in.Decision) > 160 {
		return nil, fmt.Errorf("provide a title (1–240 bytes), evidence (1–4096 bytes) and optional decision topic (up to 160 bytes)")
	}
	if strings.IndexFunc(in.Title+in.Decision+rel, unicode.IsControl) >= 0 || strings.IndexFunc(in.Evidence, func(r rune) bool { return unicode.IsControl(r) && r != '\n' && r != '\t' }) >= 0 {
		return nil, fmt.Errorf("unexpected control characters in review")
	}
	f := &findings.Finding{
		Analyzer: findings.AnalyzerReview,
		Category: via,
		FilePath: filepath.ToSlash(rel),
		Line:     in.Line,
		Severity: in.Severity,
		Title:    in.Title,
		Detail:   in.Evidence,
	}
	if in.Decision != "" {
		f.Metadata = map[string]string{"decision": in.Decision}
	}
	if err := fs.AddFinding(f); err != nil {
		return nil, err
	}
	return f, nil
}

func resolveReview(fs store.FindingsStore, id string) error {
	if fs == nil {
		return fmt.Errorf("findings store not available")
	}
	if id == "" {
		return fmt.Errorf("review ID required")
	}
	f, err := fs.GetFinding(id)
	if err != nil {
		return fmt.Errorf("get review: %w", err)
	}
	if f == nil || f.Analyzer != findings.AnalyzerReview {
		return fmt.Errorf("only review findings can be resolved manually")
	}
	return fs.DeleteFinding(id)
}

func (s *MCPServer) handleFindingsReport(ctx context.Context, req *mcp.CallToolRequest, in FindingsReportInput) (*mcp.CallToolResult, any, error) {
	scoped, release, err := s.requestCheckout(ctx, req)
	if err != nil {
		return checkoutToolError(err)
	}
	defer release()
	f, err := reportReview(scoped.findingsStore(), scoped.sourceRoot(), "mcp", in)
	if err != nil {
		return errorResult(err.Error()), nil, nil
	}
	return textResult(formatFindingLine(f)), nil, nil
}

func (s *MCPServer) handleFindingsResolve(ctx context.Context, req *mcp.CallToolRequest, in FindingsResolveInput) (*mcp.CallToolResult, any, error) {
	scoped, release, err := s.requestCheckout(ctx, req)
	if err != nil {
		return checkoutToolError(err)
	}
	defer release()
	if err := resolveReview(scoped.findingsStore(), in.ID); err != nil {
		return errorResult(err.Error()), nil, nil
	}
	return textResult("Resolved review " + in.ID), nil, nil
}

func cmdReview(dbPath string, args []string, resolve bool) error {
	b, err := NewBackend(dbPath)
	if err != nil {
		return err
	}
	defer b.Close()
	var fs store.FindingsStore
	if b.useGRPC {
		fs = adapter.NewFindingsAdapter(b.grpcClient)
	} else {
		fs, err = b.openFindingsStore()
		if err != nil {
			return err
		}
		defer fs.Close()
	}
	if resolve {
		if len(args) != 1 {
			return fmt.Errorf("usage: aide findings resolve <review-id>")
		}
		if err := resolveReview(fs, args[0]); err != nil {
			return err
		}
		fmt.Println("Resolved review", args[0])
		return nil
	}
	line, err := parseIntFlag(args, "--line=", 0)
	if err != nil {
		return err
	}
	f, err := reportReview(fs, store.CheckoutRoot(dbPath), "cli", FindingsReportInput{
		File:     parseFlag(args, "--file="),
		Line:     line,
		Title:    parseFlag(args, "--title="),
		Evidence: parseFlag(args, "--evidence="),
		Decision: parseFlag(args, "--decision="),
		Severity: parseFlag(args, "--severity="),
	})
	if err != nil {
		return err
	}
	if hasFlag(args, "--json") {
		return printJSON(f)
	}
	printFindingLine(f)
	return nil
}
