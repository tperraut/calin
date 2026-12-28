package git

import (
	"context"
	"strings"
	"time"
)

// CommitAll stages everything in worktree that is not ignored and commits it on the branch that
// is checked out, with message as it is. It gives the new commit, or "" when nothing differed
// from `HEAD` once everything was staged.
//
// The commit is made with the machine's git identity and runs the repo's hooks, like a commit
// made by hand. It is never an amend.
//
// Every git command it runs gets no input and nothing to ask on, and all of them together get
// limit: at the limit the one running is killed with whatever it started (a hook included), and
// the error says so.
//
// A [ConflictError] when git has no name or email to commit with; the changes are staged then,
// and nothing else happened. A [CommandError] with git's own words when the commit fails, for
// example in a hook, or when it timed out.
func CommitAll(ctx context.Context, worktree, message string, limit time.Duration) (string, error) {
	dir, err := workDir(worktree)
	if err != nil {
		return "", err
	}
	return committer{dir: dir, limit: limit}.commit(ctx, message)
}

// CommitFile commits the file at rel (relative to the root of dir, which must be a work tree) and
// nothing else, whatever else is staged: what a user saved from Calin into their own checkout.
// Like [CommitAll] otherwise.
func CommitFile(ctx context.Context, dir, rel, message string, limit time.Duration) (string, error) {
	dir, err := workDir(dir)
	if err != nil {
		return "", err
	}
	if rel, err = cleanRel(rel); err != nil {
		return "", err
	}
	return committer{dir, &rel, limit}.commit(ctx, message)
}

type committer struct {
	dir string

	// only is the one file to commit; everything when nil.
	only  *string
	limit time.Duration
}

func (c committer) commit(ctx context.Context, message string) (string, error) {
	if strings.TrimSpace(message) == "" {
		return "", conflict("a commit needs a message")
	}
	limited, cancel := context.WithTimeout(ctx, c.limit)
	defer cancel()
	changed, err := c.stage(limited)
	if err != nil || !changed {
		return "", err
	}
	if err := c.requireIdentity(limited); err != nil {
		return "", err
	}

	git := writeGit(c.dir, configuredIdentityOnly...).arg("commit", "--quiet")
	if c.only != nil {
		git.literalPathspecs().arg("--only")
	}
	// One argument, whatever the message holds; stdin stays closed so that a hook reading it ends
	// at once instead of waiting.
	git.argShownAs("--message="+message, "--message=<message>")
	if c.only != nil {
		git.arg("--", *c.only)
	}
	if err := c.run(limited, git); err != nil {
		return "", err
	}
	made, err := resolveCommit(context.WithoutCancel(ctx), c.dir, "HEAD")
	if err == nil && made == "" {
		err = &NotFoundError{"the commit that was just made"}
	}
	return made, err
}

// stage is true when the index then differs from `HEAD`.
func (c committer) stage(ctx context.Context) (bool, error) {
	add, diff := writeGit(c.dir, "add"), readGit(c.dir, "diff", "--cached", "--quiet")
	if c.only != nil {
		add.literalPathspecs().arg("--", *c.only)
		// No commit named: against `HEAD`, or the empty tree in a repo with no commit yet.
		diff.literalPathspecs().arg("--", *c.only)
	} else {
		add.arg("--all")
	}
	if err := c.run(ctx, add); err != nil {
		return false, err
	}
	staged, err := diff.execWithin(ctx, c.limit)
	if err != nil {
		return false, err
	}
	// Status 1 says the index differs from `HEAD`.
	switch code, exited := staged.status.Code(); {
	case exited && code == 0:
		return false, nil
	case exited && code == 1:
		return true, nil
	}
	return false, staged.failure()
}

// configuredIdentityOnly makes git refuse to invent an identity from the user and host names: a
// commit signed `calin@vps.(none)` is worse than an error that says why.
var configuredIdentityOnly = []string{"-c", "user.useConfigOnly=true"}

func (c committer) requireIdentity(ctx context.Context) error {
	for _, who := range []string{"GIT_AUTHOR_IDENT", "GIT_COMMITTER_IDENT"} {
		known, err := readGit(c.dir, configuredIdentityOnly...).arg("var", who).execWithin(ctx, c.limit)
		if err != nil {
			return err
		}
		if !known.status.Success() {
			return conflict("git has no identity to commit with: set one with `git config --global " +
				"user.name \"Your Name\"` and `git config --global user.email you@example.com`")
		}
	}
	return nil
}

func (c committer) run(ctx context.Context, git *command) error {
	done, err := git.execWithin(ctx, c.limit)
	if err != nil {
		return err
	}
	return done.succeeded()
}
