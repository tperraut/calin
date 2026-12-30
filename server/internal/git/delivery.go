package git

import (
	"context"
	"strings"
	"time"

	"calin/internal/text"
)

// FetchBranch makes the local branch what remote has under that name, when there is no local
// branch of that name yet: a session started from a pull request works on the pull request's own
// branch. Never forced, and an existing local branch is left as it is. Killed after limit. A
// [NotFoundError] when there is no such remote.
func FetchBranch(ctx context.Context, clone, remote, branch string, limit time.Duration) error {
	op, err := begin(ctx)
	if err != nil {
		return err
	}
	dir, ref, err := sessionBranch(op, clone, remote, branch)
	if err != nil {
		return err
	}
	if tip, err := resolveCommit(op, dir, ref); err != nil || tip != "" {
		return err
	}
	return overNetwork(op, limit, dir, "fetch", "--no-tags", remote, ref+":"+ref)
}

func sessionBranch(ctx context.Context, dir, remote, branch string) (string, string, error) {
	dir, err := workDir(dir)
	if err != nil {
		return "", "", err
	}
	known, err := HasRemote(ctx, dir, remote)
	if err != nil {
		return "", "", err
	}
	if !known {
		return "", "", &NotFoundError{"remote " + remote}
	}
	ref, err := pushRef(branch)
	if err != nil {
		return "", "", err
	}
	defaultBranch, err := DefaultBranch(ctx, dir, remote)
	if err != nil {
		return "", "", err
	}
	if defaultBranch == branch {
		return "", "", conflict("%s is the default branch of this repository: a session never works on it", branch)
	}
	return dir, ref, nil
}

func overNetwork(op operation, limit time.Duration, dir string, args ...string) error {
	limited, cancel := op.within(limit)
	defer cancel()
	_, err := noSSHPrompt(writeGit(limited, dir, args...)).runWithin(limit)
	return err
}

func HasRemote(ctx context.Context, dir, remote string) (bool, error) {
	dir, err := workDir(dir)
	if err != nil {
		return false, err
	}
	// A name that git would read as an option or as a config section of its own.
	if remote == "" || remote[0] == '-' || strings.ContainsAny(remote, ".\n ") {
		return false, nil
	}
	_, known, err := remoteURL(ctx, dir, remote)
	return known, err
}

// DefaultBranch is the branch pull requests of this repository go to: the one the `HEAD` of
// remote pointed to when it was last fetched, else the branch checked out in the clone itself
// (not in the worktree asking). "" when neither is known.
func DefaultBranch(ctx context.Context, dir, remote string) (string, error) {
	dir, err := workDir(dir)
	if err != nil {
		return "", err
	}
	branch, err := remoteHeadBranch(ctx, dir, remote)
	if err != nil || branch != "" {
		return branch, err
	}
	return mainBranch(ctx, dir)
}

// CurrentBranch is the branch checked out in dir, "" when `HEAD` is detached.
func CurrentBranch(ctx context.Context, dir string) (string, error) {
	dir, err := workDir(dir)
	if err != nil {
		return "", err
	}
	return checkedOutBranch(ctx, dir)
}

// CommitsAhead is how many commits branch has that base does not.
func CommitsAhead(ctx context.Context, dir, base, branch string) (uint32, error) {
	dir, err := workDir(dir)
	if err != nil {
		return 0, err
	}
	if base, err = requireCommit(ctx, dir, base); err != nil {
		return 0, err
	}
	tip, err := requireBranch(ctx, dir, branch)
	if err != nil {
		return 0, err
	}
	return countCommits(ctx, dir, base+".."+tip)
}

func requireBranch(ctx context.Context, dir, branch string) (string, error) {
	ref, err := localRef(branch)
	if err != nil {
		return "", err
	}
	return requireCommit(ctx, dir, ref)
}

// IsDirty is true when the work tree holds anything a commit would record: staged or unstaged
// changes, or untracked files that are not ignored.
func IsDirty(ctx context.Context, dir string) (bool, error) {
	dir, err := workDir(dir)
	if err != nil {
		return false, err
	}
	status, err := readGit(ctx, dir, "status", "--porcelain", "-z", "--untracked-files=normal").run()
	return len(status) > 0, err
}

func countCommits(ctx context.Context, dir, commits string) (uint32, error) {
	out, err := readGit(ctx, dir, "rev-list", "--count", commits).text()
	if err != nil {
		return 0, err
	}
	return parseCount(out, "git rev-list --count "+commits)
}

func localRef(branch string) (string, error) {
	if branch == "" || branch[0] == '-' || strings.ContainsAny(branch, "\n: ") {
		return "", invalidBranch(branch)
	}
	return "refs/heads/" + branch, nil
}

func pushRef(branch string) (string, error) {
	if strings.HasPrefix(branch, "+") {
		return "", invalidBranch(branch)
	}
	return localRef(branch)
}

func invalidBranch(branch string) error {
	return &CommandError{"git check-ref-format", text.Quote(branch) + " is not a valid branch name"}
}
