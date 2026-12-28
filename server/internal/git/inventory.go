package git

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
)

// WorktreeSummary is what a list shows of a worktree on disk.
type WorktreeSummary struct {
	// BranchExists is true when the session's branch is in the clone.
	BranchExists bool

	// Uncommitted counts the paths with staged, unstaged or untracked (not ignored) changes.
	Uncommitted uint32

	// Unpushed counts the commits of the branch since its base that no remote branch has: those
	// pushed to its own remote branch, or reachable from any remote branch, do not count.
	Unpushed uint32

	// Upstream is true when the branch has its own branch on `origin`.
	Upstream bool
}

// WorktreeStatus is what a session's worktree holds that deleting it would lose (workspace spec,
// section 2).
type WorktreeStatus struct {
	WorktreeSummary

	// Exists is true when the worktree is on disk.
	Exists bool

	// Stray counts the commits of the worktree's `HEAD` that no branch and no remote has (a
	// detached `HEAD`): removing the worktree loses them.
	Stray uint32

	// Ignored counts the ignored paths in the worktree (a `.env`, a build folder): removing it
	// deletes them too. Not counted as unsaved work.
	Ignored uint32
}

// StatusOfWorktree looks at the worktree path of clone on branch, which started at base when that
// is known. A worktree that is gone, or a branch that is gone, is described, not an error.
func StatusOfWorktree(ctx context.Context, clone, path, branch string, base *string) (WorktreeStatus, error) {
	exists := isWorktree(path)
	summary, err := summarize(ctx, clone, path, branch, base, exists)
	status := WorktreeStatus{WorktreeSummary: summary, Exists: exists}
	if err != nil || !exists {
		return status, err
	}
	if status.Stray, err = stray(ctx, path); err != nil {
		return status, err
	}
	status.Ignored, err = ignoredCount(ctx, path)
	return status, err
}

// SummaryOfWorktree is nil for a worktree that is not on disk. Removal needs the full
// [StatusOfWorktree].
func SummaryOfWorktree(ctx context.Context, clone, path, branch string, base *string) (*WorktreeSummary, error) {
	if !isWorktree(path) {
		return nil, nil
	}
	summary, err := summarize(ctx, clone, path, branch, base, true)
	if err != nil {
		return nil, err
	}
	return &summary, nil
}

func isWorktree(path string) bool {
	_, err := os.Stat(filepath.Join(path, ".git"))
	return err == nil
}

func summarize(ctx context.Context, clone, path, branch string, base *string, exists bool) (WorktreeSummary, error) {
	var summary WorktreeSummary
	clone, err := workDir(clone)
	if err != nil {
		return summary, err
	}
	tip := ""
	// Empty, or an option: no such branch.
	if branch != "" && branch[0] != '-' {
		if tip, err = resolveCommit(ctx, clone, "refs/heads/"+branch); err != nil {
			return summary, err
		}
	}
	if tip != "" {
		summary.BranchExists = true
		if summary.Unpushed, err = unpushed(ctx, clone, tip, base); err != nil {
			return summary, err
		}
		pushed, err := resolveCommit(ctx, clone, trackingRef("origin", branch))
		if err != nil {
			return summary, err
		}
		summary.Upstream = pushed != ""
	}
	if exists {
		summary.Uncommitted, err = statusCount(ctx, path, "--find-renames")
	}
	return summary, err
}

func unpushed(ctx context.Context, clone, tip string, base *string) (uint32, error) {
	list := readGit(clone, "rev-list", "--count", tip, "--not", "--remotes")
	if base != nil {
		commit, err := resolveCommit(ctx, clone, *base)
		if err != nil {
			return 0, err
		}
		if commit != "" {
			list.arg(commit)
		}
	}
	out, err := list.text(ctx)
	if err != nil {
		return 0, err
	}
	return parseCount(out, "git rev-list --count")
}

func stray(ctx context.Context, dir string) (uint32, error) {
	dir, err := workDir(dir)
	if err != nil {
		return 0, err
	}
	if head, err := resolveCommit(ctx, dir, "HEAD"); err != nil || head == "" {
		return 0, err
	}
	list := readGit(dir, "rev-list", "--count", "HEAD", "--not", "--branches", "--remotes")
	out, err := list.text(ctx)
	if err != nil {
		return 0, err
	}
	return parseCount(out, list.shown)
}

// ignoredCount counts a folder once.
func ignoredCount(ctx context.Context, dir string) (uint32, error) {
	dir, err := workDir(dir)
	if err != nil {
		return 0, err
	}
	status, err := readGit(dir, "status", "--porcelain", "-z", "--ignored", "--untracked-files=normal").run(ctx)
	if err != nil {
		return 0, err
	}
	n := uint32(0)
	for entry := range statusRecords(status) {
		if bytes.HasPrefix(entry, []byte("!! ")) {
			n++
		}
	}
	return n, nil
}

// HasUncommitted tells whether the file at rel (relative to the root of the work tree dir) has
// staged, unstaged or untracked changes.
func HasUncommitted(ctx context.Context, dir, rel string) (bool, error) {
	rel, err := cleanRel(rel)
	if err != nil {
		return false, err
	}
	n, err := statusCount(ctx, dir, "--no-renames", "--", rel)
	return n > 0, err
}

// statusCount counts the paths `git status` lists, a rename once.
func statusCount(ctx context.Context, dir string, args ...string) (uint32, error) {
	dir, err := workDir(dir)
	if err != nil {
		return 0, err
	}
	status, err := readGit(dir, "status", "--porcelain", "-z", "--untracked-files=all").
		arg(args...).literalPathspecs().run(ctx)
	if err != nil {
		return 0, err
	}
	return uint32(count(statusRecords(status))), nil
}
