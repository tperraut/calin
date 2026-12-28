package git

import (
	"context"
	"strings"
	"time"

	"calin/internal/text"
)

// PushBranch pushes branch to the branch of the same name on remote and makes that its upstream.
// Never forced: a remote branch with commits the local one lacks rejects the push, which is a
// [CommandError] with git's message. Nothing is ever asked on a terminal, the push gets no
// input, and it is killed with whatever it started (a hook, ssh) once it has run for limit: a
// [CommandError] that says it timed out.
//
// Refused before anything runs, with a [ConflictError], when branch is the repo's default branch
// ([DefaultBranch]): a session delivers through a pull request, never by pushing to the branch it
// would be merged into. A [NotFoundError] when there is no such remote or no such branch.
func PushBranch(ctx context.Context, worktree, remote, branch string, limit time.Duration) error {
	dir, ref, err := sessionBranch(ctx, worktree, remote, branch, "is never pushed to")
	if err != nil {
		return err
	}
	if _, err := requireCommit(ctx, dir, ref); err != nil {
		return err
	}
	// Both sides spelled out: a refspec that cannot start with `+` (which would force) and
	// cannot be read as an option or a tag.
	return overNetwork(ctx, limit, writeGit(dir, "push", "--set-upstream", remote, ref+":"+ref))
}

// FetchBranch makes the local branch what remote has under that name, when there is no local
// branch of that name yet: a session started from a pull request works on the pull request's own
// branch. Never forced, and an existing local branch is left as it is. Killed after limit. A
// [NotFoundError] when there is no such remote.
func FetchBranch(ctx context.Context, clone, remote, branch string, limit time.Duration) error {
	dir, ref, err := sessionBranch(ctx, clone, remote, branch, "")
	if err != nil {
		return err
	}
	if tip, err := resolveCommit(ctx, dir, ref); err != nil || tip != "" {
		return err
	}
	// Both sides spelled out, no `+`: a fetch that cannot force or be read as an option.
	return overNetwork(ctx, limit, writeGit(dir, "fetch", "--no-tags", remote, ref+":"+ref))
}

// sessionBranch gives the canonical dir and the full ref of a branch a session may work on:
// remote exists and branch is not the default one, of which never says what is never done.
func sessionBranch(ctx context.Context, dir, remote, branch, never string) (string, string, error) {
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
	ref, err := localRef(branch)
	if err != nil {
		return "", "", err
	}
	defaultBranch, err := DefaultBranch(ctx, dir, remote)
	if err != nil {
		return "", "", err
	}
	if defaultBranch == branch {
		if never == "" {
			return "", "", conflict("%s is the default branch of this repository: a session never works on it", branch)
		}
		return "", "", conflict("%s is the default branch of this repository and %s", branch, never)
	}
	return dir, ref, nil
}

func overNetwork(ctx context.Context, limit time.Duration, c *command) error {
	limited, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	done, err := noSSHPrompt(c).execWithin(limited, limit)
	if err != nil {
		return err
	}
	return done.succeeded()
}

// HasRemote is true when dir has a remote called remote.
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

// HasUnpushedCommits is true when branch has commits that the branch of the same name on remote
// did not have when it was last pushed to or fetched; also when that branch is not known to exist
// there at all.
func HasUnpushedCommits(ctx context.Context, dir, remote, branch string) (bool, error) {
	dir, err := workDir(dir)
	if err != nil {
		return false, err
	}
	tip, err := requireBranch(ctx, dir, branch)
	if err != nil {
		return false, err
	}
	pushed, err := resolveCommit(ctx, dir, trackingRef(remote, branch))
	if err != nil || pushed == "" {
		return err == nil, err
	}
	ahead, err := countCommits(ctx, dir, pushed+".."+tip)
	return ahead > 0, err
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
	status, err := readGit(dir, "status", "--porcelain", "-z", "--untracked-files=normal").run(ctx)
	return len(status) > 0, err
}

func countCommits(ctx context.Context, dir, commits string) (uint32, error) {
	out, err := readGit(dir, "rev-list", "--count", commits).text(ctx)
	if err != nil {
		return 0, err
	}
	return parseCount(out, "git rev-list --count "+commits)
}

// localRef is `refs/heads/<branch>`, for a name that can be one.
func localRef(branch string) (string, error) {
	if branch == "" || branch[0] == '-' || branch[0] == '+' || strings.ContainsAny(branch, "\n: ") {
		return "", &CommandError{"git push", text.Quote(branch) + " is not a valid branch name"}
	}
	return "refs/heads/" + branch, nil
}
