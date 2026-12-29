package handler

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"sort"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jmylchreest/aide/aide-web/internal/instance"
	"github.com/jmylchreest/aide/aide/pkg/anchor"
	"github.com/jmylchreest/aide/aide/pkg/checkout"
	"github.com/jmylchreest/aide/aide/pkg/store"
	"github.com/jmylchreest/aide/aide/pkg/survey"
)

// InstanceInfo is the JSON representation of an instance.
type InstanceInfo struct {
	// Slug is the disambiguated routing identifier (ProjectName + short
	// project-root hash). Use it for links/keys; ProjectName is display-only
	// and may collide across repos that share a base name.
	Slug        string          `json:"slug"`
	ProjectRoot string          `json:"project_root"`
	ProjectName string          `json:"project_name"`
	SocketPath  string          `json:"socket_path"`
	Status      instance.Status `json:"status"`
	Version     string          `json:"version"`
	Checkout    string          `json:"checkout,omitempty"`
	Ref         string          `json:"ref,omitempty"`
	OwnerRoot   string          `json:"owner_root,omitempty"`
	Worktrees   []WorktreeInfo  `json:"worktrees,omitempty"`
	// Parents are anchor-chain ancestor roots, nearest first. Consumers
	// match them against other instances' ProjectRoot to build estate trees.
	Parents []string `json:"parents,omitempty"`
	// Subprojects are surveyed child scopes (nested VCS roots, submodules)
	// under this instance's root — the downward half of the estate map,
	// available whether or not any child has a live daemon.
	Subprojects []SubprojectInfo `json:"subprojects,omitempty"`
}

// SubprojectInfo is one surveyed child project scope.
type SubprojectInfo struct {
	Name     string `json:"name"`
	Path     string `json:"path,omitempty"` // relative to the instance root
	Evidence string `json:"evidence,omitempty"`
	HasStore bool   `json:"has_store,omitempty"`
}

// Resolve the registered instance independently of the web server's cwd.
// Older installations have no checkout identities and one project survey.
// Never substitute that survey for a missing or unreadable checkout store.
func idleSurveyDir(dbPath, root string) string {
	project := store.ProjectRootFromDB(dbPath)
	primary := anchor.RealPath(root) == anchor.RealPath(project)
	if !primary && !checkout.InLinkedWorktree(project, root) {
		return ""
	}
	c, err := checkout.Lookup(project, root)
	if err == nil {
		return filepath.Join(store.CheckoutDir(dbPath, c), "survey")
	}
	if os.IsNotExist(err) && primary {
		base := filepath.Dir(dbPath)
		if _, err := os.Lstat(filepath.Join(base, "checkouts")); os.IsNotExist(err) {
			return filepath.Join(base, "survey")
		}
	}
	return ""
}

// Keep surveyed children visible in the estate map while the daemon is
// idle. An unavailable store contributes no entries.
func instanceSubprojects(inst *instance.Instance) []SubprojectInfo {
	var entries []*survey.Entry
	var err error
	if ss := inst.SurveyStore(); ss != nil {
		entries, err = ss.ListEntries(survey.SearchOptions{Kind: survey.KindSubproject, Limit: 100})
	} else if dbPath := inst.DBPath(); dbPath != "" {
		if dir := idleSurveyDir(dbPath, inst.ProjectRoot()); dir != "" {
			entries, err = store.ReadSurveyEntriesRO(dir, survey.KindSubproject, 100)
		}
	}
	if err != nil {
		return nil
	}
	subs := make([]SubprojectInfo, 0, len(entries))
	for _, e := range entries {
		subs = append(subs, SubprojectInfo{
			Name:     e.Name,
			Path:     e.FilePath,
			Evidence: e.Metadata["evidence"],
			HasStore: e.Metadata["has_aide_store"] == "true",
		})
	}
	return subs
}

// ListInstancesOutput is the response body for APIListInstances.
type ListInstancesOutput struct {
	Body struct {
		Instances []InstanceInfo `json:"instances"`
	}
}

// APIDeleteInstance removes a disconnected instance from the registry.
func (h *Handler) APIDeleteInstance(ctx context.Context, input *struct {
	Project string `path:"project"`
}) (*struct{}, error) {
	inst := h.findInstance(input.Project)
	if inst == nil {
		return nil, huma.Error404NotFound("instance not found")
	}
	if inst.Status() == instance.StatusConnected {
		return nil, huma.Error409Conflict("cannot remove a connected instance — stop it first")
	}
	if err := h.manager.RemoveInstance(inst.ProjectRoot()); err != nil {
		return nil, err
	}
	return nil, nil
}

// Inspect only the registered root. Walking up would label standalone
// projects with a containing repository's branch.
func checkoutLabel(root string) (kind, ref, owner string) {
	marker, shape := anchor.ClassifyDir(root)
	if marker != ".git" || shape == anchor.ShapeInvalid {
		return "", "", ""
	}
	if shape == anchor.ShapeWorktree || shape == anchor.ShapeSubmodule {
		kind = shape
		_, owner = anchor.GitfileInfo(filepath.Join(root, ".git"))
	}
	branch, commit := checkout.GitHead(root)
	if branch == "" && len(commit) >= 8 {
		branch = "detached " + commit[:8]
	}
	return kind, branch, owner
}

// APIListInstances returns all known instances as JSON.
func (h *Handler) APIListInstances(ctx context.Context, input *struct{}) (*ListInstancesOutput, error) {
	out := &ListInstancesOutput{}
	for _, inst := range h.manager.Instances() {
		kind, ref, owner := checkoutLabel(inst.ProjectRoot())
		out.Body.Instances = append(out.Body.Instances, InstanceInfo{
			Worktrees:   linkedWorktrees(inst),
			Checkout:    kind,
			Ref:         ref,
			OwnerRoot:   owner,
			Slug:        inst.Slug(),
			ProjectRoot: inst.ProjectRoot(),
			ProjectName: inst.ProjectName(),
			SocketPath:  inst.SocketPath(),
			Status:      inst.Status(),
			Version:     inst.Version(),
			Parents:     inst.Parents(),
			Subprojects: instanceSubprojects(inst),
		})
	}
	return out, nil
}

type WorktreeInfo struct {
	Slug    string `json:"slug"`
	Root    string `json:"root"`
	Ref     string `json:"ref"`
	Indexed bool   `json:"indexed"`
}

// The daemon may own the index. Inspect only the selected profile without
// opening a writer, scanning the tree or starting a first-use migration.
func checkoutIndexed(dir string) bool {
	location := store.CheckoutCode(dir)
	info, err := os.Stat(location.Index)
	if err != nil {
		return false
	}
	if location.IsPacked() {
		_, err = os.Stat(location.Index + ".incomplete")
		return info.IsDir() && os.IsNotExist(err)
	}
	return info.Mode().IsRegular() && info.Size() > 0
}

func linkedWorktrees(inst *instance.Instance) []WorktreeInfo {
	if inst.Status() != instance.StatusConnected {
		return nil
	}
	var out []WorktreeInfo
	for _, c := range checkout.Linked(inst.ProjectRoot()) {
		hash := sha256.Sum256([]byte(c.Root))
		row := WorktreeInfo{Slug: fmt.Sprintf("%s~%x", inst.Slug(), hash[:8]), Root: c.Root, Ref: c.Branch}
		if row.Ref == "" && len(c.Commit) >= 8 {
			row.Ref = "detached " + c.Commit[:8]
		}
		if c.ID != "" {
			row.Indexed = checkoutIndexed(store.CheckoutDir(inst.DBPath(), c))
		}
		out = append(out, row)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Indexed != out[j].Indexed {
			return out[i].Indexed
		}
		return out[i].Ref < out[j].Ref
	})
	return out
}

// Only accept checkout selectors from the daemon repository's current
// Git registrations. A deleted worktree must never fall back to main.
func (h *Handler) analysisInstance(project string) (*instance.Instance, func(), error) {
	_, scoped := splitCheckout(project)
	inst := h.findInstance(project)
	if inst == nil {
		return nil, nil, huma.Error404NotFound("instance not found")
	}
	if !scoped {
		return inst, func() {}, nil
	}
	for _, wt := range linkedWorktrees(inst) {
		if wt.Slug != project {
			continue
		}
		view, err := inst.ForCheckout(wt.Root)
		if err != nil {
			return nil, nil, huma.Error503ServiceUnavailable("checkout unavailable", err)
		}
		return view, view.Disconnect, nil
	}
	return nil, nil, huma.Error404NotFound("worktree unavailable")
}
