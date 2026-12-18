package handler

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"regexp"
	"time"

	"github.com/danielgtaylor/huma/v2"
	git "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/jmylchreest/aide/aide/pkg/store"
)

type SwarmRevision struct {
	Agent     string `json:"agent"`
	Branch    string `json:"branch"`
	Commit    string `json:"commit"`
	Inclusion string `json:"inclusion"`
}

type SwarmCheck struct {
	Commit  string `json:"commit"`
	Result  string `json:"result"`
	Summary string `json:"summary"`
}

type SwarmIntegration struct {
	Target  string          `json:"target"`
	Head    string          `json:"head"`
	Workers []SwarmRevision `json:"workers"`
	Check   *SwarmCheck     `json:"check,omitempty"`
}

type IntegrationOutput struct{ Body SwarmIntegration }

var objectID = regexp.MustCompile("^[0-9a-f]{40}$")

// The orchestrator identifies the submitted revisions. Only Git can establish
// reachability, even after the worker branches and worktrees are removed.
func integration(ctx context.Context, root, record string) (out SwarmIntegration) {
	if len(record) > 65536 || json.Unmarshal([]byte(record), &out) != nil || len(out.Workers) > 32 || out.Target == "" {
		return SwarmIntegration{}
	}
	out.Head = ""
	for i := range out.Workers {
		out.Workers[i].Inclusion = "unknown"
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	repo, err := git.PlainOpenWithOptions(root, &git.PlainOpenOptions{EnableDotGitCommonDir: true})
	if err != nil {
		return out
	}
	ref := plumbing.NewBranchReferenceName(out.Target)
	if ref.Validate() != nil {
		return out
	}
	head, err := repo.Reference(ref, true)
	if err != nil {
		return out
	}
	out.Head = head.Hash().String()
	// Traverse the target history once for all workers. Incomplete history
	// and timeouts cannot establish that a revision is absent.
	pending := make(map[plumbing.Hash][]int)
	for i, w := range out.Workers {
		if !objectID.MatchString(w.Commit) {
			continue
		}
		hash := plumbing.NewHash(w.Commit)
		if _, err := repo.CommitObject(hash); err == nil {
			pending[hash] = append(pending[hash], i)
		}
	}
	if len(pending) == 0 {
		return out
	}
	history, err := repo.Log(&git.LogOptions{From: head.Hash()})
	if err != nil {
		return out
	}
	defer history.Close()
	for len(pending) > 0 && ctx.Err() == nil {
		commit, err := history.Next()
		if errors.Is(err, io.EOF) {
			for _, indices := range pending {
				for _, i := range indices {
					out.Workers[i].Inclusion = "unconfirmed"
				}
			}
			break
		}
		if err != nil {
			break
		}
		for _, i := range pending[commit.Hash] {
			out.Workers[i].Inclusion = "included"
		}
		delete(pending, commit.Hash)
	}
	return out
}

func (h *Handler) APISwarmIntegration(ctx context.Context, input *struct {
	Project string `path:"project"`
	Session string `query:"session"`
}) (*IntegrationOutput, error) {
	inst := h.findInstance(input.Project)
	if inst == nil {
		return nil, huma.Error404NotFound("instance not found")
	}
	s := inst.Store()
	if s == nil {
		return nil, huma.Error503ServiceUnavailable("instance not connected")
	}
	row, err := s.GetState("swarm:integration:" + input.Session)
	if errors.Is(err, store.ErrNotFound) {
		return &IntegrationOutput{}, nil
	}
	if err != nil {
		return nil, err
	}
	return &IntegrationOutput{Body: integration(ctx, inst.ProjectRoot(), row.Value)}, nil
}
