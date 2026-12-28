package git

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"calin/internal/text"
)

// WorktreeOutcome is how [CreateWorktree] got to a worktree.
type WorktreeOutcome int

const (
	// WorktreeCreated is a new branch and a new worktree.
	WorktreeCreated WorktreeOutcome = iota

	// WorktreeResumed is a new worktree on a branch that existed and that no worktree used.
	WorktreeResumed

	// WorktreeAlreadyPresent is a path that already was a worktree on that branch; nothing was
	// changed.
	WorktreeAlreadyPresent
)

// Worktree is ready for a session.
type Worktree struct {
	// Path is the root of the worktree, canonical.
	Path   string
	Branch string

	// BaseRef is the commit the session's changes are measured against. For a new branch this is
	// the start point. For an existing branch it is the merge-base of the branch and the start
	// point (the start point itself when they share no history).
	BaseRef string
	Outcome WorktreeOutcome
}

// CreateWorktree makes path a worktree of clone on branch.
//
//   - A new branch is created at start (any revision; the clone's current `HEAD` when absent).
//   - A branch that already exists and is not checked out anywhere is reused as it is; this is
//     how a session resumes after its worktree was removed. The branch is never moved or reset.
//   - Calling this again for a path that already is the worktree of that branch changes nothing
//     and succeeds.
//
// path must be absolute. Missing parent directories are created.
//
// A [ConflictError] when the branch is checked out elsewhere (the clone itself included), when
// path is a worktree of another branch or a non-empty directory, or when the clone has no
// commits. A [NotFoundError] when start names no commit.
//
// Registrations of worktrees whose directory was deleted by hand are pruned when they hold path
// or branch; their branches stay.
func CreateWorktree(ctx context.Context, clone, path, branch string, start *string) (Worktree, error) {
	request, err := newWorktreeRequest(ctx, clone, path, branch, start)
	if err != nil {
		return Worktree{}, err
	}
	worktrees, err := request.registered(ctx)
	if err != nil {
		return Worktree{}, err
	}
	if there := registeredAt(worktrees, request.target); there != nil {
		return request.alreadyPresent(ctx, there)
	}
	if err := request.checkFree(worktrees); err != nil {
		return Worktree{}, err
	}
	return request.add(ctx)
}

// worktreeRequest is a checked [CreateWorktree] call.
type worktreeRequest struct {
	clone  string
	target string
	branch string

	// ref is `refs/heads/<branch>`.
	ref string

	// start is the commit id of the start point.
	start string
}

func newWorktreeRequest(ctx context.Context, clone, path, branch string, start *string) (*worktreeRequest, error) {
	clone, err := workDir(clone)
	if err != nil {
		return nil, err
	}
	target, err := absolutize(path)
	if err != nil {
		return nil, err
	}
	var commit string
	if start != nil {
		commit, err = requireCommit(ctx, clone, *start)
	} else {
		commit, err = headOf(ctx, clone)
	}
	if err != nil {
		return nil, err
	}
	ref := "refs/heads/" + branch
	if err := checkBranchName(ctx, clone, branch, ref); err != nil {
		return nil, err
	}
	return &worktreeRequest{clone, target, branch, ref, commit}, nil
}

func checkBranchName(ctx context.Context, clone, branch, ref string) error {
	check, err := readGit(clone, "check-ref-format", ref).exec(ctx)
	if err != nil {
		return err
	}
	// A leading hyphen is a valid ref but would be read as an option.
	if !check.status.Success() || strings.HasPrefix(branch, "-") {
		return &CommandError{"git check-ref-format " + ref, text.Quote(branch) + " is not a valid branch name"}
	}
	return nil
}

// registered gives the registered worktrees, once those that are gone and hold the target path or
// the branch are pruned.
func (r *worktreeRequest) registered(ctx context.Context) ([]registration, error) {
	worktrees, err := listWorktrees(ctx, r.clone)
	if err != nil {
		return nil, err
	}
	for _, worktree := range worktrees {
		if worktree.prunable && (samePath(worktree.path, r.target) || worktree.ref == r.ref) {
			// A deleted directory still holds its path and its branch until pruned.
			if err := pruneWorktrees(ctx, r.clone); err != nil {
				return nil, err
			}
			return listWorktrees(ctx, r.clone)
		}
	}
	return worktrees, nil
}

func (r *worktreeRequest) alreadyPresent(ctx context.Context, there *registration) (Worktree, error) {
	if err := there.refuseMain(r.target); err != nil {
		return Worktree{}, err
	}
	if there.ref != r.ref {
		on := there.ref
		if on == "" {
			on = "a detached HEAD"
		}
		return Worktree{}, conflict("%s is already a worktree, on %s", r.target, on)
	}
	base, err := r.mergeBase(ctx)
	if err != nil {
		return Worktree{}, err
	}
	return Worktree{filepath.Clean(r.target), r.branch, base, WorktreeAlreadyPresent}, nil
}

// checkFree refuses a branch checked out elsewhere and a target that is in use.
func (r *worktreeRequest) checkFree(worktrees []registration) error {
	for _, worktree := range worktrees {
		if worktree.ref == r.ref {
			return conflict("branch %s is checked out at %s", r.branch, worktree.path)
		}
	}
	occupied, err := isOccupied(r.target)
	if err != nil {
		return err
	}
	if occupied {
		return conflict("%s already exists and is not an empty directory", r.target)
	}
	return nil
}

// add adds the worktree: on the existing branch, or on a new one at the start point.
func (r *worktreeRequest) add(ctx context.Context) (Worktree, error) {
	made := Worktree{Branch: r.branch, BaseRef: r.start, Outcome: WorktreeCreated}
	add := writeGit(r.clone, "worktree", "add")
	tip, err := resolveCommit(ctx, r.clone, r.ref)
	if err != nil {
		return Worktree{}, err
	}
	if tip == "" {
		// Starting from a commit id rather than a branch name also keeps git from setting an
		// upstream on the session's branch.
		add.arg("-b", r.branch, r.target, r.start)
	} else {
		// The short name, not the full ref: git only attaches HEAD to a name it finds under
		// refs/heads.
		add.arg(r.target, r.branch)
		made.Outcome = WorktreeResumed
		if made.BaseRef, err = r.mergeBase(ctx); err != nil {
			return Worktree{}, err
		}
	}
	if _, err := add.run(ctx); err != nil {
		return Worktree{}, err
	}
	if made.Path, err = canonicalize(r.target); err != nil {
		return Worktree{}, fsError(r.target, err)
	}
	return made, nil
}

// mergeBase is the best common ancestor of the branch and the start point, or the start point
// when the histories are unrelated.
func (r *worktreeRequest) mergeBase(ctx context.Context) (string, error) {
	base, found, err := readGit(r.clone, "merge-base", r.ref, r.start).probe(ctx)
	if !found {
		return r.start, err
	}
	return base, nil
}

// isOccupied is true when something other than an empty directory is at path.
func isOccupied(path string) (bool, error) {
	dir, err := os.OpenFile(path, openFolder, 0)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return false, nil
	case errors.Is(err, syscall.ENOTDIR):
		return true, nil
	case err != nil:
		return false, fsError(path, err)
	}
	defer dir.Close()
	// An error of the read counts as something being there.
	names, err := dir.Readdirnames(1)
	return len(names) > 0 || !errors.Is(err, io.EOF), nil
}

// RemoveWorktree removes the worktree at path from clone: its directory, with whatever
// uncommitted work is in it, and its registration. The branch stays.
//
// A worktree that is already gone is not an error. A [ConflictError] when path is the clone
// itself, or a directory that is not a worktree of this clone: nothing is deleted then.
func RemoveWorktree(ctx context.Context, clone, path string) error {
	clone, err := workDir(clone)
	if err != nil {
		return err
	}
	target, err := absolutize(path)
	if err != nil {
		return err
	}
	worktrees, err := listWorktrees(ctx, clone)
	if err != nil {
		return err
	}
	registered := registeredAt(worktrees, target)
	if registered == nil {
		return checkGone(clone, target)
	}
	if err := registered.refuseMain(target); err != nil {
		return err
	}
	// When only the registration is left, pruning is all there is to do.
	if !registered.prunable {
		if _, err := writeGit(clone, "worktree", "remove", "--force", target).run(ctx); err != nil {
			return err
		}
	}
	return pruneWorktrees(ctx, clone)
}

// checkGone is nil when nothing is at target, which is not a worktree of clone.
func checkGone(clone, target string) error {
	_, err := os.Lstat(target)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil
	case err != nil:
		return fsError(target, err)
	}
	return conflict("%s exists but is not a worktree of %s", target, clone)
}

func pruneWorktrees(ctx context.Context, clone string) error {
	_, err := writeGit(clone, "worktree", "prune").run(ctx)
	return err
}

// mainBranch is the branch checked out in the clone that dir is a work tree of: the clone's own,
// whichever of its work trees dir is. "" when detached.
func mainBranch(ctx context.Context, dir string) (string, error) {
	worktrees, err := listWorktrees(ctx, dir)
	if err != nil || len(worktrees) == 0 {
		return "", err
	}
	branch, isBranch := strings.CutPrefix(worktrees[0].ref, "refs/heads/")
	if !isBranch {
		return "", nil
	}
	return branch, nil
}

// registration is one entry of `git worktree list`.
type registration struct {
	// path is canonical when the directory exists.
	path string

	// ref is `refs/heads/...`, "" when detached.
	ref string

	// main is the clone's own work tree, which git lists first.
	main bool

	// prunable is true when the directory is gone and only the registration is left.
	prunable bool
}

func registeredAt(worktrees []registration, target string) *registration {
	for i := range worktrees {
		if samePath(worktrees[i].path, target) {
			return &worktrees[i]
		}
	}
	return nil
}

// refuseMain is a [ConflictError] for the clone's own work tree.
func (r *registration) refuseMain(target string) error {
	if r.main {
		return conflict("%s is the clone itself, not a worktree of it", target)
	}
	return nil
}

func listWorktrees(ctx context.Context, clone string) ([]registration, error) {
	out, err := readGit(clone, "worktree", "list", "--porcelain", "-z").run(ctx)
	if err != nil {
		return nil, err
	}
	var worktrees []registration
	// Attributes are NUL-terminated and a record starts at each `worktree` line.
	for field := range fields(out) {
		key, value, _ := strings.Cut(text.Lossy(field), " ")
		if key == "worktree" {
			path, err := canonicalize(value)
			if err != nil {
				path = value
			}
			worktrees = append(worktrees, registration{path: path, main: len(worktrees) == 0})
			continue
		}
		if len(worktrees) == 0 {
			continue
		}
		switch current := &worktrees[len(worktrees)-1]; key {
		case "branch":
			current.ref = value
		case "prunable":
			current.prunable = true
		}
	}
	return worktrees, nil
}
