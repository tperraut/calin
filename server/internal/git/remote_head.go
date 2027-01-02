package git

import (
	"context"
	"slices"
	"strings"
	"time"

	"calin/internal/text"
)

// RefreshDefaultBranch asks remote which branch is its default, fetches that branch into its
// remote-tracking ref and records it as `refs/remotes/<remote>/HEAD` (workspace spec, section 6,
// "A repo's default branch"). It gives the branch's name. Local branches, tags and the work tree
// are left alone, nothing is ever asked on a terminal, and git is killed once all of it has run
// for limit.
//
// A [ConflictError] when there is no such remote or it names no default branch. A [CommandError]
// with git's words when it cannot be reached.
func RefreshDefaultBranch(ctx context.Context, clone, remote string, limit time.Duration) (string, error) {
	op, err := begin(ctx)
	if err != nil {
		return "", err
	}
	dir, err := dirWithRemote(op, clone, remote)
	if err != nil {
		return "", err
	}
	limited, cancel := op.within(limit)
	defer cancel()
	answer, err := noSSHPrompt(readGit(limited, dir, "ls-remote", "--symref", remote, "HEAD")).runWithin(limit)
	if err != nil {
		return "", err
	}
	branch := headIn(text.Lossy(answer))
	if branch == "" {
		return "", conflict("%s does not say which branch is its default", remote)
	}
	tracking := trackingRef(remote, branch)
	// git writes through a symbolic ref, to the branch it names.
	_, symbolic, err := readGit(op, dir, "symbolic-ref", "--quiet", tracking).probe()
	if err != nil {
		return "", err
	}
	if symbolic {
		if _, err := writeGit(limited, dir, "symbolic-ref", "--delete", tracking).runWithin(limit); err != nil {
			return "", err
		}
	}
	ref, err := localRef(branch)
	if err != nil {
		return "", err
	}
	// An empty refmap: the fetch moves this ref alone, whatever `remote.<name>.fetch` says.
	fetch := writeGit(limited, dir, "fetch", "--no-tags", "--no-recurse-submodules", "--refmap=", remote, "+"+ref+":"+tracking)
	if _, err := noSSHPrompt(fetch).runWithin(limit); err != nil {
		return "", err
	}
	if _, err := setHead(limited, dir, remote, branch).runWithin(limit); err != nil {
		return "", err
	}
	return branch, nil
}

// SetDefaultBranch records branch as the default branch, until the next [RefreshDefaultBranch].
// Only the clone changes, and nothing is written when it has this record already. Fails as
// [RequireRemoteBranch] does.
func SetDefaultBranch(ctx context.Context, clone, remote, branch string) error {
	op, err := begin(ctx)
	if err != nil {
		return err
	}
	dir, err := dirWithRemote(op, clone, remote)
	if err != nil {
		return err
	}
	if err := RequireRemoteBranch(op, dir, remote, branch); err != nil {
		return err
	}
	recorded, err := remoteHeadBranch(op, dir, remote)
	if err != nil || recorded == branch {
		return err
	}
	_, err = setHead(op, dir, remote, branch).run()
	return err
}

// RequireRemoteBranch is a [NotFoundError] for anything [RemoteBranches] does not list, and a
// [ConflictError] when there is no such remote. It asks no network.
func RequireRemoteBranch(ctx context.Context, clone, remote, branch string) error {
	offered, err := RemoteBranches(ctx, clone, remote)
	if err == nil && !slices.Contains(offered, branch) {
		err = &NotFoundError{"branch " + text.Quote(branch) + " on " + remote + ", as this clone last fetched it"}
	}
	return err
}

// RemoteBranches lists the branches of remote the clone has fetched, sorted. It asks no network.
func RemoteBranches(ctx context.Context, clone, remote string) ([]string, error) {
	dir, err := dirWithRemote(ctx, clone, remote)
	if err != nil {
		return nil, err
	}
	return branchesIn(ctx, dir, trackingRef(remote, ""))
}

func dirWithRemote(ctx context.Context, clone, remote string) (string, error) {
	dir, err := workDir(clone)
	if err != nil {
		return "", err
	}
	known, err := HasRemote(ctx, dir, remote)
	if err == nil && !known {
		err = conflict("this clone has no remote named %s, so its default branch is the one checked out", remote)
	}
	return dir, err
}

func setHead(op operation, dir, remote, branch string) *command {
	return writeGit(op, dir, "remote", "set-head", remote, branch)
}

// headIn is the branch in `ref: refs/heads/<branch>\tHEAD`, a line of `git ls-remote --symref`.
func headIn(answer string) string {
	for _, line := range lines(answer) {
		head, isHead := strings.CutSuffix(line, "\tHEAD")
		if branch, isBranch := strings.CutPrefix(head, "ref: refs/heads/"); isHead && isBranch {
			return branch
		}
	}
	return ""
}
