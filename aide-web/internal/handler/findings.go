package handler

import (
	"context"
	"errors"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jmylchreest/aide/aide/pkg/findings"
	"github.com/jmylchreest/aide/aide/pkg/store"
)

// FindingItem is the JSON representation of a finding.
type FindingItem struct {
	ID       string `json:"id"`
	Analyzer string `json:"analyzer"`
	Severity string `json:"severity"`
	Category string `json:"category"`
	FilePath string `json:"file_path"`
	Line     int    `json:"line"`
	Title    string `json:"title"`
	Evidence string `json:"evidence,omitempty"`
	Decision string `json:"decision,omitempty"`
	Accepted bool   `json:"accepted"`
}

// ListFindingsOutput is the response body for APIListFindings.
type ListFindingsOutput struct {
	Body struct {
		Findings []FindingItem `json:"findings"`
	}
}

// A global search hit can fall outside the first page of the list.
func findingRows(owner store.FindingsStore, id string, opts findings.SearchOptions) ([]*findings.Finding, error) {
	if id == "" {
		return owner.ListFindings(opts)
	}
	row, err := owner.GetFinding(id)
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if opts.Analyzer != "" && opts.Analyzer != row.Analyzer ||
		!opts.IncludeAccepted && row.Accepted || opts.Severity != "" && opts.Severity != row.Severity {
		return nil, nil
	}
	return []*findings.Finding{row}, nil
}

// APIListFindings returns findings for an instance as JSON.
func (h *Handler) APIListFindings(ctx context.Context, input *struct {
	Project         string `path:"project"`
	ID              string `query:"id"`
	IncludeAccepted bool   `query:"include_accepted"`
	Analyzer        string `query:"analyzer"`
	Severity        string `query:"severity"`
	Limit           int    `query:"limit" minimum:"1" maximum:"500" default:"100"`
}) (*ListFindingsOutput, error) {
	inst, release, scopeErr := h.analysisInstance(input.Project)
	if scopeErr != nil {
		return nil, scopeErr
	}
	defer release()
	fs := inst.FindingsStore()
	if fs == nil {
		return nil, huma.Error503ServiceUnavailable("instance not connected")
	}

	findingsList, err := findingRows(fs, input.ID, findings.SearchOptions{
		IncludeAccepted: input.IncludeAccepted,
		Analyzer:        input.Analyzer,
		Severity:        input.Severity,
		Limit:           input.Limit,
	})
	if err != nil {
		return nil, err
	}

	out := &ListFindingsOutput{}
	for _, f := range findingsList {
		item := FindingItem{
			ID:       f.ID,
			Analyzer: f.Analyzer,
			Severity: f.Severity,
			Category: f.Category,
			FilePath: f.FilePath,
			Line:     f.Line,
			Title:    f.Title,
			Accepted: f.Accepted,
		}
		if f.Analyzer == findings.AnalyzerReview {
			item.Evidence = f.Detail
			item.Decision = f.Metadata["decision"]
		}
		out.Body.Findings = append(out.Body.Findings, item)
	}
	return out, nil
}

// APIAcceptFindings marks findings as accepted by their IDs.
func (h *Handler) APIAcceptFindings(ctx context.Context, input *struct {
	Project string `path:"project"`
	Body    struct {
		IDs []string `json:"ids" required:"true"`
	}
}) (*struct{}, error) {
	inst, release, scopeErr := h.analysisInstance(input.Project)
	if scopeErr != nil {
		return nil, scopeErr
	}
	defer release()
	fs := inst.FindingsStore()
	if fs == nil {
		return nil, huma.Error503ServiceUnavailable("instance not connected")
	}
	if _, err := fs.AcceptFindings(input.Body.IDs); err != nil {
		return nil, err
	}
	return nil, nil
}
