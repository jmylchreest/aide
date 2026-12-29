package handler

import (
	"context"
	"fmt"
	"net/url"

	"github.com/jmylchreest/aide/aide/pkg/findings"
	"github.com/jmylchreest/aide/aide/pkg/memory"
	"github.com/jmylchreest/aide/aide/pkg/survey"
)

// SearchResult is a single cross-instance search hit.
type SearchResult struct {
	Instance string `json:"instance"`
	Type     string `json:"type"`
	Title    string `json:"title"`
	Detail   string `json:"detail"`
	Link     string `json:"link,omitempty"`
}

// SearchOutput is the response body for APISearch.
type SearchOutput struct {
	Body struct {
		Results     []SearchResult `json:"results"`
		Connected   int            `json:"connected"`
		Unavailable []string       `json:"unavailable,omitempty"`
	}
}

// APISearch fans out a search query across all connected instances.
func (h *Handler) APISearch(ctx context.Context, input *struct {
	Query string `query:"q" required:"true"`
}) (*SearchOutput, error) {
	out := &SearchOutput{}
	query := input.Query
	owners := h.manager.ConnectedInstances()
	out.Body.Connected = len(owners)
	var results []SearchResult
	for _, inst := range owners {
		name := inst.ProjectName()
		slug := url.PathEscape(inst.Slug())
		// Keep successful hits visible without presenting a failed domain as an empty result.
		unavailable := func(source string) {
			out.Body.Unavailable = append(out.Body.Unavailable, inst.Slug()+" ("+source+")")
		}
		if s := inst.Store(); s != nil {
			if mems, err := s.SearchMemories(query, 10); err != nil {
				unavailable("memories")
			} else {
				for _, m := range mems {
					results = append(results, SearchResult{
						Instance: name,
						Type:     "memory",
						Title:    fmt.Sprintf("[%s] %s", m.Category, truncate(m.Content, 80)),
						Detail:   m.Content,
						Link:     fmt.Sprintf("/instances/%s/memories?q=%s", slug, url.QueryEscape(m.ID)),
					})
				}
			}
			if decs, err := s.ListDecisions(); err != nil {
				unavailable("decisions")
			} else {
				for _, d := range decs {
					if contains(d.Topic, query) || contains(d.Decision, query) {
						results = append(results, SearchResult{
							Instance: name,
							Type:     "decision",
							Title:    d.Topic,
							Detail:   d.Decision,
							Link:     fmt.Sprintf("/instances/%s/decisions?q=%s", slug, url.QueryEscape(d.Topic)),
						})
					}
				}
			}
			if tasks, err := s.ListTasks(memory.TaskStatus("")); err != nil {
				unavailable("tasks")
			} else {
				for _, t := range tasks {
					if contains(t.Title, query) || contains(t.Description, query) {
						results = append(results, SearchResult{
							Instance: name,
							Type:     "task",
							Title:    fmt.Sprintf("[%s] %s", t.Status, t.Title),
							Detail:   t.Description,
							Link:     fmt.Sprintf("/instances/%s/tasks?q=%s", slug, url.QueryEscape(t.ID)),
						})
					}
				}
			}
		} else {
			unavailable("project")
		}
		if fs := inst.FindingsStore(); fs != nil {
			if ff, err := fs.SearchFindings(query, findings.SearchOptions{Limit: 5}); err != nil {
				unavailable("findings")
			} else {
				for _, f := range ff {
					results = append(results, SearchResult{
						Instance: name,
						Type:     "finding",
						Title:    fmt.Sprintf("[%s] %s", f.Finding.Severity, f.Finding.Title),
						Detail:   fmt.Sprintf("%s:%d — %s", f.Finding.FilePath, f.Finding.Line, f.Finding.Detail),
						Link:     fmt.Sprintf("/instances/%s/findings?q=%s", slug, url.QueryEscape(f.Finding.ID)),
					})
				}
			}
		} else {
			unavailable("findings")
		}
		if ss := inst.SurveyStore(); ss != nil {
			if entries, err := ss.SearchEntries(query, survey.SearchOptions{Limit: 5}); err != nil {
				unavailable("survey")
			} else {
				for _, e := range entries {
					results = append(results, SearchResult{
						Instance: name,
						Type:     "survey",
						Title:    fmt.Sprintf("[%s] %s", e.Entry.Kind, e.Entry.Name),
						Detail:   e.Entry.Title,
						Link:     fmt.Sprintf("/instances/%s/survey?view=list&q=%s", slug, url.QueryEscape(e.Entry.ID)),
					})
				}
			}
		} else {
			unavailable("survey")
		}
	}
	out.Body.Results = results
	return out, nil
}

func truncate(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max] + "..."
}

func contains(haystack, needle string) bool {
	return len(needle) > 0 && len(haystack) > 0 &&
		containsFold(haystack, needle)
}

func containsFold(s, substr string) bool {
	// Simple case-insensitive contains
	sl := len(s)
	subl := len(substr)
	if subl > sl {
		return false
	}
	for i := 0; i <= sl-subl; i++ {
		if equalFold(s[i:i+subl], substr) {
			return true
		}
	}
	return false
}

func equalFold(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := 0; i < len(a); i++ {
		ca, cb := a[i], b[i]
		if ca >= 'A' && ca <= 'Z' {
			ca += 'a' - 'A'
		}
		if cb >= 'A' && cb <= 'Z' {
			cb += 'a' - 'A'
		}
		if ca != cb {
			return false
		}
	}
	return true
}
