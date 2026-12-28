package git

import (
	"os"
	"slices"
	"testing"
)

// buildFolder passes every rule but the walk.
func buildFolder(rel string) candidate {
	return candidate{rel: rel, ignoredFolder: true, inside: true}
}

func (c candidate) with(change func(*candidate)) candidate {
	c.walked = &walked{survey{bytes: 1}, true}
	change(&c)
	return c
}

func decides(t *testing.T, c candidate, want verdictKind) {
	t.Helper()
	equal(t, c.decide().kind, want, c.rel, c.secret)
}

func TestListedIgnoredFolderIsWalkedThenFreed(t *testing.T) {
	for _, rel := range []string{
		"node_modules", "apps/app/node_modules", "ios/Pods", "android/app/.cxx", "a/target",
	} {
		decides(t, buildFolder(rel), walkIt)
	}
	found := buildFolder("node_modules")
	found.walked = &walked{survey{bytes: 42}, true}
	isTrue(t, found.decide() == verdict{kind: freeIt, bytes: 42}, found.decide())
}

func TestPathEntryMatchesWholeSegmentsAtTheEndOnly(t *testing.T) {
	for _, rel := range []string{".yarn/cache", "web/.yarn/cache", "ios/Flutter/ephemeral", "ios/.symlinks"} {
		decides(t, buildFolder(rel), walkIt)
	}
	for _, rel := range []string{"cache", "x.yarn/cache", "macos/.symlinks", "lib", "keys", "releases"} {
		decides(t, buildFolder(rel), notBuild)
	}
}

func TestUnlistedNameGoesOnlyWithACacheTag(t *testing.T) {
	found := buildFolder("weird-cache-name")
	decides(t, found, notBuild)
	found.cacheTag = true
	decides(t, found, walkIt)
}

func TestWhatGitDidNotListAsAWhollyIgnoredFolderStays(t *testing.T) {
	decides(t, buildFolder("target").with(func(c *candidate) { c.ignoredFolder, c.cacheTag = false, true }), notBuild)
}

func TestLinkAFileOrAFolderReachedThroughALinkStays(t *testing.T) {
	decides(t, buildFolder("node_modules").with(func(c *candidate) { c.kind = kindLink }), keepIt)
	decides(t, buildFolder("build").with(func(c *candidate) { c.kind = kindOther }), keepIt)
	decides(t, buildFolder("target").with(func(c *candidate) { c.inside = false }), keepIt)
}

func TestFolderWithASecretAtItsTopStays(t *testing.T) {
	for _, name := range []string{
		".env", ".env.local", "key.pem", "upload.jks", "release.keystore", "Credentials.json",
		"secrets.yaml", "a.p12", "id.key", ".env.production", "server.KEY",
	} {
		isTrue(t, looksSecret(name), name)
	}
	isTrue(t, !looksSecret("index.js") && !looksSecret("keyboard.js"))
	decides(t, buildFolder("build").with(func(c *candidate) { c.secret = ".env" }), keepIt)
}

func TestFolderInOrHoldingARepositoryStaysAndSoDoesOneTooBigToWalk(t *testing.T) {
	decides(t, buildFolder("target").with(func(c *candidate) { c.walked.holdsGit = true }), keepIt)
	decides(t, buildFolder(".worktrees/x/target").with(func(c *candidate) { c.gitAbove = true }), keepIt)
	decides(t, buildFolder("node_modules").with(func(c *candidate) { c.walked = &walked{} }), keepIt)
}

func tag(t *testing.T, dir, rel string) {
	t.Helper()
	write(t, dir, rel+"/CACHEDIR.TAG", "Signature: 8a477f597d28d172789f06886806bc55\n# made by a build\n")
}

func freedPaths(done BuildFolders) []string {
	var paths []string
	for _, folder := range done.Freed {
		paths = append(paths, folder.Path)
	}
	return sorted(paths)
}

func TestOnlyIgnoredBuildFoldersGoAndEveryFileAndOtherFolderStays(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	repo := s.repo("api")
	write(t, repo, ".gitignore", "/target/\nnode_modules/\n.env\n.worktrees/\n/keys/\nbuild/\n"+
		"/ui/node_modules\n/weird/\n/deps/\n/config/\n.venv\n")
	// A tracked `build/`: some of it ignored, so it is not wholly ignored.
	write(t, repo, "build/keep.txt", "tracked\n")
	git(t, repo, "add", "-f", "build/keep.txt")
	commitAll(t, repo, "ignore")
	write(t, repo, "build/out.o", "x")
	// Freed: a tagged `target/`, a `node_modules/` at two depths, an unlisted tagged folder.
	write(t, repo, "target/debug/app", "0123456789")
	tag(t, repo, "target")
	write(t, repo, "node_modules/left-pad/index.js", "x")
	write(t, repo, "web/node_modules/a.js", "x")
	write(t, repo, "weird/blob", "x")
	tag(t, repo, "weird")
	// Kept: files, a plain untracked folder, unlisted ignored folders, a secret in a `.venv`.
	write(t, repo, ".env", "TOKEN=1\n")
	write(t, repo, "keys/upload.jks", "x")
	write(t, repo, "config/app.json", "{}")
	write(t, repo, "deps/thing.ex", "x")
	write(t, repo, "dist/bundle.js", "untracked, not ignored\n")
	write(t, repo, ".venv/.env", "SECRET=1\n")
	// A link named like a build folder, pointing outside, and one inside a folder that goes.
	outside := s.dir("outside")
	write(t, outside, "precious.txt", "x")
	mkdir(t, repo+"/ui")
	symlink(t, outside, repo, "ui/node_modules")
	symlink(t, outside, repo, "node_modules/linked")
	// A nested worktree of another session: ignored, with its own build folders.
	nested := repo + "/.worktrees/other"
	git(t, repo, "worktree", "add", "-q", "-b", "other", nested)
	write(t, nested, "target/debug/app", "x")
	tag(t, nested, "target")
	write(t, nested, "node_modules/a.js", "x")

	done := must(FreeBuildFolders(t.Context(), repo))(t)

	freed := []string{"node_modules", "target", "web/node_modules", "weird"}
	equal(t, freedPaths(done), freed)
	for _, folder := range done.Freed {
		isTrue(t, folder.Path != "target" || folder.Bytes >= 10, folder)
		isTrue(t, !exists(repo, folder.Path), folder)
	}
	for _, stays := range []string{
		".env", "keys/upload.jks", "config/app.json", "deps/thing.ex", "dist/bundle.js", ".venv/.env",
		"build/keep.txt", "build/out.o", "ui/node_modules", ".worktrees/other/target/debug/app",
		".worktrees/other/node_modules/a.js", "../outside/precious.txt",
	} {
		isTrue(t, exists(repo, stays), stays, "should stay")
	}
	isTrue(t, slices.Contains(done.Kept, KeptFolder{".venv", "it holds .env, which looks like a secret"}), done.Kept)
	// The commit and the index are untouched.
	equal(t, git(t, repo, "status", "--porcelain", "--untracked-files=no"), "")
}

func TestFolderWhoseParentBecameALinkAfterTheWalkIsNotDeleted(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	repo := s.repo("api")
	write(t, repo, "zz/target/CACHEDIR.TAG", "x")
	found, at, err := lookAt(repo, "zz/target", true)
	check(t, err)
	found.walked = &walked{inTime: true}
	isTrue(t, unchanged(repo, "zz/target", found, at))
	// Swapped for a link to a folder elsewhere with the same name inside.
	elsewhere := s.dir("elsewhere")
	write(t, elsewhere, "target/precious.txt", "x")
	check(t, os.Rename(repo+"/zz", repo+"/zz.real"))
	symlink(t, elsewhere, repo, "zz")
	isTrue(t, !unchanged(repo, "zz/target", found, at))
	// Even right before the deletion.
	isTrue(t, at.removeAll() != nil)
	isTrue(t, exists(elsewhere, "target/precious.txt"))
}

func TestFolderHoldingANestedRepositoryStays(t *testing.T) {
	t.Parallel()
	repo := newSandbox(t).repo("api")
	write(t, repo, ".gitignore", "build/\n")
	commitAll(t, repo, "ignore")
	inner := repo + "/build/vendored"
	mkdir(t, inner)
	git(t, inner, "init", "-q")
	write(t, inner, "work.txt", "x")
	equal(t, must(FreeBuildFolders(t.Context(), repo))(t),
		BuildFolders{Kept: []KeptFolder{{"build", "it holds a git repository"}}})
	isTrue(t, exists(inner, "work.txt"))
}

func TestWhollyIgnoredFolderOfTheListsIsFoundWithItsFoldersInside(t *testing.T) {
	t.Parallel()
	repo := newSandbox(t).repo("app")
	write(t, repo, ".gitignore", "ios/Pods/\n.dart_tool/\n")
	commitAll(t, repo, "ignore")
	mkdir(t, repo+"/ios/Pods/Target Support Files")
	write(t, repo, ".dart_tool/package_config.json", "{}")
	equal(t, freedPaths(must(FreeBuildFolders(t.Context(), repo))(t)), []string{".dart_tool", "ios/Pods"})
	isTrue(t, exists(repo, "ios"))
}

func TestFolderThatCannotBeDeletedIsKeptWithTheReason(t *testing.T) {
	t.Parallel()
	repo := newSandbox(t).repo("app")
	write(t, repo, ".gitignore", "target/\n")
	commitAll(t, repo, "ignore")
	write(t, repo, "target/locked/f", "x")
	check(t, os.Chmod(repo+"/target/locked", 0o555))
	t.Cleanup(func() { _ = os.Chmod(repo+"/target/locked", 0o755) })
	equal(t, must(FreeBuildFolders(t.Context(), repo))(t), BuildFolders{Kept: []KeptFolder{
		{"target", "it could not be deleted: Permission denied (os error 13)"},
	}})
	isTrue(t, exists(repo, "target/locked/f"))
}
