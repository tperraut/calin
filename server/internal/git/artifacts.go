package git

import (
	"cmp"
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"calin/internal/proto"
)

// skippedFolders hold what a build, an install or a test run made.
var skippedFolders = []string{
	".worktrees",
	"node_modules",
	"target",
	"dist",
	"build",
	"vendor",
	".venv",
	"venv",
	"__pycache__",
	".cache",
	"coverage",
	"htmlcov",
	"lcov-report",
	".nyc_output",
	".pytest_cache",
	"test-results",
	"test-reports",
	"playwright-report",
	"blob-report",
	"allure-results",
	"allure-report",
	"__snapshots__",
	"__image_snapshots__",
}

func isSkipped(folder, name string) bool {
	if isDotGit(name) || slices.Contains(skippedFolders, name) || strings.HasSuffix(name, "-snapshots") {
		return true
	}
	switch folder[strings.LastIndexByte(folder, '/')+1:] {
	case "e2e", "cypress", "tests", "test":
		return name == "screenshots" || name == "shots"
	}
	return false
}

const (
	// archifyFolder is where the archify skill writes its pages by default, one folder per request.
	archifyFolder = ".archify"

	// maxPerGroup is how many files for the user are listed at most, and as many other files.
	maxPerGroup = 200

	// maxVisited is how many directory entries, files and folders alike, the walk looks at in each
	// folder that can hold files for the user, and as many in all the rest, so a huge tree cannot
	// make one listing run for long.
	maxVisited = 50_000
)

// FoundArtifact is one artifact found in a work directory.
type FoundArtifact struct {
	// Path is relative to the directory, with `/` separators.
	Path string
	Kind proto.ArtifactKind
	Size uint64

	// Modified is in Unix milliseconds.
	Modified int64

	// ForUser is true for a file meant for the user to open, not an agent's working file.
	ForUser bool
}

// KeepMostRecent sorts files newest first, then by path, and keeps the 200 most recent of each
// group. key answers whether a file is for the user, when it was modified and its path.
func KeepMostRecent[T any](files []T, key func(T) (forUser bool, modified int64, path string)) []T {
	slices.SortStableFunc(files, func(a, b T) int {
		_, modifiedA, pathA := key(a)
		_, modifiedB, pathB := key(b)
		return cmp.Or(cmp.Compare(modifiedB, modifiedA), cmp.Compare(pathA, pathB))
	})
	seen := map[bool]int{}
	return slices.DeleteFunc(files, func(file T) bool {
		forUser, _, _ := key(file)
		seen[forUser]++
		return seen[forUser] > maxPerGroup
	})
}

// FindArtifacts lists untracked artifacts modified since since (Unix milliseconds), newest first
// (design spec, "Artifacts"). They are found by looking at the files, never by what the agent said
// it wrote.
//
// dir is a worktree root or a session work folder; userFolder is the folder directly in it, if
// any, whose own files are for the user. Ignored files count outside skipped build, dependency and
// test output directories. The walk skips links and nested repositories, and limits each group as
// [KeepMostRecent] does.
func FindArtifacts(ctx context.Context, dir string, userFolder *string, since int64) ([]FoundArtifact, error) {
	return findArtifacts(ctx, dir, userFolder, since, maxVisited)
}

type artifactWalk struct {
	root       *os.Root
	tracked    map[string]bool
	userFolder *string
	since      int64
	maxVisited int

	// first are the folders that can hold files for the user, each walked on its own.
	first []string
	found []FoundArtifact
}

func findArtifacts(ctx context.Context, dir string, userFolder *string, since int64, visits int) ([]FoundArtifact, error) {
	dir, err := workDir(dir)
	if err != nil {
		return nil, err
	}
	tracked, err := trackedPaths(ctx, dir)
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, fsError(dir, err)
	}
	defer root.Close()
	w := artifactWalk{root: root, tracked: tracked, userFolder: userFolder, since: since, maxVisited: visits}
	folders := []string{archifyFolder}
	if userFolder != nil {
		folders = []string{*userFolder, archifyFolder}
	}
	for _, folder := range folders {
		info, err := lstat(filepath.Join(dir, folder))
		if err != nil {
			return nil, err
		}
		if info != nil && info.IsDir() {
			w.first = append(w.first, folder)
		}
	}
	var later []string
	for _, start := range w.first {
		later = append(later, w.walk([]string{start}, start)...)
	}
	w.walk(append(later, ""), "")
	return KeepMostRecent(w.found, func(one FoundArtifact) (bool, int64, string) {
		return one.ForUser, one.Modified, one.Path
	}), nil
}

// walk looks through folders, last one first, until the visits run out. A walk from a folder for
// the user, start, gives back the folders it leaves for the last walk.
func (w *artifactWalk) walk(folders []string, start string) (later []string) {
	visited := 0
	for len(folders) > 0 {
		last := len(folders) - 1
		folder := folders[last]
		folders = folders[:last]
		inner, more := w.look(folder, &visited)
		if start == "" || folder == archifyFolder {
			folders = append(folders, inner...)
		} else {
			later = append(later, inner...)
		}
		if !more {
			break
		}
	}
	return later
}

// look takes the artifacts directly in folder and gives the folders in it to walk; more is false
// once the visits ran out.
func (w *artifactWalk) look(folder string, visited *int) (inner []string, more bool) {
	open, ok := w.open(folder)
	if !ok {
		return nil, true
	}
	defer open.Close()
	for entry := range entries(open) {
		if *visited++; *visited > w.maxVisited {
			return inner, false
		}
		name := entry.Name()
		if !utf8.ValidString(name) {
			continue
		}
		path := strings.TrimPrefix(folder+"/"+name, "/")
		if entry.IsDir() {
			if !isSkipped(folder, name) && !slices.Contains(w.first, path) {
				inner = append(inner, path)
			}
		} else if entry.Type().IsRegular() {
			w.take(entry, path)
		}
	}
	return inner, true
}

// open is false for a folder that cannot be read, and for a nested repository.
func (w *artifactWalk) open(folder string) (*os.File, bool) {
	if folder == "" {
		folder = "."
	} else if _, err := w.root.Lstat(folder + "/.git"); err == nil {
		return nil, false
	}
	open, err := w.root.OpenFile(folder, openFolder, 0)
	return open, err == nil
}

func (w *artifactWalk) take(entry fs.DirEntry, path string) {
	kind, known := proto.ArtifactKindOf(path)
	if !known || w.tracked[path] {
		return
	}
	info, err := entry.Info()
	if err != nil {
		return
	}
	modified := max(0, info.ModTime().UnixMilli())
	if modified >= w.since {
		w.found = append(w.found, FoundArtifact{path, kind, uint64(info.Size()), modified, w.isForUser(path)})
	}
}

func (w *artifactWalk) isForUser(path string) bool {
	slash := strings.LastIndexByte(path, '/')
	if slash < 0 {
		return false
	}
	folder, name := path[:slash], path[slash+1:]
	request, inArchify := strings.CutPrefix(folder, archifyFolder+"/")
	page := strings.HasSuffix(name, ".html") && !strings.HasSuffix(name, ".visual-check.html")
	return inArchify && !strings.Contains(request, "/") && page || w.userFolder != nil && *w.userFolder == folder
}

func trackedPaths(ctx context.Context, dir string) (map[string]bool, error) {
	tracked := map[string]bool{}
	if info, err := lstat(filepath.Join(dir, ".git")); err != nil || info == nil {
		return tracked, err
	}
	listing, err := readGit(dir, "ls-files", "-z", "--").run(ctx)
	for path := range fields(listing) {
		tracked[string(path)] = true
	}
	return tracked, err
}

// ReadArtifact is the bytes of the artifact path inside the work directory dir.
//
// path goes through the checks of [ResolvePath]. The file itself must not be a link at all,
// whatever it points at: a link named `x.html` to `.env` would otherwise pass the kind check on
// its name. Only a regular file of an artifact kind is read, so the route that serves it cannot be
// used to fetch any other file of the checkout.
//
// An [InvalidPathError] for an unsafe path, a link, another kind of file or a file larger than
// limit bytes; a [NotFoundError] when there is no such file.
func ReadArtifact(dir, path string, limit uint64) ([]byte, error) {
	at, err := resolveNoFollow(dir, path)
	if err != nil {
		return nil, err
	}
	if _, known := proto.ArtifactKindOf(at.rel); !known {
		return nil, &InvalidPathError{path, "is not an artifact"}
	}
	info, err := lstat(at.abs)
	switch {
	case err != nil:
		return nil, err
	case info == nil:
		return nil, &NotFoundError{at.abs}
	case isLink(info):
		return nil, &InvalidPathError{path, "is a symlink"}
	case !info.Mode().IsRegular():
		return nil, &InvalidPathError{path, "is not a regular file"}
	}
	file, err := at.open()
	if err != nil {
		return nil, useError(path, at, err)
	}
	defer file.Close()
	content, fits, err := readCapped(file, limit)
	if err != nil {
		return nil, fsError(at.abs, err)
	}
	if !fits {
		return nil, &InvalidPathError{path, "is too large to show"}
	}
	return content, nil
}
