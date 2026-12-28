package git

import (
	"slices"
	"strings"
	"testing"

	"calin/internal/proto"
)

const (
	mib = 1024 * 1024

	// helloHash is the SHA-256 of `hello\n`.
	helloHash = "5891b5b522d5df086d0ff0b110fbd9d21bb4fc7163af34d08286a2e846f6be03"
)

func list(t *testing.T, dir, path string) []proto.TreeEntry {
	t.Helper()
	return must(ListDir(t.Context(), dir, path))(t)
}

func entryNames(entries []proto.TreeEntry) []string {
	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name)
	}
	return names
}

func entryNamed(t *testing.T, entries []proto.TreeEntry, name string) proto.TreeEntry {
	t.Helper()
	at := slices.IndexFunc(entries, func(e proto.TreeEntry) bool { return e.Name == name })
	if at < 0 {
		t.Fatalf("no entry named %q in %q", name, entryNames(entries))
	}
	return entries[at]
}

func TestListsDirectoriesFirstThenFilesIgnoringCase(t *testing.T) {
	t.Parallel()
	repo := newSandbox(t).repo("repo")
	write(t, repo, ".gitignore", "*.log\nbuild/\n")
	write(t, repo, "Beta.txt", "12345")
	write(t, repo, "debug.log", "log\n")
	for _, empty := range []string{"Zeta/z.txt", "alpha/a.txt", "build/out.o", "apple.txt", "naïve file.txt"} {
		write(t, repo, empty, "")
	}
	symlink(t, "Beta.txt", repo, "cherry-link")
	symlink(t, "alpha", repo, "alpha-link")
	commitAll(t, repo, "files")

	root := list(t, repo, "")
	equal(t, entryNames(root), []string{
		"alpha", "build", "Zeta", ".gitignore", "alpha-link", "apple.txt", "Beta.txt", "cherry-link",
		"debug.log", "naïve file.txt", "README.md",
	})
	equal(t, entryNamed(t, root, "Beta.txt"),
		proto.TreeEntry{Name: "Beta.txt", Path: "Beta.txt", Kind: proto.EntryKindFile, Size: new(uint64(5))})
	equal(t, entryNamed(t, root, "alpha"), proto.TreeEntry{Name: "alpha", Path: "alpha", Kind: proto.EntryKindDir})
	// Links are not followed, whether they point to a file or a directory.
	for _, link := range []string{"cherry-link", "alpha-link"} {
		equal(t, entryNamed(t, root, link), proto.TreeEntry{Name: link, Path: link, Kind: proto.EntryKindSymlink})
	}
	for _, entry := range root {
		equal(t, entry.Ignored, entry.Name == "build" || entry.Name == "debug.log", entry.Name)
	}
	// The same listing whichever way the root is spelled.
	equal(t, list(t, repo, "."), root)
}

func TestListsANestedDirectoryWithPathsFromTheRoot(t *testing.T) {
	t.Parallel()
	repo := newSandbox(t).repo("repo")
	write(t, repo, "src/deep/mod.rs", "mod x;\n")
	write(t, repo, "src/deep/.gitignore", "*.tmp\n")
	// In the last one, a repository an agent cloned inside: its `.git` is hidden as well.
	for _, empty := range []string{"x.rs", "scratch.tmp", "inner/leaf.txt", ".git/config"} {
		write(t, repo, "src/deep/"+empty, "")
	}

	listing := list(t, repo, "src/deep")
	equal(t, entryNames(listing), []string{"inner", ".gitignore", "mod.rs", "scratch.tmp", "x.rs"})
	equal(t, entryNamed(t, listing, "mod.rs").Path, "src/deep/mod.rs")
	equal(t, entryNamed(t, listing, "inner").Path, "src/deep/inner")
	equal(t, entryNamed(t, listing, "mod.rs").Size, new(uint64(7)))
	isTrue(t, entryNamed(t, listing, "scratch.tmp").Ignored)
	isTrue(t, !entryNamed(t, listing, "x.rs").Ignored)
	equal(t, list(t, repo, "src//deep/./"), listing)

	equal(t, entryNames(list(t, repo, "")), []string{"src", "README.md"})
	equal(t, len(list(t, repo, "src/deep/inner")), 1)
}

func TestEverythingBelowAnIgnoredDirectoryIsIgnored(t *testing.T) {
	t.Parallel()
	repo := newSandbox(t).repo("repo")
	write(t, repo, ".gitignore", "node_modules/\n")
	write(t, repo, "node_modules/pkg/index.js", "")
	write(t, repo, "node_modules/.bin/tool", "")
	listing := list(t, repo, "node_modules")
	equal(t, entryNames(listing), []string{".bin", "pkg"})
	isTrue(t, listing[0].Ignored && listing[1].Ignored)
	equal(t, len(list(t, repo, "node_modules/pkg")), 1)
}

func TestListsThroughASymlinkThatStaysInside(t *testing.T) {
	t.Parallel()
	repo := newSandbox(t).repo("repo")
	write(t, repo, ".gitignore", "*.log\n")
	write(t, repo, "real/a.txt", "")
	write(t, repo, "real/b.log", "")
	symlink(t, "real", repo, "alias")

	listing := list(t, repo, "alias")
	equal(t, entryNames(listing), []string{"a.txt", "b.log"})
	// Paths keep the name that was asked for.
	equal(t, entryNamed(t, listing, "a.txt").Path, "alias/a.txt")
	isTrue(t, entryNamed(t, listing, "b.log").Ignored)
	isTrue(t, !entryNamed(t, listing, "a.txt").Ignored)
}

func TestOddNamesAreListedAndCheckedLikeAnyOther(t *testing.T) {
	t.Parallel()
	repo := newSandbox(t).repo("repo")
	write(t, repo, ".gitignore", "*.log\n")
	odd := []string{
		":magic.log", ":!excluded.log", ":(top)README.md", "-option.log", "*.txt", "new\nline.log",
		"with space.txt", "tab\there.txt", "日本語.log",
	}
	// At the root and one level down: git reads a leading `:` as pathspec magic, which only the
	// first component of a path can trigger.
	for _, dir := range []string{"", "odd/"} {
		for _, name := range odd {
			write(t, repo, dir+name, "x")
		}
		listing := list(t, repo, dir)
		for _, name := range odd {
			entry := entryNamed(t, listing, name)
			equal(t, entry.Ignored, strings.HasSuffix(name, ".log"), dir, name)
			equal(t, entry.Path, dir+name)
			equal(t, must(ReadFile(repo, entry.Path, mib))(t).Text, new("x"))
		}
	}
}

func TestSubmoduleIsListedWithoutIgnoreInformation(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	repo := s.repo("repo")
	git(t, repo, "-c", "protocol.file.allow=always", "submodule", "--quiet", "add", s.repo("other"), "sub")
	write(t, repo, ".gitignore", "*.log\n")
	write(t, repo, "sub/debug.log", "")

	equal(t, entryNames(list(t, repo, "")), []string{"sub", ".gitignore", ".gitmodules", "README.md"})
	// Git refuses to answer for paths inside a submodule; the listing still works.
	inside := list(t, repo, "sub")
	equal(t, entryNames(inside), []string{"debug.log", "README.md"})
	isTrue(t, !inside[0].Ignored && !inside[1].Ignored)
}

func TestListingErrors(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	repo, outside := s.repo("repo"), s.dir("outside")
	symlink(t, outside, repo, "out")
	mkdir(t, repo+"/empty")

	for _, path := range []string{"missing", "missing/deeper"} {
		fails[*NotFoundError](t, second(ListDir(t.Context(), repo, path)), path)
	}
	for _, path := range []string{"README.md", "..", "../outside", ".git", ".git/refs", "out", "/"} {
		fails[*InvalidPathError](t, second(ListDir(t.Context(), repo, path)), path)
	}
	equal(t, len(list(t, repo, "empty")), 0)
	// Not a repository: there is no ignore information to give.
	equal(t, len(list(t, outside, "")), 0)
	write(t, outside, "file.txt", "")
	fails[*NotARepositoryError](t, second(ListDir(t.Context(), outside, "")))
}

func TestReadsTextWithSizeAndHash(t *testing.T) {
	t.Parallel()
	repo := newSandbox(t).repo("repo")
	write(t, repo, "src/hello.txt", "hello\n")
	hello := proto.FileContent{Path: "src/hello.txt", Text: new("hello\n"), Size: 6, Hash: helloHash}
	equal(t, must(ReadFile(repo, "src/hello.txt", mib))(t), hello)
	equal(t, must(ReadFile(repo, "./src//hello.txt", mib))(t), hello)

	write(t, repo, "empty.txt", "")
	equal(t, must(ReadFile(repo, "empty.txt", mib))(t), proto.FileContent{
		Path: "empty.txt", Text: new(""),
		Hash: "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855",
	})
	write(t, repo, "unicode.txt", "héllo wörld ✓\n")
	equal(t, must(ReadFile(repo, "unicode.txt", mib))(t).Text, new("héllo wörld ✓\n"))
}

func TestBinaryAndLargeFilesHaveNoTextButAHash(t *testing.T) {
	t.Parallel()
	repo := newSandbox(t).repo("repo")
	write(t, repo, "nul.bin", "a\x00b")
	write(t, repo, "latin1.txt", "caf\xe9")
	for _, path := range []string{"nul.bin", "latin1.txt"} {
		content := must(ReadFile(repo, path, mib))(t)
		isTrue(t, content.Binary && !content.TooLarge && content.Text == nil && len(content.Hash) == 64, content)
	}
	equal(t, must(ReadFile(repo, "nul.bin", mib))(t).Size, 3)

	// Bigger than one read buffer, to cover hashing across chunks.
	big := strings.Repeat("0123456789abcdef", 10_000)
	write(t, repo, "big.txt", big)
	whole := must(ReadFile(repo, "big.txt", mib))(t)
	equal(t, whole.Text, &big)
	equal(t, must(ReadFile(repo, "big.txt", 1000))(t),
		proto.FileContent{Path: "big.txt", TooLarge: true, Size: 160_000, Hash: whole.Hash})
	// Exactly at the limit still fits.
	isTrue(t, must(ReadFile(repo, "big.txt", 160_000))(t).Text != nil)
	isTrue(t, must(ReadFile(repo, "big.txt", 159_999))(t).TooLarge)
}

func TestReadErrors(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	repo, outside := s.repo("repo"), s.dir("outside")
	write(t, outside, "secret.txt", "secret\n")
	symlink(t, outside+"/secret.txt", repo, "leak")
	symlink(t, outside, repo, "out")
	symlink(t, "README.md", repo, "inside-link")
	mkdir(t, repo+"/dir")

	for _, path := range []string{"missing.txt", "missing/deeper.txt", "README.md/below"} {
		fails[*NotFoundError](t, second(ReadFile(repo, path, mib)), path)
	}
	for _, path := range []string{
		"dir", "", "../outside/secret.txt", "/etc/hostname", ".git/config", ".git/HEAD", "dir/.git/x",
		"leak", "out/secret.txt",
	} {
		fails[*InvalidPathError](t, second(ReadFile(repo, path, mib)), path)
	}
	// A link that stays inside reads as the file it points to.
	linked := must(ReadFile(repo, "inside-link", mib))(t)
	equal(t, linked.Text, new("# readme\n"))
	equal(t, linked.Path, "inside-link")
}
