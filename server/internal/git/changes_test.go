package git

import (
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"calin/internal/proto"
)

// changedSession is a session worktree, whose clone has files committed, and its base.
type changedSession struct {
	t        *testing.T
	sandbox  sandbox
	wt, base string
}

func newChangedSession(t *testing.T, files map[string]string) changedSession {
	t.Helper()
	s := newSandbox(t)
	repo := s.repo("repo")
	for path, content := range files {
		write(t, repo, path, content)
	}
	if len(files) > 0 {
		commitAll(t, repo, "base")
	}
	wt := must(CreateWorktree(t.Context(), repo, s.path("wt"), "calin/s", nil))(t)
	return changedSession{t, s, wt.Path, wt.BaseRef}
}

func (c changedSession) write(path, content string) {
	c.t.Helper()
	write(c.t, c.wt, path, content)
}

func (c changedSession) git(args ...string) string {
	c.t.Helper()
	return git(c.t, c.wt, args...)
}

func (c changedSession) commit() string {
	c.t.Helper()
	return commitAll(c.t, c.wt, "session commit")
}

func (c changedSession) diff(path string) proto.FileDiff {
	c.t.Helper()
	return must(DiffFile(c.t.Context(), c.wt, c.base, path, nil, mib))(c.t)
}

func (c changedSession) expect(expected ...proto.ChangedFile) {
	c.t.Helper()
	actual := must(Changes(c.t.Context(), c.wt, c.base))(c.t)
	for i := 1; i < len(actual); i++ {
		isTrue(c.t, actual[i-1].Path < actual[i].Path, "not sorted by path, or a path appears twice", actual[i])
	}
	equal(c.t, append([]proto.ChangedFile{}, actual...), append([]proto.ChangedFile{}, sortedFiles(expected)...))
}

func changed(path string, status proto.ChangeStatus, added, removed uint32) proto.ChangedFile {
	return proto.ChangedFile{Path: path, Status: status, Added: added, Removed: removed}
}

func changedBinary(path string, status proto.ChangeStatus) proto.ChangedFile {
	return proto.ChangedFile{Path: path, Status: status, Binary: true}
}

func renamed(from, to string, added uint32) proto.ChangedFile {
	return proto.ChangedFile{Path: to, OldPath: &from, Status: proto.ChangeStatusRenamed, Added: added}
}

const (
	added     = proto.ChangeStatusAdded
	modified  = proto.ChangeStatusModified
	deleted   = proto.ChangeStatusDeleted
	untracked = proto.ChangeStatusUntracked

	tenLines = "1\n2\n3\n4\n5\n6\n7\n8\n9\n10\n"
)

func TestFreshWorktreeHasNoChanges(t *testing.T) {
	t.Parallel()
	newChangedSession(t, map[string]string{"a.txt": "a\n"}).expect()
}

func TestEveryKindOfChangeInOneList(t *testing.T) {
	t.Parallel()
	c := newChangedSession(t, map[string]string{
		".gitignore":           "*.log\nbuild/\n",
		"committed.txt":        "one\ntwo\nthree\n",
		"unstaged.txt":         "a\nb\n",
		"deleted.txt":          "d1\nd2\n",
		"committed-delete.txt": "gone\n",
		"old name.txt":         tenLines,
		"both.txt":             "1\n2\n3\n",
		"same.txt":             "untouched\n",
		"line\nbreak.txt":      "x\n",
		"naïve café.txt":       "y\n",
	})

	// Committed on the session's branch.
	c.write("committed.txt", "one\nTWO\nthree\nfour\n")
	c.write("both.txt", "1\n2\n3\n4\n")
	c.write("with \"quotes\".txt", "q\n")
	remove(t, c.wt, "committed-delete.txt")
	c.commit()
	// Staged.
	c.write("staged.txt", "s1\ns2\n")
	c.write("image.bin", "\x00\x9f\x92\x96\x00\x01")
	c.git("add", "staged.txt", "image.bin")
	mkdir(t, c.wt+"/dir with space")
	c.git("mv", "old name.txt", "dir with space/new name.txt")
	// Unstaged.
	c.write("unstaged.txt", "a\nb\nc\n")
	c.write("both.txt", "0\n1\n2\n3\n4\n5\n")
	c.write("line\nbreak.txt", "x\nmore\n")
	c.write("naïve café.txt", "Y\n")
	remove(t, c.wt, "deleted.txt")
	// Untracked, and ignored.
	c.write("untracked.txt", "u1\nu2\nu3")
	c.write("new dir/日本語.txt", "u\n")
	c.write("new\nline.txt", "n\n")
	c.write("empty.txt", "")
	c.write("untracked.bin", "\x01\x00\x02")
	c.write("debug.log", "ignored\n")
	c.write("build/out.txt", "ignored\n")

	c.expect(
		changed("committed.txt", modified, 2, 1),
		changed("committed-delete.txt", deleted, 0, 1),
		changed("with \"quotes\".txt", added, 1, 0),
		changed("staged.txt", added, 2, 0),
		changedBinary("image.bin", added),
		renamed("old name.txt", "dir with space/new name.txt", 0),
		changed("unstaged.txt", modified, 1, 0),
		// Committed, then edited again: one entry, totals against the base.
		changed("both.txt", modified, 3, 0),
		changed("line\nbreak.txt", modified, 1, 0),
		changed("naïve café.txt", modified, 1, 1),
		changed("deleted.txt", deleted, 0, 2),
		changed("untracked.txt", untracked, 3, 0),
		changed("new dir/日本語.txt", untracked, 1, 0),
		changed("new\nline.txt", untracked, 1, 0),
		changed("empty.txt", untracked, 0, 0),
		changedBinary("untracked.bin", untracked),
	)
}

func TestRenamedAndEditedFileKeepsItsOldPathAndCounts(t *testing.T) {
	t.Parallel()
	c := newChangedSession(t, map[string]string{"src/before.rs": tenLines})
	c.git("mv", "src/before.rs", "src/after.rs")
	c.write("src/after.rs", tenLines+"l11\n")
	c.commit()
	c.write("src/after.rs", tenLines+"l11\nl12\n")
	c.expect(renamed("src/before.rs", "src/after.rs", 2))
}

func TestFileDroppedFromTheIndexIsComparedWithTheBase(t *testing.T) {
	t.Parallel()
	c := newChangedSession(t, map[string]string{"kept.txt": "k\n", "edited.txt": "e\n"})
	// Both are still on disk; git lists them as deleted and as untracked.
	c.git("rm", "-q", "--cached", "kept.txt", "edited.txt")
	c.write("edited.txt", "e\ne2\n")
	c.expect(changed("edited.txt", modified, 1, 0))
}

func TestUntrackedFilesAreCountedAcrossReadsAndSniffedLikeGit(t *testing.T) {
	t.Parallel()
	c := newChangedSession(t, nil)
	// Larger than one read, with a last line that has no newline.
	c.write("long.txt", strings.Repeat("line\n", 30_000)+"end")
	// Git only looks for a NUL in the first 8000 bytes.
	c.write("late-nul.txt", strings.Repeat("a", 8000)+"\x00\n")
	c.write("early-nul.bin", strings.Repeat("a", 7999)+"\x00\n")
	c.expect(
		changed("long.txt", untracked, 30_001, 0),
		changed("late-nul.txt", untracked, 1, 0),
		changedBinary("early-nul.bin", untracked),
	)
}

func TestUntrackedLinksAndNestedRepositories(t *testing.T) {
	t.Parallel()
	c := newChangedSession(t, nil)
	outside := c.sandbox.dir("outside")
	write(t, outside, "secret.txt", "1\n2\n3\n4\n5\n")
	symlink(t, outside+"/secret.txt", c.wt, "link")
	symlink(t, outside, c.wt, "dir-link")
	// Something an agent cloned into the worktree: not a file of this repo.
	mkdir(t, c.wt+"/vendor/dep")
	git(t, c.wt+"/vendor/dep", "init", "-q")
	c.write("vendor/dep/inner.txt", "i\n")
	// A link counts as its one-line target, never as what it points to.
	c.expect(changed("link", untracked, 1, 0), changed("dir-link", untracked, 1, 0))
}

func TestCloneEditedInPlaceIsMeasuredFromItsHead(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	repo := s.repo("repo")
	c := changedSession{t, s, repo, must(HeadCommit(t.Context(), repo))(t)}
	c.write("README.md", "# readme\nmore\n")
	c.write("notes.txt", "n\n")
	c.expect(changed("README.md", modified, 1, 0), changed("notes.txt", untracked, 1, 0))
	// Committing moves HEAD, not the base the caller stored.
	c.commit()
	c.expect(changed("README.md", modified, 1, 0), changed("notes.txt", added, 1, 0))
}

// age gives path an old timestamp, so that its index entry no longer matches it and git cannot
// tell without reading whether it changed.
func age(t *testing.T, path string) {
	t.Helper()
	then := time.Now().Add(-time.Hour)
	check(t, os.Chtimes(path, then, then))
}

func TestTouchedFilesAreNotChangesAndTheIndexIsNeverWritten(t *testing.T) {
	t.Parallel()
	c := newChangedSession(t, map[string]string{
		"edited.txt":          "a\n",
		"touched.txt":         "b\n",
		"touched.bin":         "\x00\x01\x02",
		"edited.bin":          "\x00\x01\x02",
		"script.sh":           "#!/bin/sh\n",
		"uncached.bin":        "\x00\x03",
		"uncached-edited.bin": "\x00\x04",
	})
	c.write("edited.txt", "changed\n")
	c.write("edited.bin", "\x00\x01\x03")
	check(t, os.Chmod(c.wt+"/script.sh", 0o755))
	c.git("rm", "-q", "--cached", "uncached.bin", "uncached-edited.bin")
	c.write("uncached-edited.bin", "\x00\x05")
	for _, path := range []string{"edited.txt", "touched.txt", "touched.bin", "edited.bin"} {
		age(t, filepath.Join(c.wt, path))
	}
	gitDir := c.git("rev-parse", "--absolute-git-dir")
	before, stamp := read(t, gitDir, "index"), must(os.Stat(gitDir+"/index"))(t).ModTime()

	c.expect(
		changed("edited.txt", modified, 1, 1),
		changedBinary("edited.bin", modified),
		// A mode change alone is a change, with no lines in it.
		changed("script.sh", modified, 0, 0),
		changedBinary("uncached-edited.bin", modified),
	)
	c.diff("edited.txt")
	list(t, c.wt, "")

	// Calin must never take `index.lock`: an agent's own git would fail on it.
	isTrue(t, read(t, gitDir, "index") == before, "the index was rewritten")
	equal(t, must(os.Stat(gitDir+"/index"))(t).ModTime(), stamp)
}

func TestNamesThatLookLikeGitSyntaxArePlainNames(t *testing.T) {
	t.Parallel()
	// Globs, pathspec magic and options, next to the file each could be mistaken for.
	names := []string{
		"a.txt", "*.txt", ":(top)a.txt", ":x", "-n.txt", "--output=x", "[ab].txt", "back\\slash.txt",
	}
	files := map[string]string{":touched.bin": "\x00\x01", "-edited.bin": "\x00\x02"}
	for _, name := range names {
		files[name] = name + " v1\n"
	}
	c := newChangedSession(t, files)
	expected := []proto.ChangedFile{changedBinary("-edited.bin", modified)}
	for _, name := range names {
		c.write(name, name+" v2\n")
		expected = append(expected, changed(name, modified, 1, 1))
	}
	age(t, c.wt+"/:touched.bin")
	c.write("-edited.bin", "\x00\x03")
	// Dropped from the index but still on disk: takes the blob-against-file path.
	c.git("update-index", "--force-remove", "--", ":x", "*.txt")

	c.expect(expected...)
	for _, name := range names {
		equal(t, c.diff(name), proto.FileDiff{Path: name, Old: new(name + " v1\n"), New: new(name + " v2\n")})
	}
}

func TestSubmoduleIsOneEntryAndNotText(t *testing.T) {
	t.Parallel()
	c := newChangedSession(t, map[string]string{"a.txt": "a\n"})
	c.git("-c", "protocol.file.allow=always", "submodule", "--quiet", "add", c.sandbox.repo("other"), "sub")
	c.base = c.commit()
	c.expect()

	// New commits inside the submodule move the one entry that stands for it.
	c.write("sub/inner.txt", "i\n")
	commitAll(t, c.wt+"/sub", "inner")
	c.expect(changed("sub", modified, 1, 1))
	equal(t, c.diff("sub"), proto.FileDiff{Path: "sub", Binary: true})
}

func TestBadBaseAndBadDirectory(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	c := newChangedSession(t, map[string]string{"src/a.txt": "a\n"})
	fails[*NotFoundError](t, second(Changes(ctx, c.wt, "nope")))
	fails[*NotFoundError](t, second(Changes(ctx, c.wt, "--output=x")))
	fails[*NotARepositoryError](t, second(Changes(ctx, c.wt+"/src", c.base)))
	fails[*NotFoundError](t, second(Changes(ctx, c.wt+"/missing", c.base)))
	fails[*NotFoundError](t, second(DiffFile(ctx, c.wt, "nope", "src/a.txt", nil, mib)))
}

func TestDiffOutputThatIsNotWhatGitWritesIsAnError(t *testing.T) {
	for _, out := range []string{
		":100644 100644 aaa bbb\x00a.txt\x00",
		":100644 100644 aaa bbb \x00a.txt\x00",
		":100644 100644 aaa bbb M",
		":100644 100644 aaa bbb R100\x00old.txt",
		":100644 100644 aaa bbb C100\x00old.txt",
		"1\x00",
		"1\t2\x00",
		"1\t2\t\x00old.txt\x00",
		":100644 100644 aaa bbb M\x00a.txt\x001\t2\tother.txt\x00",
	} {
		_, err := parseDiff([]byte(out))
		equal(t, *fails[*CommandError](t, err, out),
			CommandError{"git diff-index --raw --numstat -z", "unexpected output"}, out)
	}
}

func TestCopyInTheDiffIsANewFile(t *testing.T) {
	out := ":100644 100644 aaa " + strings.Repeat("0", 40) + " C075\x00src.txt\x00copy.txt\x00" +
		"3\t0\t\x00src.txt\x00copy.txt\x00"
	parsed := must(parseDiff([]byte(out)))(t)
	equal(t, len(parsed), 1)
	isTrue(t, *parsed["copy.txt"] == changedPath{
		file: changed("copy.txt", added, 3, 0), oldBlob: "aaa", counted: true,
	}, parsed["copy.txt"])
}

func TestSocketIsNotAChangeAndItsDiffIsBinary(t *testing.T) {
	t.Parallel()
	c := newChangedSession(t, map[string]string{"a.txt": "a\n"})
	defer must(net.Listen("unix", c.wt+"/socket"))(t).Close()
	c.expect()
	equal(t, c.diff("socket"), proto.FileDiff{Path: "socket", Binary: true})
}
