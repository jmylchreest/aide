package store

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/go-git/go-git/v5/plumbing"
	"github.com/jmylchreest/aide/aide/pkg/memory"
	bolt "go.etcd.io/bbolt"
)

func (s *BoltStore) HandoffTask(h memory.TaskHandoff) (*memory.Task, error) {
	if h.ParentSessionID == "" || strings.Contains(h.ParentSessionID, ":") || h.Attempt == "" || !revisionID.MatchString(h.Revision) || !filepath.IsAbs(h.Worktree) || (!h.Release && strings.TrimSpace(h.AgentID) == "") {
		return nil, fmt.Errorf("verified handoff requires session, attempt, full revision, absolute worktree and a claiming agent")
	}
	return s.transitionTask(h.TaskID, h.AgentID, "", &h)
}

func (s *BoltStore) validateHandoff(tx *bolt.Tx, t *memory.Task, h memory.TaskHandoff) error {
	if t.ParentSessionID != h.ParentSessionID {
		return fmt.Errorf("wrong swarm session")
	}
	v, err := readVerification(tx.Bucket(BucketState), integrationPrefix+h.ParentSessionID)
	if err != nil {
		return err
	}
	if v.Status != "passed" || v.Attempt != h.Attempt || v.Revision != h.Revision || v.Check == nil || v.Check.Commit != h.Revision || v.Check.Result != "passed" {
		return fmt.Errorf("handoff requires the current passing verification attempt")
	}
	if !h.Release && (t.Attempt != h.Attempt || t.Revision != h.Revision || t.Target != v.Target || t.Worktree != h.Worktree) {
		return fmt.Errorf("claim does not match the queued release")
	}
	if err := checkCheckout(ProjectRootFromDB(s.db.Path()), h.Worktree, v.Target, h.Revision); err != nil {
		return fmt.Errorf("stale handoff, task remains pending. Verify the current target and requeue a fresh checkout: %w", err)
	}
	t.Attempt, t.Revision, t.Target, t.Worktree = h.Attempt, h.Revision, v.Target, h.Worktree
	return nil
}

// Resolve the target from the project, never from an arbitrary worker repository.
// Bound the total time spent reading Git while the board and task are locked.
func checkCheckout(project, worker, target, revision string) error {
	ref := plumbing.NewBranchReferenceName(target)
	if err := ref.Validate(); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	read := func(dir string, args ...string) (string, error) {
		cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
		cmd.Env = []string{}
		for _, kv := range os.Environ() {
			if !strings.HasPrefix(strings.ToUpper(kv), "GIT_") {
				cmd.Env = append(cmd.Env, kv)
			}
		}
		out, err := cmd.Output()
		if err != nil {
			return "", fmt.Errorf("inspect Git checkout in %s: %w", dir, err)
		}
		return strings.TrimSpace(string(out)), nil
	}
	common := func(dir string) (os.FileInfo, error) {
		path, err := read(dir, "rev-parse", "--path-format=absolute", "--git-common-dir")
		if err != nil {
			return nil, err
		}
		return os.Stat(path)
	}
	origin, err := common(project)
	if err != nil {
		return err
	}
	checkout, err := common(worker)
	if err != nil {
		return err
	}
	if !os.SameFile(origin, checkout) {
		return fmt.Errorf("worktree belongs to another repository")
	}
	root, err := read(worker, "rev-parse", "--show-toplevel")
	if err != nil {
		return err
	}
	if filepath.Clean(root) != filepath.Clean(worker) {
		return fmt.Errorf("expected worktree root")
	}
	// HEAD alone misses changes staged or written between release and claim.
	changes, err := read(worker, "--no-optional-locks", "-c", "core.fsmonitor=false", "status", "--porcelain=v1", "--untracked-files=normal", "--ignore-submodules=none")
	if err != nil {
		return err
	}
	if changes != "" {
		return fmt.Errorf("verified handoff requires a clean worker checkout")
	}
	head, err := read(worker, "rev-parse", "--verify", "HEAD")
	if err != nil {
		return err
	}
	if head != revision {
		return fmt.Errorf("worker HEAD is %s, expected %s", head, revision)
	}
	current, err := read(project, "rev-parse", "--verify", ref.String())
	if err != nil {
		return err
	}
	if current != revision {
		return fmt.Errorf("%s is %s, expected %s", target, current, revision)
	}
	return nil
}
