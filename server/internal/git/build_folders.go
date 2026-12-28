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

var buildFolders = []string{
	"target",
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
	".venv",
	"venv",
	"__pycache__",
	".pytest_cache",
	".mypy_cache",
	".ruff_cache",
	".tox",
	".nox",
	".dart_tool",
	"build",
	"Pods",
	"DerivedData",
	".build",
	".gradle",
	".cxx",
	".zig-cache",
	"zig-out",
	".stack-work",
	"dist-newstyle",
	"_build",
}

var buildPaths = []string{
	// Yarn Berry's package cache (ignored, so not a zero-install repo).
	".yarn/cache",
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

const buildWalkLimit = 120 * time.Second

type fileKind int

const (
	kindFolder fileKind = iota
	kindLink
	kindOther
)

type candidate struct {
	rel string

	ignoredFolder bool

	kind fileKind

	inside bool

	cacheTag bool

	secret string

	gitAbove bool

	walked *walked
}

type walked struct {
	survey
	inTime bool
}

type verdict struct {
	kind verdictKind

	reason string

	bytes uint64
}

type verdictKind int

const (
	notBuild verdictKind = iota

	keepIt

	walkIt

	freeIt
)

func looksSecret(name string) bool {
	name = strings.ToLower(name)
	starts := func(start string) bool { return strings.HasPrefix(name, start) }
	ends := func(end string) bool { return strings.HasSuffix(name, end) }
	return slices.ContainsFunc([]string{".env", "credentials", "secrets"}, starts) ||
		slices.ContainsFunc([]string{".pem", ".key", ".p12", ".jks", ".keystore"}, ends)
}

func isBuildFolder(rel string) bool {
	return slices.Contains(buildFolders, rel[strings.LastIndexByte(rel, '/')+1:]) ||
		slices.ContainsFunc(buildPaths, func(path string) bool { return strings.HasSuffix("/"+rel, "/"+path) })
}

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
	if !unchanged(root, rel, found, at) {
		return keep("it changed while it was looked through")
	}
	if err := at.removeAll(); err != nil {
		return keep("it could not be deleted: " + text.OSError(err))
	}
	return end
}

func (at resolved) removeAll() error {
	dir, name, err := at.parent()
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.RemoveAll(name)
}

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

func unchanged(root, rel string, before candidate, at resolved) bool {
	again, now, err := lookAt(root, rel, before.ignoredFolder)
	again.walked = before.walked
	return err == nil && now.abs == at.abs && again.decide().kind == freeIt
}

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
