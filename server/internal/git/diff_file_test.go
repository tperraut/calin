package git

import (
	"testing"

	"calin/internal/proto"
)

func TestDiffOfAddedModifiedAndDeletedFiles(t *testing.T) {
	t.Parallel()
	c := newChangedSession(t, map[string]string{"mod.txt": "old\n", "del.txt": "bye\n", "both.txt": "1\n"})
	c.write("mod.txt", "new\n")
	c.write("untracked/new file.txt", "fresh\n")
	c.write("staged.txt", "staged\n")
	c.git("add", "staged.txt")
	remove(t, c.wt, "del.txt")
	c.write("both.txt", "2\n")
	c.commit()
	c.write("both.txt", "3\n")

	for _, want := range []proto.FileDiff{
		{Path: "mod.txt", Old: new("old\n"), New: new("new\n")},
		{Path: "untracked/new file.txt", New: new("fresh\n")},
		{Path: "staged.txt", New: new("staged\n")},
		{Path: "del.txt", Old: new("bye\n")},
		// The old side is the base, not the session's own intermediate commit.
		{Path: "both.txt", Old: new("1\n"), New: new("3\n")},
	} {
		equal(t, c.diff(want.Path), want)
	}
	// The path is cleaned the same way as everywhere else.
	equal(t, c.diff("./mod.txt").Path, "mod.txt")
}

func TestDiffOfARenamedFileReadsTheOldPathAtTheBase(t *testing.T) {
	t.Parallel()
	c := newChangedSession(t, map[string]string{"old name.txt": "1\n2\n3\n4\n5\n6\n"})
	c.git("mv", "old name.txt", "new\nname.txt")
	c.write("new\nname.txt", "1\n2\n3\n4\n5\n6\n7\n")

	listed := must(Changes(t.Context(), c.wt, c.base))(t)
	equal(t, len(listed), 1)
	diff := must(DiffFile(t.Context(), c.wt, c.base, listed[0].Path, listed[0].OldPath, mib))(t)
	equal(t, diff, proto.FileDiff{
		Path: "new\nname.txt", OldPath: new("old name.txt"),
		Old: new("1\n2\n3\n4\n5\n6\n"), New: new("1\n2\n3\n4\n5\n6\n7\n"),
	})
	// Without the old path it looks like a new file.
	equal(t, c.diff("new\nname.txt").Old, nil)
}

func TestDiffOfBinaryContentHasNoSides(t *testing.T) {
	t.Parallel()
	c := newChangedSession(t, map[string]string{"was-text.txt": "text\n"})
	c.write("was-text.txt", "a\x00b")
	// Invalid UTF-8 without a NUL byte is binary too.
	c.write("latin1.txt", "caf\xe9")
	c.write("was-binary.dat", "\x00\x01\x02")
	binaryBase := c.commit()
	c.write("was-binary.dat", "now text\n")

	for _, path := range []string{"was-text.txt", "latin1.txt", "was-binary.dat"} {
		if path == "was-binary.dat" {
			c.base = binaryBase
		}
		equal(t, c.diff(path), proto.FileDiff{Path: path, Binary: true})
	}
}

func TestDiffOfAFileOverTheLimitHasNoSides(t *testing.T) {
	t.Parallel()
	c := newChangedSession(t, map[string]string{"grows.txt": "small\n", "shrinks.txt": "0123456789\n"})
	c.write("grows.txt", "0123456789\n")
	c.write("shrinks.txt", "small\n")
	for _, path := range []string{"grows.txt", "shrinks.txt"} {
		equal(t, must(DiffFile(t.Context(), c.wt, c.base, path, nil, 10))(t),
			proto.FileDiff{Path: path, TooLarge: true})
		// Exactly at the limit is fine.
		diff := must(DiffFile(t.Context(), c.wt, c.base, path, nil, 11))(t)
		isTrue(t, !diff.TooLarge && diff.Old != nil && diff.New != nil, diff)
	}
}

func TestDiffNeverFollowsASymlink(t *testing.T) {
	t.Parallel()
	c := newChangedSession(t, map[string]string{"target.txt": "content\n"})
	outside := c.sandbox.dir("outside")
	write(t, outside, "secret.txt", "secret\n")
	symlink(t, "target.txt", c.wt, "inside-link")
	symlink(t, outside+"/secret.txt", c.wt, "outside-link")
	symlink(t, outside, c.wt, "outside-dir")
	withLinks := c.commit()

	// A parent directory that leads outside is refused outright.
	fails[*InvalidPathError](t, second(DiffFile(t.Context(), c.wt, c.base, "outside-dir/secret.txt", nil, mib)))
	// A link is its target path, on both sides, as git stores it.
	equal(t, c.diff("inside-link"), proto.FileDiff{Path: "inside-link", New: new("target.txt")})
	c.base = withLinks
	target := outside + "/secret.txt"
	equal(t, c.diff("outside-link"), proto.FileDiff{Path: "outside-link", Old: &target, New: &target})
}

func TestDiffOfAFileInAnUnreadableDirectoryIsAnIOError(t *testing.T) {
	t.Parallel()
	c := newChangedSession(t, map[string]string{"a.txt": "a\n"})
	c.write("locked/f.txt", "f\n")
	lock(t, c.wt+"/locked")
	fails[*IOError](t, second(DiffFile(t.Context(), c.wt, c.base, "locked/f.txt", nil, mib)))
}

func TestDiffRejectsUnsafeAndUnknownPaths(t *testing.T) {
	t.Parallel()
	c := newChangedSession(t, map[string]string{"src/a.txt": "a\n"})
	diff := func(path string, oldPath *string) error {
		return second(DiffFile(t.Context(), c.wt, c.base, path, oldPath, mib))
	}
	for _, path := range []string{"../repo/README.md", "/etc/passwd", ".git/config", "src/.git/x", ""} {
		fails[*InvalidPathError](t, diff(path, nil), path)
	}
	fails[*InvalidPathError](t, diff("src/a.txt", new("../x")))
	// Neither side exists; a directory is not a file either.
	for _, path := range []string{"nope.txt", "src", "src/a.txt/below"} {
		equal(t, fails[*NotFoundError](t, diff(path, nil), path).What,
			path+" exists neither at the base nor on disk")
	}
}
