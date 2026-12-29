// Package checkout identifies a working copy independently of its branch and HEAD.
package checkout

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	git "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/jmylchreest/aide/aide/pkg/anchor"
)

type Info struct {
	ID        string `json:"id"`
	Root      string `json:"root"`
	GitDir    string `json:"git_dir,omitempty"`
	CommonDir string `json:"common_dir,omitempty"`
	Branch    string `json:"branch,omitempty"`
	Commit    string `json:"commit,omitempty"`
}

// RootFor selects the caller's checkout only when it belongs to this project.
// An explicit database for a different project continues to address that project.
func RootFor(project, cwd string) string {
	project = canonical(project)
	root, admin, common, err := locate(cwd)
	if err == nil {
		_, _, expected, e := locate(project)
		if e == nil && common == expected && admin != "" {
			return root
		}
	}
	return project
}

// InLinkedWorktree checks whether path is inside a worktree registered by
// project. A .git pointer alone can be copied into an unrelated directory.
// Check the reciprocal link without scanning other checkouts or creating IDs.
func InLinkedWorktree(project, path string) bool {
	wt, admin, common, err := locate(path)
	if err != nil || filepath.Dir(admin) != filepath.Join(common, "worktrees") || !anchor.Contains(wt, path) {
		return false
	}
	root, expected := mainCheckout(project)
	return expected != "" && common == expected && wt != root && registeredRoot(admin) == wt
}

// Resolve validates repository membership and persists an opaque identity in
// per-worktree Git metadata. The file survives moves and branch changes, and
// disappears with Git's registration on removal. Non-Git projects use .aide.
func Resolve(project, path string) (Info, error) {
	return resolve(project, path, true)
}

// Lookup resolves a previously registered checkout without creating its
// identity, local directory or ignore file. A missing ID returns os.ErrNotExist
// wrapped in a PathError.
func Lookup(project, path string) (Info, error) {
	return resolve(project, path, false)
}

func resolve(project, path string, create bool) (Info, error) {
	// go-git's upward discovery also accepts missing paths. Never let a stale
	// worktree directory silently discover its parent's repository instead.
	stat, err := os.Stat(path)
	if err != nil {
		return Info{}, fmt.Errorf("checkout directory %q: %w", path, err)
	}
	if !stat.IsDir() {
		return Info{}, fmt.Errorf("checkout path %q is not a directory", path)
	}
	project = canonical(project)
	root, admin, common, err := locate(path)
	if err != nil {
		if !anchor.Contains(project, canonical(path)) {
			return Info{}, fmt.Errorf("checkout is outside project: %s", path)
		}
		if _, e := os.Stat(filepath.Join(project, ".git")); !os.IsNotExist(e) {
			return Info{}, err
		}
		root, admin, common = project, "", ""
	} else {
		_, _, expected, e := locate(project)
		if e != nil || common != expected {
			return Info{}, fmt.Errorf("checkout %s does not belong to %s", path, project)
		}
	}
	markerDir := admin
	if markerDir == "" {
		markerDir = filepath.Join(root, ".aide", "local")
	}
	idPath := filepath.Join(markerDir, "aide-checkout-id")
	var id string
	if create {
		if admin == "" {
			if err := EnsureIgnoredDir(markerDir); err != nil {
				return Info{}, err
			}
		} else if err := os.MkdirAll(markerDir, 0700); err != nil {
			return Info{}, err
		}
		id, err = identity(idPath)
	} else {
		id, err = readIdentity(idPath)
	}
	if err != nil {
		return Info{}, err
	}
	c := Info{ID: id, Root: root, GitDir: admin, CommonDir: common}
	c.Branch, c.Commit = GitHead(root)
	return c, nil
}

// GitHead reads the current checkout without registering an AIDE identity.
// An unborn branch has no commit and a detached HEAD has no branch.
func GitHead(root string) (branch, commit string) {
	if repo, e := git.PlainOpenWithOptions(root, &git.PlainOpenOptions{EnableDotGitCommonDir: true}); e == nil {
		if ref, e := repo.Reference(plumbing.HEAD, false); e == nil && ref.Type() == plumbing.SymbolicReference && ref.Target().IsBranch() {
			branch = ref.Target().Short()
		}
		if head, e := repo.Head(); e == nil {
			commit = head.Hash().String()
			if head.Name().IsBranch() {
				branch = head.Name().Short()
			}
		}
	}
	return branch, commit
}

// MayExist conservatively checks a recorded checkout without creating an ID.
// A matching Git registration preserves locked or temporarily unmounted
// worktrees. Missing/corrupt identities and I/O failures are inconclusive.
// A different valid identity proves that a path has been reused.
func MayExist(c Info) bool {
	if c.GitDir == "" || identityMayMatch(c.GitDir, c.ID) {
		return true
	}
	if _, err := os.Lstat(c.Root); err != nil {
		return !os.IsNotExist(err)
	}
	root, admin, _, err := locate(c.Root)
	if err != nil || root != canonical(c.Root) {
		return true
	}
	return identityMayMatch(admin, c.ID)
}

func identityMayMatch(dir, id string) bool {
	data, err := os.ReadFile(filepath.Join(dir, "aide-checkout-id"))
	if err == nil {
		found := strings.TrimSpace(string(data))
		return !validID(found) || found == id
	}
	// An existing registration with a missing marker must not be discarded.
	_, err = os.Lstat(dir)
	return !os.IsNotExist(err)
}

// EnsureIgnoredDir installs a default only on first use. Existing ignore files
// belong to the user and are never overwritten, including explicit overrides.
func EnsureIgnoredDir(dir string) error {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(dir, ".gitignore"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if os.IsExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	_, err = f.WriteString("# Generated local data; edit this file to explicitly opt into tracking.\n*\n")
	ce := f.Close()
	if err != nil {
		return err
	}
	return ce
}

func canonical(p string) string {
	a, e := filepath.Abs(p)
	if e != nil {
		return anchor.RealPath(p)
	}
	return anchor.RealPath(a)
}

// SourcePath resolves a file only within the selected checkout, including
// symlink resolution. Relative paths never depend on the daemon's cwd.
func SourcePath(root, path string) (string, string, error) {
	if path == "" {
		return "", "", fmt.Errorf("file path is required")
	}
	abs := path
	if !filepath.IsAbs(abs) {
		abs = filepath.Join(root, path)
	}
	abs = filepath.Clean(abs)
	if !anchor.Contains(root, abs) || !anchor.Contains(anchor.RealPath(root), anchor.RealPath(abs)) {
		return "", "", fmt.Errorf("file %q is outside checkout", path)
	}
	rel, err := filepath.Rel(root, abs)
	if err != nil {
		return "", "", err
	}
	return abs, rel, nil
}

func locate(path string) (root, admin, common string, err error) {
	repo, err := git.PlainOpenWithOptions(path, &git.PlainOpenOptions{DetectDotGit: true, EnableDotGitCommonDir: true})
	if err != nil {
		return "", "", "", err
	}
	wt, err := repo.Worktree()
	if err != nil {
		return "", "", "", err
	}
	root = canonical(wt.Filesystem.Root())
	admin = filepath.Join(root, ".git")
	stat, err := os.Stat(admin)
	if err != nil {
		return "", "", "", err
	}
	if !stat.IsDir() {
		data, e := os.ReadFile(admin)
		if e != nil {
			return "", "", "", e
		}
		pointer := strings.TrimSpace(string(data))
		if !strings.HasPrefix(pointer, "gitdir:") {
			return "", "", "", fmt.Errorf("invalid gitdir")
		}
		admin = strings.TrimSpace(strings.TrimPrefix(pointer, "gitdir:"))
		if !filepath.IsAbs(admin) {
			admin = filepath.Join(root, admin)
		}
	}
	admin = canonical(admin)
	common = admin
	if data, e := os.ReadFile(filepath.Join(admin, "commondir")); e == nil {
		common = strings.TrimSpace(string(data))
		if !filepath.IsAbs(common) {
			common = filepath.Join(admin, common)
		}
		common = canonical(common)
	} else if !os.IsNotExist(e) {
		return "", "", "", e
	}
	return root, admin, common, nil
}

func validID(id string) bool { b, e := hex.DecodeString(id); return e == nil && len(b) == 16 }

func readIdentity(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	id := strings.TrimSpace(string(data))
	if !validID(id) {
		return "", fmt.Errorf("invalid checkout identity at %s", path)
	}
	return id, nil
}

func identity(path string) (string, error) {
	if id, err := readIdentity(path); !os.IsNotExist(err) {
		return id, err
	}
	var value [16]byte
	if _, err := rand.Read(value[:]); err != nil {
		return "", err
	}
	id := hex.EncodeToString(value[:])
	tmp, err := os.CreateTemp(filepath.Dir(path), ".aide-checkout-*")
	if err != nil {
		return "", err
	}
	defer os.Remove(tmp.Name())
	if _, err = tmp.WriteString(id + "\n"); err == nil {
		err = tmp.Sync()
	}
	closeErr := tmp.Close()
	if err != nil {
		return "", err
	}
	if closeErr != nil {
		return "", closeErr
	}
	// Publish a complete file without replacing another process's identity.
	if err = os.Link(tmp.Name(), path); err != nil && !os.IsExist(err) {
		return "", err
	}
	return readIdentity(path)
}

func mainCheckout(project string) (root, gitdir string) {
	root, admin, common, err := locate(project)
	if err != nil || root != canonical(project) || admin != common {
		return "", ""
	}
	return root, common
}

func registeredRoot(gitdir string) string {
	data, err := os.ReadFile(filepath.Join(gitdir, "gitdir"))
	if err != nil {
		return ""
	}
	marker := strings.TrimSpace(string(data))
	if filepath.Base(marker) != ".git" {
		return ""
	}
	if !filepath.IsAbs(marker) {
		marker = filepath.Join(gitdir, marker)
	}
	return canonical(filepath.Dir(marker))
}

// Linked returns live Git worktrees without creating AIDE identities or
// opening indexes. Verify both sides of the Git link before exposing a root.
func Linked(project string) []Info {
	root, common := mainCheckout(project)
	if common == "" {
		return nil
	}
	dir := filepath.Join(common, "worktrees")
	dirs, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var result []Info
	for _, entry := range dirs {
		if !entry.IsDir() {
			continue
		}
		gitdir := filepath.Join(dir, entry.Name())
		path := registeredRoot(gitdir)
		if path == "" {
			continue
		}
		wt, actual, parent, err := locate(path)
		if err != nil || parent != common || actual != gitdir || wt != path || wt == root {
			continue
		}
		id, _ := readIdentity(filepath.Join(actual, "aide-checkout-id"))
		branch, commit := GitHead(wt)
		result = append(result, Info{ID: id, Root: wt, GitDir: actual, CommonDir: common, Branch: branch, Commit: commit})
	}
	return result
}
