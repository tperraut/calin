package git

import (
	"strings"
	"testing"
)

func refusedClone(t *testing.T, path, reason string) {
	t.Helper()
	contains(t, fails[*NotARepositoryError](t, second(InspectClone(t.Context(), path)), path).Reason, reason)
}

func TestFolderBecomesARepositoryOnMainWithNoCommit(t *testing.T) {
	t.Parallel()
	dir := newSandbox(t).dir("fresh")
	check(t, InitRepository(t.Context(), dir))
	info := must(InspectClone(t.Context(), dir))(t)
	equal(t, info.Head, nil)
	equal(t, info.Branch, new("main"))
	isTrue(t, strings.HasPrefix(must(Version(t.Context()))(t), "git version"))
}

func TestAcceptsTheRootOfAClone(t *testing.T) {
	t.Parallel()
	repo := newSandbox(t).repo("repo")
	head := git(t, repo, "rev-parse", "HEAD")
	// No `origin`, so the checked-out branch stands in as the default one.
	equal(t, must(InspectClone(t.Context(), repo))(t),
		CloneInfo{Root: repo, Head: &head, Branch: new("main"), DefaultBranch: new("main")})
	equal(t, must(HeadCommit(t.Context(), repo))(t), head)
}

func TestRefusesWhatIsNotAWorkTreeRoot(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	repo := s.repo("repo")
	write(t, repo, "src/lib.rs", "")
	refusedClone(t, repo+"/src", "subdirectory")
	refusedClone(t, repo+"/.git", "git directory")
	refusedClone(t, repo+"/README.md", "not a directory")
	refusedClone(t, repo+"/missing", "")
	refusedClone(t, s.dir("plain"), "no git repository")
	refusedClone(t, s.bare("bare.git"), "bare")
}

func TestDefaultBranchComesFromOriginHead(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	upstream := s.repo("upstream")
	clone := s.clone(upstream, "clone")
	git(t, clone, "switch", "-q", "-c", "feature")

	info := must(InspectClone(t.Context(), clone))(t)
	equal(t, info.Branch, new("feature"))
	equal(t, info.DefaultBranch, new("main"))
	equal(t, info.RemoteURL, &upstream)

	// A remote whose HEAD was never fetched falls back to the current branch.
	git(t, clone, "remote", "set-head", "origin", "--delete")
	info = must(InspectClone(t.Context(), clone))(t)
	equal(t, info.DefaultBranch, new("feature"))
	isTrue(t, info.RemoteURL != nil)
}

func TestDetachedHeadHasNoBranch(t *testing.T) {
	t.Parallel()
	repo := newSandbox(t).repo("repo")
	head := git(t, repo, "rev-parse", "HEAD")
	git(t, repo, "checkout", "-q", "--detach")
	equal(t, must(InspectClone(t.Context(), repo))(t), CloneInfo{Root: repo, Head: &head})
}

func TestRepositoryWithoutCommitsHasNoHead(t *testing.T) {
	t.Parallel()
	repo := newSandbox(t).dir("empty")
	git(t, repo, "init", "-q", "-b", "trunk")
	info := must(InspectClone(t.Context(), repo))(t)
	equal(t, info.Head, nil)
	equal(t, info.Branch, new("trunk"))
	fails[*ConflictError](t, second(HeadCommit(t.Context(), repo)))
}

func TestHeadCommitFollowsNewCommitsAndNeedsARoot(t *testing.T) {
	t.Parallel()
	repo := newSandbox(t).repo("repo")
	write(t, repo, "src/a.txt", "a\n")
	latest := commitAll(t, repo, "second")
	equal(t, must(HeadCommit(t.Context(), repo))(t), latest)
	// A subdirectory must not answer for the repository around it.
	fails[*NotARepositoryError](t, second(HeadCommit(t.Context(), repo+"/src")))
	fails[*NotFoundError](t, second(HeadCommit(t.Context(), repo+"/missing")))
}
