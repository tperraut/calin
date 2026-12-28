package git

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"calin/internal/text"
)

// buildFolders are names of the folders that hold only what a build or an install makes again.
var buildFolders = []string{
	// Rust (Cargo, Tauri).
	"target",
	// JavaScript and TypeScript: dependencies, bundler and framework outputs, test coverage.
	"node_modules",
	".pnpm-store",
	"dist",
	".next",
	".nuxt",
	".svelte-kit",
	".turbo",
	".parcel-cache",
	".vite",
	".angular",
	".expo",
	"coverage",
	// Python: environments and tool caches.
	".venv",
	"venv",
	"__pycache__",
	".pytest_cache",
	".mypy_cache",
	".ruff_cache",
	".tox",
	".nox",
	// Dart and Flutter; `build` is also the output of Gradle and Create React App.
	".dart_tool",
	"build",
	// Swift, iOS and macOS: CocoaPods, Xcode, SwiftPM.
	"Pods",
	"DerivedData",
	".build",
	// Kotlin and Android: Gradle and the native build.
	".gradle",
	".cxx",
	// Zig, Haskell (Stack, Cabal), Elixir.
	".zig-cache",
	"zig-out",
	".stack-work",
	"dist-newstyle",
	"_build",
}

// buildPaths are caches whose own name is too generic to list: matched as the end of a path.
var buildPaths = []string{
	// Yarn Berry's package cache (ignored, so not a zero-install repo).
	".yarn/cache",
	// Flutter's generated platform files, `ios/`, `macos/`, `linux/` and `windows/`.
	"Flutter/ephemeral",
	"flutter/ephemeral",
	// Flutter's links to the pub cache for CocoaPods.
	"ios/.symlinks",
}

// BuildFolderNames and BuildFolderPaths are what [FreeBuildFolders] knows as build folders: names,
// and ends of paths.
func BuildFolderNames() []string { return slices.Clone(buildFolders) }
func BuildFolderPaths() []string { return slices.Clone(buildPaths) }

// cacheSignature is the first bytes of a Cache Directory Tagging marker (bford.info/cachedir).
const cacheSignature = "Signature: 8a477f597d28d172789f06886806bc55"

// buildWalkLimit is how long the walk of one folder may take; a larger one is kept.
const buildWalkLimit = 120 * time.Second

// fileKind is what a candidate is on disk, its final link not followed.
type fileKind int

const (
	kindFolder fileKind = iota
	kindLink
	kindOther
)

// candidate is what is known of one path git listed as ignored.
type candidate struct {
	// rel is relative to the worktree's root, without a trailing slash.
	rel string

	// ignoredFolder is true when git listed it as a wholly ignored directory.
	ignoredFolder bool

	kind fileKind

	// inside is true when its real path is the worktree's root followed by rel: no link on the way.
	inside bool

	// cacheTag is true when a `CACHEDIR.TAG` with the standard signature is at its top.
	cacheTag bool

	// secret is a file at its top whose name looks like a secret.
	secret string

	// gitAbove is true when a folder between it and the worktree's root holds a `.git`.
	gitAbove bool

	// walked is the walk of it, once [candidate.decide] asked for one.
	walked *walked
}

type walked struct {
	survey
	inTime bool
}

// verdict is what [candidate.decide] says.
type verdict struct {
	kind verdictKind

	// reason is why a build folder stays.
	reason string

	// bytes is what a folder to free holds.
	bytes uint64
}

type verdictKind int

const (
	// notBuild stays, and is not worth a word.
	notBuild verdictKind = iota

	keepIt

	// walkIt means that everything else holds: walk it, then decide again.
	walkIt

	freeIt
)

// looksSecret is true for a top-level file name that looks like a secret.
func looksSecret(name string) bool {
	name = strings.ToLower(name)
	starts := func(start string) bool { return strings.HasPrefix(name, start) }
	ends := func(end string) bool { return strings.HasSuffix(name, end) }
	return slices.ContainsFunc([]string{".env", "credentials", "secrets"}, starts) ||
		slices.ContainsFunc([]string{".pem", ".key", ".p12", ".jks", ".keystore"}, ends)
}

// isBuildFolder is true when the name or the path is one of the lists.
func isBuildFolder(rel string) bool {
	return slices.Contains(buildFolders, rel[strings.LastIndexByte(rel, '/')+1:]) ||
		slices.ContainsFunc(buildPaths, func(path string) bool { return strings.HasSuffix("/"+rel, "/"+path) })
}

// decide is the whole rule: a folder goes only when every condition holds.
func (c *candidate) decide() verdict {
	keep := func(reason string) verdict { return verdict{kind: keepIt, reason: reason} }
	switch {
	case !c.ignoredFolder || !isBuildFolder(c.rel) && !c.cacheTag:
		return verdict{}
	case c.kind == kindLink:
		return keep("it is a link")
	case c.kind != kindFolder:
		return keep("it is not a folder")
	case !c.inside:
		return keep("its real path is not where git listed it")
	case c.secret != "":
		return keep("it holds " + c.secret + ", which looks like a secret")
	case c.gitAbove:
		return keep("it is inside a nested repository")
	case c.walked == nil:
		return verdict{kind: walkIt}
	case !c.walked.inTime:
		return keep("it could not be looked through in time")
	case c.walked.holdsGit:
		return keep("it holds a git repository")
	}
	return verdict{kind: freeIt, bytes: c.walked.bytes}
}

// FreedFolder is a folder deleted, relative to the worktree's root.
type FreedFolder struct {
	Path  string
	Bytes uint64
}

// KeptFolder is a build folder that stayed, and why.
type KeptFolder struct {
	Path   string
	Reason string
}

// BuildFolders is what [FreeBuildFolders] did.
type BuildFolders struct {
	Freed []FreedFolder
	Kept  []KeptFolder
}

// FreeBuildFolders deletes the build outputs and installed dependencies of the worktree dir once
// its task is archived (workspace spec, section 5, "Freeing build folders"). Git names the
// candidates, and only folders go: never a file, a link, or anything tracked.
//
// A folder that cannot be read or deleted is kept with its reason. An error means that git could
// not list the worktree, or that ctx was done; what was freed until then is told with it.
func FreeBuildFolders(ctx context.Context, dir string) (BuildFolders, error) {
	var done BuildFolders
	root, err := workDir(dir)
	if err != nil {
		return done, err
	}
	listing, err := readGit(root, "ls-files", "--others", "--ignored", "--exclude-standard", "--directory", "-z").run(ctx)
	if err != nil {
		return done, err
	}
	for entry := range fields(listing) {
		if err := ctx.Err(); err != nil {
			return done, &IOError{"freeing the build folders of " + root, err}
		}
		if !utf8.Valid(entry) {
			continue
		}
		rel, ignoredFolder := strings.CutSuffix(string(entry), "/")
		// A file git lists is never a candidate: no need to look at it.
		if !ignoredFolder && !isBuildFolder(rel) {
			continue
		}
		switch end := free(ctx, root, rel, ignoredFolder); end.kind {
		case notBuild:
		case freeIt:
			done.Freed = append(done.Freed, FreedFolder{rel, end.bytes})
		case keepIt, walkIt:
			done.Kept = append(done.Kept, KeptFolder{rel, end.reason})
		}
	}
	return done, nil
}

// free deletes rel when the rule lets it go, and tells what became of it.
func free(ctx context.Context, root, rel string, ignoredFolder bool) verdict {
	keep := func(reason string) verdict { return verdict{kind: keepIt, reason: reason} }
	found, at, err := lookAt(root, rel, ignoredFolder)
	if err != nil {
		return keep(err.Error())
	}
	end := found.decide()
	if end.kind == walkIt {
		size, inTime := surveyWithin(ctx, at.abs, buildWalkLimit)
		found.walked = &walked{size, inTime}
		end = found.decide()
	}
	if end.kind != freeIt {
		return end
	}
	// The walk takes a while: a folder on the way may have become a link since.
	if !unchanged(root, rel, found, at) {
		return keep("it changed while it was looked through")
	}
	if err := at.removeAll(); err != nil {
		return keep("it could not be deleted: " + text.OSError(err))
	}
	return end
}

// removeAll deletes the folder at with all it holds. A link inside is unlinked, never followed.
func (at resolved) removeAll() error {
	dir, name, err := at.parent()
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.RemoveAll(name)
}

// lookAt gives what is known of rel under the canonical root, and where it is; the walk is left
// to [candidate.decide]'s asking.
func lookAt(root, rel string, ignoredFolder bool) (candidate, resolved, error) {
	at, err := resolveNoFollow(root, rel)
	if err != nil {
		return candidate{}, at, err
	}
	info, err := lstat(at.abs)
	if err != nil {
		return candidate{}, at, err
	}
	found := candidate{
		rel:           at.rel,
		ignoredFolder: ignoredFolder,
		kind:          kindOther,
		inside:        at.abs == filepath.Join(at.root, at.rel),
		gitAbove:      gitAbove(at),
	}
	if info != nil && isLink(info) {
		found.kind = kindLink
	} else if info != nil && info.IsDir() {
		found.kind = kindFolder
		err = found.readTop(at.abs)
	}
	return found, at, err
}

func gitAbove(at resolved) bool {
	parts := strings.Split(at.rel, "/")
	for depth := 1; depth < len(parts); depth++ {
		if _, err := os.Lstat(filepath.Join(join(at.root, parts[:depth]), ".git")); err == nil {
			return true
		}
	}
	return false
}

// readTop looks for a cache tag and a secret among the files directly in the folder.
func (c *candidate) readTop(folder string) error {
	open, err := os.OpenFile(folder, openFolder, 0)
	if err != nil {
		return &IOError{folder, err}
	}
	defer open.Close()
	for entry := range entries(open) {
		name := entry.Name()
		if entry.IsDir() || !utf8.ValidString(name) {
			continue
		}
		if name == "CACHEDIR.TAG" {
			c.cacheTag = hasSignature(filepath.Join(folder, name))
		} else if c.secret == "" && looksSecret(name) && !isDotGit(name) {
			c.secret = name
		}
	}
	return nil
}

// unchanged is true when rel looked at again gives the same folder the same verdict.
func unchanged(root, rel string, before candidate, at resolved) bool {
	again, now, err := lookAt(root, rel, before.ignoredFolder)
	again.walked = before.walked
	return err == nil && now.abs == at.abs && again.decide().kind == freeIt
}

// hasSignature is true for a regular file that starts with the Cache Directory Tagging signature;
// a link never counts.
func hasSignature(path string) bool {
	file, err := OpenNoFollow(path)
	if err != nil {
		return false
	}
	defer file.Close()
	if info, err := file.Stat(); err != nil || !info.Mode().IsRegular() {
		return false
	}
	start := make([]byte, len(cacheSignature))
	_, err = io.ReadFull(file, start)
	return err == nil && string(start) == cacheSignature
}
