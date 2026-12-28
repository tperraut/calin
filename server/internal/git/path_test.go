package git

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"testing"

	"calin/internal/files"
)

func refusesPath(t *testing.T, root, rel string) {
	t.Helper()
	fails[*InvalidPathError](t, second(ResolvePath(root, rel)), rel)
}

func resolvesTo(t *testing.T, root, rel, want string) {
	t.Helper()
	equal(t, must(ResolvePath(root, rel))(t), want, rel)
}

func TestLexicalRules(t *testing.T) {
	t.Parallel()
	root := newSandbox(t).repo("repo")
	for _, rel := range []string{
		"..", "../x", "a/../b", "a/..", "/etc/passwd", "/", ".git", ".git/config", "a/.git/x", ".GIT/config", "a\x00b",
	} {
		refusesPath(t, root, rel)
	}
}

func TestAcceptsPlainPathsAndNormalizesThem(t *testing.T) {
	t.Parallel()
	root := newSandbox(t).repo("repo")
	write(t, root, "src/deep/a.rs", "x")
	resolvesTo(t, root, "", root)
	resolvesTo(t, root, ".", root)
	resolvesTo(t, root, "src/deep/a.rs", root+"/src/deep/a.rs")
	equal(t, must(resolve(root, "./src//deep/"))(t).rel, "src/deep")
	resolvesTo(t, root, ".gitignore", root+"/.gitignore")
	resolvesTo(t, root, "a..b/...", root+"/a..b/...")
}

func TestPathThatDoesNotExistYetIsFine(t *testing.T) {
	t.Parallel()
	root := newSandbox(t).repo("repo")
	mkdir(t, root+"/src")
	resolvesTo(t, root, "src/new/deeper/file.txt", root+"/src/new/deeper/file.txt")
	resolvesTo(t, root, "README.md/x", root+"/README.md/x")
}

func TestSymlinksOutOfTheRootAreRefused(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	root, outside := s.repo("repo"), s.dir("outside")
	write(t, outside, "secret", "s")
	symlink(t, outside+"/secret", root, "leak")
	symlink(t, outside, root, "out")
	symlink(t, "../outside/secret", root, "relative-leak")
	for _, rel := range []string{"leak", "relative-leak", "out", "out/secret", "out/new/file.txt"} {
		refusesPath(t, root, rel)
	}
}

func TestSymlinksInsideTheRootAreFollowed(t *testing.T) {
	t.Parallel()
	root := newSandbox(t).repo("repo")
	write(t, root, "real/f", "x")
	symlink(t, "real", root, "alias")
	symlink(t, "real/f", root, "f-link")

	resolvesTo(t, root, "alias/f", root+"/real/f")
	resolvesTo(t, root, "f-link", root+"/real/f")
	resolvesTo(t, root, "alias/new.txt", root+"/real/new.txt")
	equal(t, must(resolveNoFollow(root, "f-link"))(t).abs, root+"/f-link")
	equal(t, must(resolveNoFollow(root, "alias/f"))(t).abs, root+"/real/f")
}

func TestDanglingAndGitBoundSymlinksAreRefused(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	root := s.repo("repo")
	symlink(t, s.path("nowhere"), root, "dangling")
	symlink(t, "loop-b", root, "loop-a")
	symlink(t, "loop-a", root, "loop-b")
	symlink(t, ".git", root, "sneaky")
	for _, rel := range []string{"dangling", "dangling/x", "loop-a", "sneaky", "sneaky/config"} {
		refusesPath(t, root, rel)
	}
}

func TestTheRootMayItselfBeReachedThroughASymlink(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	root := s.repo("repo")
	symlink(t, root, s.root, "alias")
	resolvesTo(t, s.path("alias"), "README.md", root+"/README.md")
	fails[*NotFoundError](t, second(ResolvePath(s.path("missing"), "x")))
}

func TestNoFollowNeedsAFileName(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	root := s.repo("repo")
	fails[*InvalidPathError](t, second(resolveNoFollow(root, "")))
	symlink(t, s.dir("outside"), root, "out")
	fails[*InvalidPathError](t, second(resolveNoFollow(root, "out/file")))
}

func TestLinkSwappedInAfterTheCheckIsNotFollowed(t *testing.T) {
	t.Parallel()
	for name, target := range map[string]string{
		"outside":         "../outside",
		"inside":          "other",
		"into .git":       ".git",
		"absolute inside": "",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := newSandbox(t)
			root := s.repo("repo")
			for _, dir := range []string{s.path("outside"), root + "/other", root + "/.git", root + "/dir"} {
				write(t, dir, "f.txt", "in "+dir)
			}
			if target == "" {
				target = root + "/other"
			}
			file := must(resolve(root, "dir/f.txt"))(t)
			folder := must(resolve(root, "dir"))(t)
			check(t, os.Rename(root+"/dir", root+"/dir.real"))
			symlink(t, target, root, "dir")

			_, err := file.open()
			isTrue(t, errors.Is(err, files.ErrSwapped), "open", err)
			_, _, err = file.parent()
			isTrue(t, errors.Is(err, files.ErrSwapped), "parent", err)
			_, err = folder.folder()
			isTrue(t, errors.Is(err, files.ErrSwapped), "folder", err)
			isTrue(t, errors.Is(file.removeFolder(must(begin(t.Context()))(t)), files.ErrSwapped), "removeAll")
		})
	}
}

func TestFileSwappedForALinkAfterTheCheckIsNotOpened(t *testing.T) {
	t.Parallel()
	root := newSandbox(t).repo("repo")
	write(t, root, "a.txt", "a")
	write(t, root, "b.txt", "b")
	at := must(resolve(root, "a.txt"))(t)
	remove(t, root, "a.txt")
	symlink(t, "b.txt", root, "a.txt")
	_, err := at.open()
	isTrue(t, errors.Is(err, files.ErrSwapped), err)
	contains(t, useError("a.txt", at, err).Error(), "invalid path \"a.txt\"")
}

// chain makes n links that lead to target one after the other, and gives the first.
func chain(t *testing.T, s sandbox, target string, n int) string {
	t.Helper()
	for range n {
		link := s.path(fmt.Sprintf("link%d", len(must(os.ReadDir(s.root))(t))))
		symlink(t, target, link)
		target = link
	}
	return target
}

// Linux gives up after 40 links.
func TestMoreLinksThanTheSystemFollowsAreRefused(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("another system, another limit")
	}
	t.Parallel()
	s := newSandbox(t)
	real := s.dir("real")
	write(t, real, "a.txt", "a")
	equal(t, must(ReadFile(chain(t, s, real, 40), "a.txt", 10))(t).Path, "a.txt")
	fails[*IOError](t, second(ReadFile(chain(t, s, real, 41), "a.txt", 10)))
	symlink(t, chain(t, s, real, 41), real, "inside")
	fails[*InvalidPathError](t, second(ResolvePath(real, "inside")))
}

func TestWorktreeBehindTooManyLinksIsNotRemoved(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	repo, path := s.repo("repo"), s.path("work")
	must(CreateWorktree(t.Context(), repo, path, "calin/x", nil))(t)
	write(t, path, "untracked.txt", "mine")
	fails[*ConflictError](t, RemoveWorktree(t.Context(), repo, chain(t, s, path, 43)))
	isTrue(t, exists(path, "untracked.txt"))
}

func TestParentOfALinksTargetIsReachedThroughTheLink(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	write(t, s.root, "elsewhere/real/deep/data", "12345")
	mkdir(t, s.path("elsewhere/real/.git"))
	mkdir(t, s.path("elsewhere/inner"))
	mkdir(t, s.path("dummy/real"))
	symlink(t, s.path("elsewhere/inner"), s.root, "dummy/inner")
	path := s.path("dummy") + "/inner/../real"
	isTrue(t, isWorktree(path))
	size, known := SizeWithin(t.Context(), path, ampleLimit)
	isTrue(t, known && size == 5, size)
	equal(t, must(SessionWorktreePath(path, "x"))(t), path+"/.worktrees/x")
	isTrue(t, !samePath("/a/link/../b", "/a/b"))
	isTrue(t, samePath("/a//b/./", "/a/b"))
}

func TestRelativeRootIsSeenFromTheCurrentFolder(t *testing.T) {
	root := newSandbox(t).dir("root")
	write(t, root, "a.txt", "a")
	t.Chdir(root)
	equal(t, must(ResolvePath(".", "a.txt"))(t), root+"/a.txt")
	equal(t, must(ResolvePath("../root", "a.txt"))(t), root+"/a.txt")
}
