package git

import (
	"context"
	"errors"
	"time"
)

// RemoteMessageLimit is the most of a remote's refusal that is kept, in characters.
const RemoteMessageLimit = 300

const OriginAhead = "origin has commits this machine does not"

type RemoteState int

const (
	// RemoteNotAsked means no remote branch was named: only the local one went.
	RemoteNotAsked RemoteState = iota

	RemoteDeleted

	// RemoteRefused means the remote said no (a protected branch, no permission, offline, or a
	// commit pushed since). The local branch is deleted all the same.
	RemoteRefused
)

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
func DeleteSessionBranch(ctx context.Context, d BranchDeletion, limit time.Duration) (RemoteDeletion, error) {
	op, err := begin(ctx)
	if err != nil {
		return RemoteDeletion{}, err
	}
	dir, ref, err := d.check(op)
	if err != nil {
		return RemoteDeletion{}, err
	}
	remote, err := d.deleteOnRemote(op, dir, ref, limit)
	if err != nil {
		return RemoteDeletion{}, err
	}
	if _, err := writeGit(op, dir, "update-ref", "-d", ref, d.Tip).run(); err != nil {
		return RemoteDeletion{}, conflict("%s was not deleted: %s", d.Branch, err)
	}
	// What `git branch -D` also forgets: its upstream, so a later branch of that name tracks
	// nothing by accident. There may be none.
	_, _ = writeGit(op, dir, "config", "--remove-section", "branch."+d.Branch).exec()
	return remote, nil
}

func (d *BranchDeletion) check(op operation) (dir, ref string, err error) {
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
	known, err := HasRemote(op, dir, d.Remote)
	if err != nil {
		return "", "", err
	}
	if !known && d.RemoteTip != nil {
		return "", "", conflict("there is no remote %s", d.Remote)
	}
	defaultBranch, err := DefaultBranch(op, dir, d.Remote)
	if err != nil {
		return "", "", err
	}
	if defaultBranch == d.Branch {
		return "", "", conflict("%s is the default branch of this repository and is never deleted", d.Branch)
	}
	if err := d.checkUnused(op, dir, ref); err != nil {
		return "", "", err
	}
	return dir, ref, d.checkTips(op, dir, ref)
}

func (d *BranchDeletion) checkUnused(op operation, dir, ref string) error {
	if err := pruneWorktrees(op, dir); err != nil {
		return err
	}
	worktrees, err := listWorktrees(op, dir)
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

func (d *BranchDeletion) deleteOnRemote(op operation, dir, ref string, limit time.Duration) (RemoteDeletion, error) {
	if d.RemoteTip == nil {
		return RemoteDeletion{}, nil
	}
	expected := *d.RemoteTip
	if held, err := isAncestor(op, dir, expected, d.Tip); err != nil {
		return RemoteDeletion{}, err
	} else if !held {
		return RemoteDeletion{RemoteRefused, OriginAhead}, nil
	}
	// The lease makes the remote refuse when its branch moved since; without a `+`, only this ref goes.
	err := overNetwork(op, limit, dir, "push", "--force-with-lease="+ref+":"+expected, d.Remote, ":"+ref)
	if err == nil {
		return RemoteDeletion{State: RemoteDeleted}, nil
	}
	words := err.Error()
	if failed, is := errors.AsType[*CommandError](err); is {
		words = failed.Stderr
	}
	return RemoteDeletion{RemoteRefused, remoteMessage(words)}, nil
}

func remoteMessage(s string) string {
	runes := []rune(s)
	if len(runes) < RemoteMessageLimit {
		return s
	}
	return string(runes[:RemoteMessageLimit-1]) + "…"
}
