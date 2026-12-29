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

// TaskStartPoint is the commit a new task's branch starts at: the tip of the default branch the
// clone records for remote (workspace spec, section 2, "Where a task starts"). A branch that
// exists was made by an attempt that was cut short before any work, and keeps its commit. "" when
// no default branch is recorded or it has no commit.
func TaskStartPoint(ctx context.Context, dir, remote, branch string) (string, error) {
	dir, err := workDir(dir)
	if err != nil {
		return "", err
	}
	ref, err := localRef(branch)
	if err != nil {
		return "", err
	}
	if made, err := resolveCommit(ctx, dir, ref); err != nil || made != "" {
		return made, err
	}
	defaultBranch, err := remoteHeadBranch(ctx, dir, remote)
	if err != nil || defaultBranch == "" {
		return "", err
	}
	tip, err := targetCommit(ctx, dir, remote, defaultBranch)
	if err != nil || tip == "" {
		return "", err
	}
	defaultRef, err := localRef(defaultBranch)
	if err != nil {
		return "", err
	}
	local, err := resolveCommit(ctx, dir, defaultRef)
	if err != nil || local == "" {
		return tip, err
	}
	if holdsTip, err := isAncestor(ctx, dir, tip, local); err != nil || !holdsTip {
		return tip, err
	}
	return local, nil
}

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
	return branchesIn(ctx, dir, "refs/heads/", trackingRef(remote, ""))
}

// branchesIn lists the branches whose refs are under prefixes, each a full ref path ending in `/`.
func branchesIn(ctx context.Context, dir string, prefixes ...string) ([]string, error) {
	refs, err := readGit(ctx, dir, "for-each-ref", "--format=%(refname)").arg(prefixes...).run()
	if err != nil {
		return nil, err
	}
	branches := []string{}
	for name := range strings.SplitSeq(string(refs), "\n") {
		under := slices.IndexFunc(prefixes, func(prefix string) bool { return strings.HasPrefix(name, prefix) })
		if under < 0 || !utf8.ValidString(name) {
			continue
		}
		branch := name[len(prefixes[under]):]
		if _, err := localRef(branch); err == nil && branch != "HEAD" {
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
	base, _, err := readGit(ctx, dir, "merge-base", commit, ours).probe()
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
