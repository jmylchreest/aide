package handler

import (
	"context"
	"errors"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jmylchreest/aide/aide/pkg/grpcapi"
	"github.com/jmylchreest/aide/aide/pkg/store"
	"github.com/jmylchreest/aide/aide/pkg/survey"
	"github.com/jmylchreest/aide/aide/pkg/surveyrun"
)

// SurveyItem is the JSON representation of a survey entry. Metadata carries
// the analyzer-specific payload the richer views need (module size, hub,
// cohesion, members; churn counts; the run_commit freshness stamp).
type SurveyItem struct {
	ID       string            `json:"id"`
	Analyzer string            `json:"analyzer"`
	Kind     string            `json:"kind"`
	Name     string            `json:"name"`
	FilePath string            `json:"file_path"`
	Title    string            `json:"title"`
	Detail   string            `json:"detail,omitempty"`
	Metadata map[string]string `json:"metadata,omitempty"`
}

// ListSurveyOutput is the response body for APIListSurvey.
type ListSurveyOutput struct {
	Body struct {
		Head    string       `json:"head"`
		Entries []SurveyItem `json:"entries"`
	}
}

// A global search hit can fall outside the first page of the list.
func surveyRows(owner store.SurveyStore, id string, opts survey.SearchOptions) ([]*survey.Entry, error) {
	if id == "" {
		return owner.ListEntries(opts)
	}
	row, err := owner.GetEntry(id)
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if opts.Analyzer != "" && opts.Analyzer != row.Analyzer ||
		opts.Kind != "" && opts.Kind != row.Kind {
		return nil, nil
	}
	return []*survey.Entry{row}, nil
}

// APIListSurvey returns survey entries for an instance as JSON.
func (h *Handler) APIListSurvey(ctx context.Context, input *struct {
	Project  string `path:"project"`
	ID       string `query:"id"`
	Analyzer string `query:"analyzer"`
	Kind     string `query:"kind"`
	Limit    int    `query:"limit" minimum:"1" maximum:"5000" default:"100"`
}) (*ListSurveyOutput, error) {
	inst, release, scopeErr := h.analysisInstance(input.Project)
	if scopeErr != nil {
		return nil, scopeErr
	}
	defer release()
	ss := inst.SurveyStore()
	if ss == nil {
		return nil, huma.Error503ServiceUnavailable("instance not connected")
	}

	entries, err := surveyRows(ss, input.ID, survey.SearchOptions{
		Analyzer: input.Analyzer,
		Kind:     input.Kind,
		Limit:    input.Limit,
	})
	if err != nil {
		return nil, err
	}

	out := &ListSurveyOutput{}
	out.Body.Head = survey.HeadCommit(inst.ProjectRoot())
	for _, e := range entries {
		out.Body.Entries = append(out.Body.Entries, SurveyItem{
			ID:       e.ID,
			Analyzer: e.Analyzer,
			Kind:     e.Kind,
			Name:     e.Name,
			FilePath: e.FilePath,
			Title:    e.Title,
			Detail:   e.Detail,
			Metadata: e.Metadata,
		})
	}
	return out, nil
}

// SurveyGraphOutput is the response body for APISurveyGraph.
type SurveyGraphOutput struct {
	Body survey.CallGraph
}

// APISurveyGraph builds a call graph around a symbol from the instance's
// code index, on demand — the graph is never stored.
func (h *Handler) APISurveyGraph(ctx context.Context, input *struct {
	Project   string `path:"project"`
	File      string `query:"file"`
	Line      int    `query:"line" minimum:"0"`
	Symbol    string `query:"symbol" required:"true"`
	Direction string `query:"direction" enum:"both,callers,callees" default:"both"`
	MaxDepth  int    `query:"max_depth" minimum:"1" maximum:"4" default:"1"`
	MaxNodes  int    `query:"max_nodes" minimum:"10" maximum:"200" default:"80"`
}) (*SurveyGraphOutput, error) {
	inst, release, scopeErr := h.analysisInstance(input.Project)
	if scopeErr != nil {
		return nil, scopeErr
	}
	defer release()
	cs := inst.CodeStore()
	if cs == nil {
		return nil, huma.Error503ServiceUnavailable("instance not connected")
	}

	graph, err := survey.BuildCallGraph(surveyrun.NewCodeGrapher(cs), input.Symbol, survey.GraphOptions{
		File:      input.File,
		Line:      input.Line,
		Direction: input.Direction,
		MaxDepth:  input.MaxDepth,
		MaxNodes:  input.MaxNodes,
	})
	if err != nil {
		return nil, huma.Error404NotFound(err.Error())
	}
	return &SurveyGraphOutput{Body: *graph}, nil
}

type SurveyRefreshOutput struct {
	Body struct {
		Ref string `json:"ref"`
	}
}

func (h *Handler) APIRefreshSurvey(ctx context.Context, input *struct {
	Project string `path:"project"`
}) (*SurveyRefreshOutput, error) {
	inst, release, err := h.analysisInstance(input.Project)
	if err != nil {
		return nil, err
	}
	defer release()
	client := inst.Client()
	if client == nil {
		return nil, huma.Error503ServiceUnavailable("instance not connected")
	}
	for _, name := range []string{survey.AnalyzerTopology, survey.AnalyzerEntrypoints, survey.AnalyzerModules} {
		resp, err := client.Survey.Run(ctx, &grpcapi.SurveyRunRequest{Analyzer: name})
		if err != nil {
			return nil, err
		}
		for _, r := range resp.Results {
			if r.Error != "" {
				return nil, huma.Error500InternalServerError(r.Error)
			}
		}
	}
	out := &SurveyRefreshOutput{}
	out.Body.Ref = survey.HeadCommit(inst.ProjectRoot())
	return out, nil
}
