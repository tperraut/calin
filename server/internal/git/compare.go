package git

import (
	"context"
	"slices"
	"strings"
	"unicode/utf8"
)

// DefaultBranchTip is the commit of the branch pull requests go to, "" when it is not known.
func DefaultBranchTip(ctx context.Context, dir, remote string) (string, error) {
	dir, err := workDir(dir)
	if err != nil {
		return "", err
	}
	branch, err := DefaultBranch(ctx, dir, remote)
	if err != nil || branch == "" {
		return "", err
	}
	return targetCommit(ctx, dir, remote, branch)
}

// targetCommit is the commit of `refs/remotes/<remote>/<target>` when it exists (the freshest
// copy), else of the local branch. Nothing here asks the network.
func targetCommit(ctx context.Context, dir, remote, target string) (string, error) {
	local, err := localRef(target)
	if err != nil {
		return "", nil
	}
	commit, err := resolveCommit(ctx, dir, trackingRef(remote, target))
	if err != nil || commit != "" {
		return commit, err
	}
	return resolveCommit(ctx, dir, local)
}

func trackingRef(remote, branch string) string { return "refs/remotes/" + remote + "/" + branch }

// ComparisonBranches lists the branches changes can be compared with, local and of remote, each
// name once and sorted.
func ComparisonBranches(ctx context.Context, dir, remote string) ([]string, error) {
	dir, err := workDir(dir)
	if err != nil {
		return nil, err
	}
	tracking := trackingRef(remote, "")
	refs, err := readGit(dir, "for-each-ref", "--format=%(refname)", "refs/heads/", tracking).run(ctx)
	if err != nil {
		return nil, err
	}
	branches := []string{}
	for name := range strings.SplitSeq(string(refs), "\n") {
		branch, known := strings.CutPrefix(name, "refs/heads/")
		if !known {
			branch, known = strings.CutPrefix(name, tracking)
		}
		_, err := localRef(branch)
		if known && err == nil && branch != "HEAD" && utf8.ValidString(name) {
			branches = append(branches, branch)
		}
	}
	slices.Sort(branches)
	return slices.Compact(branches), nil
}

// Tip is the session's side of a comparison.
type Tip struct{ branch *string }

// WorktreeHead is the `HEAD` of the work tree given: where the session's work is now. A detached
// `HEAD` has no answer.
var WorktreeHead = Tip{}

// BranchTip is the tip of a local branch, read in the clone: the work of a session whose worktree
// was deleted.
func BranchTip(branch string) Tip { return Tip{&branch} }

// TargetMergeBase is the merge base of the branch target and the session's side tip: what to
// measure the session's changes against, the way GitHub shows a pull request.
//
// target is untrusted: it only ever reaches git as part of a full ref name, and a name git would
// read as an option is refused. "", never an error, when there is nothing to compare with: the
// target exists neither on remote nor locally, tip is a detached `HEAD` or names no commit, or
// the two share no history.
func TargetMergeBase(ctx context.Context, dir, remote, target string, tip Tip) (string, error) {
	dir, err := workDir(dir)
	if err != nil {
		return "", err
	}
	commit, err := targetCommit(ctx, dir, remote, target)
	if err != nil || commit == "" {
		return "", err
	}
	ours, err := tip.commit(ctx, dir)
	if err != nil || ours == "" {
		return "", err
	}
	// Both are full commit ids, which git cannot read as an option.
	base, _, err := readGit(dir, "merge-base", commit, ours).probe(ctx)
	return base, err
}

func (t Tip) commit(ctx context.Context, dir string) (string, error) {
	if t.branch != nil {
		ref, err := localRef(*t.branch)
		if err != nil {
			return "", nil
		}
		return resolveCommit(ctx, dir, ref)
	}
	branch, err := checkedOutBranch(ctx, dir)
	if err != nil || branch == "" {
		return "", err
	}
	return resolveCommit(ctx, dir, "HEAD")
}
