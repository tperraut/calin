package git

import (
	"os"
	"strings"
	"testing"
)

func TestSessionWorktreePathNeverLeavesTheWorktreesFolder(t *testing.T) {
	const clone = "/code/cocon"
	made := must(SessionWorktreePath(clone, "fix-the-bug-a3dwen"))(t)
	equal(t, made, "/code/cocon/.worktrees/fix-the-bug-a3dwen")
	isTrue(t, InWorktreesDir(clone, made))
	for _, bad := range []string{"", "..", ".", "../x", "a/b", "a\\b", ".hidden", "-x", "x y", "é"} {
		isTrue(t, second(SessionWorktreePath(clone, bad)) != nil, bad)
	}
	for _, title := range []string{"../../etc", "a/b\\c", ".x", "", "  -- "} {
		must(SessionWorktreePath(clone, SessionFolderName(title, testID)))(t)
	}
	for _, path := range []string{
		"/code/cocon/.worktrees/a/b", "/code/cocon/.worktrees/..", "/data/sessions/s1/work/cocon",
	} {
		isTrue(t, !InWorktreesDir(clone, path), path)
	}
}

func TestTheWorktreesFolderIsMadeOnceKeptOutOfGitAndNeverTracked(t *testing.T) {
	t.Parallel()
	repo := newSandbox(t).repo("repo")
	path := must(SessionWorktreePath(repo, "fix-a3dwen"))(t)
	check(t, PrepareWorktreesDir(t.Context(), repo))
	check(t, PrepareWorktreesDir(t.Context(), repo))
	equal(t, strings.Count(read(t, repo, ".git/info/exclude"), "/.worktrees/"), 1)
	must(CreateWorktree(t.Context(), repo, path, "calin/fix-a3dwen", nil))(t)
	equal(t, git(t, repo, "status", "--porcelain", "--untracked-files=all"), "")
	isTrue(t, !exists(repo, ".gitignore") && exists(path, ".git"))
}

func TestWorktreesLinkCommittedInTheRepoIsRefused(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	repo, outside := s.repo("repo"), s.dir("outside")
	symlink(t, outside, repo, WorktreesDir)
	commitAll(t, repo, "a link")
	err := PrepareWorktreesDir(t.Context(), repo)
	isTrue(t, err != nil)
	contains(t, err.Error(), "not a folder")
	equal(t, len(must(os.ReadDir(outside))(t)), 0)
	remove(t, repo, WorktreesDir)
	write(t, repo, WorktreesDir, "x")
	isTrue(t, PrepareWorktreesDir(t.Context(), repo) != nil)
}

func TestCheckoutThatCannotHoldTheFolderSaysSo(t *testing.T) {
	t.Parallel()
	repo := newSandbox(t).repo("repo")
	check(t, os.Chmod(repo, 0o555))
	t.Cleanup(func() { check(t, os.Chmod(repo, 0o755)) })
	// Root may write anywhere; the refusal is only checked when it happened.
	if err := PrepareWorktreesDir(t.Context(), repo); err != nil || os.Geteuid() != 0 {
		isTrue(t, err != nil)
		contains(t, err.Error(), ".worktrees")
		contains(t, err.Error(), "read-only")
	}
}

func TestSessionsFolderIsKnownHoweverItsPathIsWritten(t *testing.T) {
	for path, in := range map[string]bool{
		"/c/.worktrees/a":      true,
		"/c/.worktrees/a/.":    true,
		"/c/./.worktrees//a/":  true,
		"/c/.worktrees/a/..":   false,
		"/c/.worktrees/a/b":    false,
		"/c/.worktrees":        false,
		"/c/x/../.worktrees/a": false,
	} {
		equal(t, InWorktreesDir("/c", path), in, path)
	}
}
