package handler

import (
	"context"
	"encoding/json"
	"errors"
	"os/exec"
	"regexp"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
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

var objectID = regexp.MustCompile("^[0-9a-f]{40}([0-9a-f]{24})?$")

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
	git := func(args ...string) *exec.Cmd {
		cmd := exec.CommandContext(ctx, "git", append([]string{"--no-replace-objects", "--no-lazy-fetch"}, args...)...)
		cmd.Dir = root
		return cmd
	}
	ref := "refs/heads/" + out.Target
	if git("check-ref-format", ref).Run() != nil {
		return out
	}
	head, err := git("show-ref", "--hash", "--verify", ref).Output()
	if err != nil || !objectID.MatchString(strings.TrimSpace(string(head))) {
		return out
	}
	out.Head = strings.TrimSpace(string(head))
	for i := range out.Workers {
		w := &out.Workers[i]
		if !objectID.MatchString(w.Commit) || len(w.Commit) != len(out.Head) {
			continue
		}
		err := git("merge-base", "--is-ancestor", w.Commit, out.Head).Run()
		var exit *exec.ExitError
		switch {
		case err == nil:
			w.Inclusion = "included"
		case errors.As(err, &exit) && exit.ExitCode() == 1:
			w.Inclusion = "unconfirmed"
		}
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
