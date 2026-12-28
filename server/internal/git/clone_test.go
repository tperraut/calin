package git

import (
	"testing"
)

func TestClonesFromALocalPathAndFromAFileURL(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	upstream := s.repo("upstream")
	head := git(t, upstream, "rev-parse", "HEAD")

	dest := s.path("clones/deep/api")
	info := must(CloneRepo(t.Context(), upstream, dest))(t)
	equal(t, info, CloneInfo{
		Root: dest, Head: &head, Branch: new("main"), DefaultBranch: new("main"), RemoteURL: &upstream,
	})
	isTrue(t, exists(dest, "README.md"))

	url := "file://" + upstream
	info = must(CloneRepo(t.Context(), url, s.path("clones/web")))(t)
	equal(t, info.RemoteURL, &url)
}

func TestFailedCloneSaysWhyAndLeavesNothingBehind(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	dest := s.path("clones/api")
	_, err := CloneRepo(t.Context(), s.path("no-such-repo"), dest)
	contains(t, fails[*CommandError](t, err).Stderr, "does not exist")
	isTrue(t, !exists(dest))
	isTrue(t, exists(s.path("clones")))

	_, err = CloneRepo(t.Context(), s.dir("plain"), dest)
	fails[*CommandError](t, err)
	isTrue(t, !exists(dest))

	_, err = CloneRepo(t.Context(), "--upload-pack=touch pwned", dest)
	fails[*CommandError](t, err)
	isTrue(t, !exists(s.path("clones/pwned")))
}

func TestCloneThatIsNoRepositoryIsReportedAsTheCloneFailing(t *testing.T) {
	err := cloneError("/src/plain", &NotARepositoryError{"/dest", "no git repository here"})
	equal(t, *fails[*CommandError](t, err), CommandError{"git clone /src/plain", "no git repository here"})
	equal(t, *fails[*ConflictError](t, cloneError("/src", &ConflictError{"busy"})), ConflictError{"busy"})
}

func TestWhatIsAlreadyThereIsLeftAlone(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	upstream := s.repo("upstream")
	dest := s.dir("taken")
	write(t, dest, "mine.txt", "keep")
	_, err := CloneRepo(t.Context(), upstream, dest)
	fails[*ConflictError](t, err)
	equal(t, read(t, dest, "mine.txt"), "keep")

	_, err = CloneRepo(t.Context(), upstream, "relative/dest")
	isTrue(t, err != nil)
}

func TestFileNamedWithATrailingSlashIsNotClonedOver(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	upstream := s.repo("upstream")
	write(t, s.root, "taken", "keep")
	_, err := CloneRepo(t.Context(), upstream, s.path("taken")+"/")
	isTrue(t, err != nil)
	equal(t, read(t, s.root, "taken"), "keep")
}

func TestFileThatAppearsWhereAFailedCloneWasGoingIsKept(t *testing.T) {
	s := newSandbox(t)
	upstream, dest := s.repo("upstream"), s.path("taken")
	t.Setenv("GIT_TRACE", dest)
	_, err := CloneRepo(t.Context(), upstream, dest)
	fails[*CommandError](t, err)
	contains(t, read(t, s.root, "taken"), "clone")
}
