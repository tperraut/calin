package git

import (
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func namesIn(t *testing.T, dir string) string {
	t.Helper()
	var names []string
	for _, entry := range must(os.ReadDir(dir))(t) {
		names = append(names, entry.Name())
	}
	return strings.Join(names, " ")
}

func modeOf(t *testing.T, path ...string) fs.FileMode {
	t.Helper()
	return must(os.Stat(filepath.Join(path...)))(t).Mode()
}

func isSymlink(t *testing.T, path ...string) bool {
	t.Helper()
	return isLink(must(os.Lstat(filepath.Join(path...)))(t))
}

func TestWriteThenReadRoundTrips(t *testing.T) {
	t.Parallel()
	repo := newSandbox(t).repo("repo")
	created := must(WriteFile(repo, "notes.txt", "hello\n", nil))(t)
	equal(t, created.Hash, helloHash)
	equal(t, must(ReadFile(repo, "notes.txt", mib))(t), created)

	text := "second version ✓\nwith two lines\n"
	saved := must(WriteFile(repo, "notes.txt", text, &created.Hash))(t)
	equal(t, saved.Text, &text)
	equal(t, must(ReadFile(repo, "notes.txt", mib))(t), saved)
	equal(t, read(t, repo, "notes.txt"), text)

	emptied := must(WriteFile(repo, "notes.txt", "", new(strings.ToUpper(saved.Hash))))(t)
	isTrue(t, emptied.Size == 0 && *emptied.Text == "", emptied)
	equal(t, must(ReadFile(repo, "notes.txt", mib))(t), emptied)

	equal(t, namesIn(t, repo), ".git README.md notes.txt")
}

func TestStaleHashIsAConflictAndChangesNothing(t *testing.T) {
	t.Parallel()
	repo := newSandbox(t).repo("repo")
	loaded := must(ReadFile(repo, "README.md", mib))(t).Hash
	write(t, repo, "README.md", "# changed by the agent\n")
	fails[*ConflictError](t, second(WriteFile(repo, "README.md", "mine\n", &loaded)))
	equal(t, read(t, repo, "README.md"), "# changed by the agent\n")
	equal(t, namesIn(t, repo), ".git README.md")

	remove(t, repo, "README.md")
	fails[*ConflictError](t, second(WriteFile(repo, "README.md", "mine\n", &loaded)))
	fails[*ConflictError](t, second(WriteFile(repo, "gone/dir/file.txt", "mine\n", &loaded)))
	equal(t, namesIn(t, repo), ".git")
}

func TestCreatingOverAnExistingFileIsAConflict(t *testing.T) {
	t.Parallel()
	repo := newSandbox(t).repo("repo")
	fails[*ConflictError](t, second(WriteFile(repo, "README.md", "replaced\n", nil)))
	equal(t, read(t, repo, "README.md"), "# readme\n")
	equal(t, namesIn(t, repo), ".git README.md")
}

// Not parallel: no other write may take the names it prepares.
func TestTemporaryFilesLeftByACrashDoNotBlockAWrite(t *testing.T) {
	repo := newSandbox(t).repo("repo")
	next := tempCounter.Load()
	for n := next; n < next+9; n++ {
		write(t, repo, tempName(n), "crashed\n")
	}
	must(WriteFile(repo, "new.txt", "hello\n", nil))(t)
	equal(t, read(t, repo, "new.txt"), "hello\n")
	for n := next; n < next+9; n++ {
		equal(t, read(t, repo, tempName(n)), "crashed\n", n)
	}
	isTrue(t, tempCounter.Load() > next+9, "the names were tried")
}

func TestCreatesParentDirectories(t *testing.T) {
	t.Parallel()
	repo := newSandbox(t).repo("repo")
	const path = "a/b c/d/new file.txt"
	equal(t, must(WriteFile(repo, path, "deep\n", nil))(t).Path, path)
	equal(t, read(t, repo, path), "deep\n")
	equal(t, namesIn(t, repo+"/a/b c/d"), "new file.txt")
}

func TestKeepsThePermissionBitsOfTheFileItReplaces(t *testing.T) {
	t.Parallel()
	repo := newSandbox(t).repo("repo")
	for path, mode := range map[string]fs.FileMode{"run.sh": 0o755, "private.txt": 0o600} {
		write(t, repo, path, "before\n")
		check(t, os.Chmod(repo+"/"+path, mode))
		loaded := must(ReadFile(repo, path, mib))(t).Hash
		must(WriteFile(repo, path, "#!/bin/sh\necho hi\n", &loaded))(t)
		equal(t, modeOf(t, repo, path), mode, path)
	}
	check(t, must(os.Create(repo+"/reference.txt"))(t).Close())
	must(WriteFile(repo, "created.txt", "", nil))(t)
	equal(t, modeOf(t, repo, "created.txt"), modeOf(t, repo, "reference.txt"))
}

func TestRefusesToWriteThroughASymlink(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	repo, outside := s.repo("repo"), s.dir("outside")
	write(t, outside, "target.txt", "outside\n")
	symlink(t, outside+"/target.txt", repo, "out-link")
	symlink(t, "README.md", repo, "in-link")
	symlink(t, outside+"/not-there.txt", repo, "dangling")
	symlink(t, outside, repo, "out-dir")

	outsideHash, readmeHash := hash([]byte("outside\n")), hash([]byte("# readme\n"))
	for _, tried := range []struct {
		path     string
		expected *string
	}{
		{"out-link", &outsideHash},
		{"out-link", nil},
		{"in-link", &readmeHash},
		{"in-link", nil},
		{"dangling", nil},
		{"out-dir/target.txt", &outsideHash},
		{"out-dir/new.txt", nil},
		{"out-dir/new/deeper.txt", nil},
	} {
		fails[*InvalidPathError](t, second(WriteFile(repo, tried.path, "overwritten\n", tried.expected)), tried.path)
	}
	equal(t, namesIn(t, outside), "target.txt")
	equal(t, read(t, outside, "target.txt"), "outside\n")
	equal(t, read(t, repo, "README.md"), "# readme\n")
	for _, link := range []string{"out-link", "in-link", "dangling", "out-dir"} {
		isTrue(t, isSymlink(t, repo, link), link)
	}
}

func TestWriteRejectsUnsafePathsAndNonFiles(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	repo := s.repo("repo")
	mkdir(t, repo+"/dir")
	for _, path := range []string{
		"", ".", "dir", "../escape.txt", "/tmp/calin-git-test-escape.txt", ".git/hooks/pre-commit",
		".git/config", "dir/.git/config", "dir/../../escape.txt",
	} {
		fails[*InvalidPathError](t, second(WriteFile(repo, path, "x\n", nil)), path)
	}
	isTrue(t, !exists(s.path("escape.txt")) && !exists(repo, ".git/hooks/pre-commit"))
	equal(t, namesIn(t, repo+"/dir"), "")
}

func TestWriteRefusalsSayWhatIsInTheWay(t *testing.T) {
	t.Parallel()
	repo := newSandbox(t).repo("repo")
	mkdir(t, repo+"/dir")
	symlink(t, "README.md", repo, "link")
	defer must(net.Listen("unix", repo+"/socket"))(t).Close()
	for path, why := range map[string]string{
		"link": "is a symlink", "dir": "is a directory", "socket": "is not a regular file",
	} {
		for _, expected := range []*string{nil, new(helloHash)} {
			_, err := WriteFile(repo, path, "x\n", expected)
			equal(t, *fails[*InvalidPathError](t, err), InvalidPathError{path, why})
		}
	}
	isTrue(t, isSymlink(t, repo, "link"))
	equal(t, namesIn(t, repo+"/dir"), "")
}

func TestFileInAnUnreadableDirectoryIsAnIOError(t *testing.T) {
	t.Parallel()
	repo := newSandbox(t).repo("repo")
	write(t, repo, "locked/f.txt", "f\n")
	check(t, os.Chmod(repo+"/locked", 0))
	_, err := WriteFile(repo, "locked/f.txt", "x\n", nil)
	check(t, os.Chmod(repo+"/locked", 0o755))
	fails[*IOError](t, err)
	equal(t, read(t, repo, "locked/f.txt"), "f\n")
}

func TestLegitimateNewNestedPathPassesEveryCheck(t *testing.T) {
	t.Parallel()
	repo := newSandbox(t).repo("repo")
	write(t, repo, "real/keep.txt", "")
	symlink(t, "real", repo, "alias")
	must(WriteFile(repo, "alias/new/deep/file.txt", "ok\n", nil))(t)
	equal(t, read(t, repo, "real/new/deep/file.txt"), "ok\n")
	equal(t, must(ReadFile(repo, "alias/new/deep/file.txt", mib))(t).Text, new("ok\n"))
}

func TestReplacingAFileIsAtomic(t *testing.T) {
	t.Parallel()
	repo := newSandbox(t).repo("repo")
	version := func(n int) string { return strings.Repeat(fmt.Sprintln("version", n%2), 20_000) }
	current := must(WriteFile(repo, "big.txt", version(0), nil))(t).Hash
	hashes := map[string]bool{hash([]byte(version(0))): true, hash([]byte(version(1))): true}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for n := 1; n <= 50; n++ {
			saved, err := WriteFile(repo, "big.txt", version(n), &current)
			if err != nil {
				t.Error(err)
				return
			}
			current = saved.Hash
		}
	}()
	for writing := true; writing; {
		select {
		case <-done:
			writing = false
		default:
		}
		isTrue(t, hashes[must(ReadFile(repo, "big.txt", mib))(t).Hash], "a file half written")
	}
}

func TestWrittenContentWithANULIsBinary(t *testing.T) {
	t.Parallel()
	repo := newSandbox(t).repo("repo")
	written := must(WriteFile(repo, "a.bin", "a\x00b", nil))(t)
	isTrue(t, written.Binary && written.Text == nil, written)
	equal(t, written, must(ReadFile(repo, "a.bin", mib))(t))
}

func TestWriteThatCannotEndLeavesNoTemporaryFile(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	s.dir("taken")
	fails[*IOError](t, replace(resolved{s.root, s.path("taken"), "taken"}, "taken", []byte("x"), nil))
	equal(t, namesIn(t, s.root), "taken")
}

func TestFileInTheWayOfAParentFolderIsNamedAsTheSystemDoes(t *testing.T) {
	t.Parallel()
	repo := newSandbox(t).repo("repo")
	for path, why := range map[string]error{"README.md/x.txt": syscall.EEXIST, "README.md/deep/x.txt": syscall.ENOTDIR} {
		err := fails[*IOError](t, second(WriteFile(repo, path, "x", nil)), path)
		isTrue(t, errors.Is(err, why), path, err)
	}
	equal(t, read(t, repo, "README.md"), "# readme\n")
}
