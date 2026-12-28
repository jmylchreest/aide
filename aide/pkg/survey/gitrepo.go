// Package survey provides codebase structural analysis.
// gitrepo.go wraps go-git for survey-specific operations.
package survey

import (
	"bytes"
	"fmt"
	"io"
	"sort"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing/object"
)

// DefaultMaxCommits is the default number of commits to analyze for churn.
const DefaultMaxCommits = 500

// GitRepo wraps go-git for survey-specific operations.
type GitRepo struct {
	repo *git.Repository
}

// ChurnStat tracks change frequency for a single file.
type ChurnStat struct {
	FilePath     string
	Commits      int
	LinesChanged int // Total lines added + removed
}

// OpenGitRepo opens a git repository. Returns nil, nil if not a git repo.
// This follows the design decision: not-a-git-repo is a graceful skip, not an error.
func OpenGitRepo(dir string) (*GitRepo, error) {
	repo, err := git.PlainOpenWithOptions(dir, &git.PlainOpenOptions{DetectDotGit: true, EnableDotGitCommonDir: true})
	if err == git.ErrRepositoryNotExists {
		return nil, nil // Not a git repo — not an error for survey purposes
	}
	if err != nil {
		return nil, fmt.Errorf("failed to open git repo: %w", err)
	}
	return &GitRepo{repo: repo}, nil
}

// Submodules returns the list of configured submodules.
func (g *GitRepo) Submodules() ([]SubmoduleInfo, error) {
	wt, err := g.repo.Worktree()
	if err != nil {
		return nil, fmt.Errorf("failed to get worktree: %w", err)
	}

	subs, err := wt.Submodules()
	if err != nil {
		return nil, fmt.Errorf("failed to list submodules: %w", err)
	}

	var result []SubmoduleInfo
	for _, sub := range subs {
		cfg := sub.Config()
		info := SubmoduleInfo{
			Name: cfg.Name,
			Path: cfg.Path,
			URL:  cfg.URL,
		}

		// Check if submodule is checked out by trying to get its status.
		status, err := sub.Status()
		if err != nil || !status.IsClean() {
			info.Status = "not_checked_out"
		} else {
			info.Status = "checked_out"
		}

		result = append(result, info)
	}
	return result, nil
}

// SubmoduleInfo holds metadata about a git submodule.
type SubmoduleInfo struct {
	Name   string
	Path   string
	URL    string
	Status string // "checked_out" or "not_checked_out"
}

// Head returns the current HEAD commit hash, or "" for a repository with no
// commits yet (unborn HEAD).
func (g *GitRepo) Head() (string, error) {
	ref, err := g.repo.Head()
	if err != nil {
		return "", nil // unborn HEAD or detached oddity — treat as "no commit"
	}
	return ref.Hash().String(), nil
}

// CommitsBehind walks history from HEAD counting commits until it finds the
// given commit hash. Returns (count, true) when found within maxWalk commits
// (count 0 means HEAD itself), or (walked, false) when not found — the commit
// is very old or history was rewritten. maxWalk <= 0 uses DefaultMaxCommits.
func (g *GitRepo) CommitsBehind(commit string, maxWalk int) (int, bool, error) {
	if maxWalk <= 0 {
		maxWalk = DefaultMaxCommits
	}
	logIter, err := g.repo.Log(&git.LogOptions{})
	if err != nil {
		return 0, false, fmt.Errorf("failed to read git log: %w", err)
	}
	defer logIter.Close()

	count := 0
	for count <= maxWalk {
		c, err := logIter.Next()
		if err != nil {
			// io.EOF: walked the entire history without a match.
			return count, false, nil
		}
		if c.Hash.String() == commit {
			return count, true, nil
		}
		count++
	}
	return count, false, nil
}

// FileChurnStats walks the commit history and aggregates per-file change statistics.
// maxCommits limits how far back to look (0 = DefaultMaxCommits).
func (g *GitRepo) FileChurnStats(maxCommits int) (map[string]*ChurnStat, error) {
	if maxCommits <= 0 {
		maxCommits = DefaultMaxCommits
	}

	logIter, err := g.repo.Log(&git.LogOptions{})
	if err != nil {
		return nil, fmt.Errorf("failed to get commit log: %w", err)
	}
	defer logIter.Close()

	stats := make(map[string]*ChurnStat)
	count := 0

	err = logIter.ForEach(func(c *object.Commit) error {
		if count >= maxCommits {
			return fmt.Errorf("stop") // Use error to break iteration
		}
		count++

		// Get file stats for this commit
		fileStats, err := commitFileStats(c)
		if err != nil {
			// Skip commits we can't diff (e.g., initial commit in shallow clone)
			return nil
		}

		for _, fs := range fileStats {
			s, ok := stats[fs.Name]
			if !ok {
				s = &ChurnStat{FilePath: fs.Name}
				stats[fs.Name] = s
			}
			s.Commits++
			s.LinesChanged += fs.Addition + fs.Deletion
		}

		return nil
	})
	// "stop" error is expected — it's our way to break the iteration
	if err != nil && err.Error() != "stop" {
		return nil, fmt.Errorf("failed to iterate commits: %w", err)
	}

	return stats, nil
}

// TopChurnFiles returns the top N files by churn score (commits × change magnitude).
func TopChurnFiles(stats map[string]*ChurnStat, topN int) []*ChurnStat {
	if topN <= 0 {
		topN = 50
	}

	// Collect into slice
	all := make([]*ChurnStat, 0, len(stats))
	for _, s := range stats {
		all = append(all, s)
	}

	// Sort by combined score: commits * (1 + linesChanged/100) for balanced ranking
	sort.Slice(all, func(i, j int) bool {
		scoreI := float64(all[i].Commits) * (1.0 + float64(all[i].LinesChanged)/100.0)
		scoreJ := float64(all[j].Commits) * (1.0 + float64(all[j].LinesChanged)/100.0)
		return scoreI > scoreJ
	})

	if len(all) > topN {
		all = all[:topN]
	}
	return all
}

// Match Commit.Stats first-parent and rename semantics, but never retain a
// commit's entire patch. In particular a root commit can contain a full tree.
func commitFileStats(c *object.Commit) (object.FileStats, error) {
	to, err := c.Tree()
	if err != nil {
		return nil, err
	}
	from := &object.Tree{}
	if c.NumParents() > 0 {
		parent, err := c.Parent(0)
		if err != nil {
			return nil, err
		}
		from, err = parent.Tree()
		if err != nil {
			return nil, err
		}
	}
	changes, err := from.Diff(to)
	if err != nil {
		return nil, err
	}
	var stats object.FileStats
	var buf []byte
	for _, ch := range changes {
		if ch.From.Name != "" && ch.To.Name != "" {
			patch, err := ch.Patch()
			if err != nil {
				return nil, err
			}
			stats = append(stats, patch.Stats()...)
			continue
		}
		// A single-sided diff needs only a line count. Use go-git's binary
		// classification, including its handling of submodules and empty blobs.
		old, newFile, err := ch.Files()
		if err != nil {
			return nil, err
		}
		file, name := newFile, ch.To.Name
		if old != nil {
			file, name = old, ch.From.Name
		}
		if file == nil || file.Size == 0 {
			continue
		}
		binary, err := file.IsBinary()
		if err != nil {
			return nil, err
		}
		if binary {
			continue
		}
		if buf == nil {
			buf = make([]byte, 32<<10)
		}
		n, err := countBlobLines(file, buf)
		if err != nil {
			return nil, err
		}
		stat := object.FileStat{Name: name, Addition: n}
		if old != nil {
			stat.Addition, stat.Deletion = 0, n
		}
		stats = append(stats, stat)
	}
	return stats, nil
}

func countBlobLines(file *object.File, buf []byte) (lines int, err error) {
	r, err := file.Reader()
	if err != nil {
		return 0, err
	}
	defer func() {
		if e := r.Close(); err == nil {
			err = e
		}
	}()
	last := byte('\n')
	for {
		n, e := r.Read(buf)
		if n > 0 {
			lines += bytes.Count(buf[:n], []byte{'\n'})
			last = buf[n-1]
		}
		if e == io.EOF {
			break
		}
		if e != nil {
			return 0, e
		}
	}
	if last != '\n' {
		lines++
	}
	return lines, nil
}
