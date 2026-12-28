package git

import (
	"context"
	"errors"
	"time"
)

// RemoteMessageLimit is the most of a remote's refusal that is kept, in characters.
const RemoteMessageLimit = 300

// OriginAhead is why a remote branch ahead of the local one is kept.
const OriginAhead = "origin has commits this machine does not"

// RemoteState is what became of a session branch's copy on the remote.
type RemoteState int

const (
	// RemoteNotAsked means no remote branch was named: only the local one went.
	RemoteNotAsked RemoteState = iota

	RemoteDeleted

	// RemoteRefused means the remote said no (a protected branch, no permission, offline, or a
	// commit pushed since). The local branch is deleted all the same.
	RemoteRefused
)

// RemoteDeletion is what became of a session branch's copy on the remote, and why when it stayed.
type RemoteDeletion struct {
	State RemoteState

	// Reason is the remote's words, at most [RemoteMessageLimit] characters.
	Reason string
}

// BranchDeletion names a session branch to delete and the commits the user confirmed.
type BranchDeletion struct {
	Clone, Remote, Branch string

	// Tip is the commit the local branch must still be at.
	Tip string

	// RemoteTip, when given, asks to delete the branch of the same name on Remote too, which must
	// still be at that commit there.
	RemoteTip *string
}

// DeleteSessionBranch deletes the session branch d names.
//
// The caller decided that the branch is merged and that the user confirmed these commits. This
// refuses, before anything is deleted, with a [ConflictError]: the repository's default branch, a
// branch checked out in any work tree (the clone's own included), a local tip that is not d.Tip,
// and a `<remote>/<branch>` that is not d.RemoteTip as the clone knows it. A [NotFoundError] when
// the branch is gone, a [CommandError] for a name that cannot be a branch.
//
// The remote branch goes first, with a lease (`--force-with-lease`) on d.RemoteTip, so a branch
// someone pushed to since is kept; a refusal there is [RemoteRefused] and the local branch is
// deleted all the same, with `git update-ref -d`, which fails when the tip moved, never `git
// branch -D`. The push gets no input, asks nothing on a terminal and is killed after limit, as a
// push of the session's branch is.
//
// When ctx is done before the remote answered, the local branch stays.
func DeleteSessionBranch(ctx context.Context, d BranchDeletion, limit time.Duration) (RemoteDeletion, error) {
	dir, ref, err := d.check(ctx)
	if err != nil {
		return RemoteDeletion{}, err
	}
	remote, err := d.deleteOnRemote(ctx, dir, ref, limit)
	if err != nil {
		return RemoteDeletion{}, err
	}
	// The remote branch may be gone: what is left to do no longer depends on who waits.
	ctx = context.WithoutCancel(ctx)
	// Compare-and-delete: git refuses when the branch no longer points at the tip.
	if _, err := writeGit(dir, "update-ref", "-d", ref, d.Tip).run(ctx); err != nil {
		return RemoteDeletion{}, conflict("%s was not deleted: %s", d.Branch, err)
	}
	// What `git branch -D` also forgets: its upstream, so a later branch of that name tracks
	// nothing by accident. There may be none.
	_, _ = writeGit(dir, "config", "--remove-section", "branch."+d.Branch).exec(ctx)
	return remote, nil
}

// check refuses what git itself can tell is unsafe, and gives the canonical clone and the
// branch's full ref.
func (d *BranchDeletion) check(ctx context.Context) (dir, ref string, err error) {
	if dir, err = workDir(d.Clone); err != nil {
		return "", "", err
	}
	if ref, err = localRef(d.Branch); err != nil {
		return "", "", err
	}
	if err := requireCommitID(d.Tip); err != nil {
		return "", "", err
	}
	if d.RemoteTip != nil {
		if err := requireCommitID(*d.RemoteTip); err != nil {
			return "", "", err
		}
	}
	known, err := HasRemote(ctx, dir, d.Remote)
	if err != nil {
		return "", "", err
	}
	if !known && d.RemoteTip != nil {
		return "", "", conflict("there is no remote %s", d.Remote)
	}
	defaultBranch, err := DefaultBranch(ctx, dir, d.Remote)
	if err != nil {
		return "", "", err
	}
	if defaultBranch == d.Branch {
		return "", "", conflict("%s is the default branch of this repository and is never deleted", d.Branch)
	}
	if err := d.checkUnused(ctx, dir, ref); err != nil {
		return "", "", err
	}
	return dir, ref, d.checkTips(ctx, dir, ref)
}

func (d *BranchDeletion) checkUnused(ctx context.Context, dir, ref string) error {
	// A worktree whose folder was deleted by hand no longer holds the branch.
	if err := pruneWorktrees(ctx, dir); err != nil {
		return err
	}
	worktrees, err := listWorktrees(ctx, dir)
	if err != nil {
		return err
	}
	for _, worktree := range worktrees {
		if worktree.ref == ref {
			return conflict("%s is checked out at %s", d.Branch, worktree.path)
		}
	}
	return nil
}

func (d *BranchDeletion) checkTips(ctx context.Context, dir, ref string) error {
	now, err := resolveCommit(ctx, dir, ref)
	switch {
	case err != nil:
		return err
	case now == "":
		return &NotFoundError{"branch " + d.Branch}
	case now != d.Tip:
		return conflict("%s moved since it was read: it is at %s, not %s", d.Branch, now, d.Tip)
	case d.RemoteTip == nil:
		return nil
	}
	there, err := resolveCommit(ctx, dir, trackingRef(d.Remote, d.Branch))
	if err != nil || there == *d.RemoteTip {
		return err
	}
	if there == "" {
		there = "nothing"
	}
	return conflict("%s/%s moved since it was read: it is at %s, not %s", d.Remote, d.Branch, there, *d.RemoteTip)
}

// deleteOnRemote deletes ref on the remote only while it is at the expected commit there. An
// error means that ctx was done, or that git could not tell what the branches hold.
func (d *BranchDeletion) deleteOnRemote(ctx context.Context, dir, ref string, limit time.Duration) (RemoteDeletion, error) {
	if d.RemoteTip == nil {
		return RemoteDeletion{}, ctxError(ctx)
	}
	expected := *d.RemoteTip
	// Only what the local branch holds goes: commits only origin has stay there.
	if held, err := isAncestor(ctx, dir, expected, d.Tip); err != nil {
		return RemoteDeletion{}, err
	} else if !held {
		return RemoteDeletion{RemoteRefused, OriginAhead}, nil
	}
	// The lease makes the remote refuse when its branch moved since; the refspec has no `+` and
	// deletes this one ref, nothing else.
	err := overNetwork(ctx, limit, writeGit(dir, "push", "--force-with-lease="+ref+":"+expected, d.Remote, ":"+ref))
	if err == nil {
		return RemoteDeletion{State: RemoteDeleted}, nil
	}
	if err := ctxError(ctx); err != nil {
		return RemoteDeletion{}, err
	}
	words := err.Error()
	if failed, is := errors.AsType[*CommandError](err); is {
		words = failed.Stderr
	}
	return RemoteDeletion{RemoteRefused, remoteMessage(words)}, nil
}

func ctxError(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return &IOError{"deleting a session's branch", err}
	}
	return nil
}

func remoteMessage(s string) string {
	runes := []rune(s)
	if len(runes) < RemoteMessageLimit {
		return s
	}
	return string(runes[:RemoteMessageLimit-1]) + "…"
}
