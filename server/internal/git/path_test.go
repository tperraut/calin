package git

import (
	"errors"
	"os"
	"testing"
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
	// Names that merely look like `.git` or `..` are ordinary names.
	resolvesTo(t, root, ".gitignore", root+"/.gitignore")
	resolvesTo(t, root, "a..b/...", root+"/a..b/...")
}

func TestPathThatDoesNotExistYetIsFine(t *testing.T) {
	t.Parallel()
	root := newSandbox(t).repo("repo")
	mkdir(t, root+"/src")
	resolvesTo(t, root, "src/new/deeper/file.txt", root+"/src/new/deeper/file.txt")
	// Below a plain file: nothing to resolve, the caller's read or write fails.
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
	// In the last one the parent escapes even though the file itself does not exist.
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
	// The no-follow form keeps the link itself but still resolves its parent.
	equal(t, must(resolveNoFollow(root, "f-link"))(t).abs, root+"/f-link")
	equal(t, must(resolveNoFollow(root, "alias/f"))(t).abs, root+"/real/f")
}

func TestDanglingAndGitBoundSymlinksAreRefused(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	root := s.repo("repo")
	// A dangling link could be created outside the root by a write.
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

// What [os.Root] alone would let through: a link that stays inside the root.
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
			isTrue(t, errors.Is(err, errSwapped), "open", err)
			_, _, err = file.parent()
			isTrue(t, errors.Is(err, errSwapped), "parent", err)
			_, err = folder.folder()
			isTrue(t, errors.Is(err, errSwapped), "folder", err)
			isTrue(t, errors.Is(file.removeAll(), errSwapped), "removeAll")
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
	isTrue(t, errors.Is(err, errSwapped), err)
	contains(t, useError("a.txt", at, err).Error(), "invalid path \"a.txt\"")
}
