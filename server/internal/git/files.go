package git

import (
	"cmp"
	"context"
	"errors"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"calin/internal/proto"
	"calin/internal/text"
)

// ListDir is one level of the directory path inside the work directory dir.
//
// path is relative to dir; empty lists the root. Directories come first, then everything else,
// each group sorted by name without regard to case. `.git` is never listed. Links are reported as
// such and not followed. Ignored is what `git check-ignore` says, asked once for the whole
// listing; where git cannot say (inside a submodule), nothing is marked.
//
// A [NotFoundError] when the directory does not exist, an [InvalidPathError] when path is not a
// directory.
func ListDir(ctx context.Context, dir, path string) ([]proto.TreeEntry, error) {
	at, err := resolve(dir, path)
	if err != nil {
		return nil, err
	}
	folder, err := at.folder()
	if errors.Is(err, syscall.ENOTDIR) {
		return nil, &InvalidPathError{path, "is not a directory"}
	}
	if err != nil {
		return nil, useError(path, at, err)
	}
	defer folder.Close()
	opened, err := folder.Open(".")
	if err != nil {
		return nil, useError(path, at, err)
	}
	defer opened.Close()
	listed, err := opened.ReadDir(-1)
	if err != nil {
		return nil, useError(path, at, err)
	}

	// Git refuses to look beyond a link, so it is asked about the real location, which differs
	// from at.rel when that goes through one.
	real, _ := below(at.root, at.abs)
	entries, queries := []proto.TreeEntry{}, []string{}
	for _, one := range listed {
		name := text.Lossy([]byte(one.Name()))
		if isDotGit(name) {
			continue
		}
		entry := proto.TreeEntry{Name: name, Path: name, Kind: proto.EntryKindFile}
		if at.rel != "" {
			entry.Path = at.rel + "/" + name
		}
		switch {
		case one.Type() == fs.ModeSymlink:
			entry.Kind = proto.EntryKindSymlink
		case one.IsDir():
			entry.Kind = proto.EntryKindDir
		default:
			// Gone already when an agent deletes it under us; then there is no size.
			if info, err := folder.Lstat(one.Name()); err == nil {
				entry.Size = new(uint64(info.Size()))
			}
		}
		entries = append(entries, entry)
		// The `./` keeps a name that starts with `:` from being read as pathspec magic.
		queries = append(queries, "./"+strings.Join(append(slices.Clone(real), name), "/"))
	}

	ignored, err := ignoredPaths(ctx, at.root, queries)
	if err != nil {
		return nil, err
	}
	for i, query := range queries {
		entries[i].Ignored = ignored[query]
	}
	slices.SortFunc(entries, func(a, b proto.TreeEntry) int {
		return cmp.Or(
			order(a.Kind != proto.EntryKindDir, b.Kind != proto.EntryKindDir),
			strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)),
			strings.Compare(a.Name, b.Name),
		)
	})
	return entries, nil
}

// order puts false before true.
func order(a, b bool) int {
	switch {
	case a == b:
		return 0
	case b:
		return -1
	}
	return 1
}

// ignoredPaths tells which of paths (relative to root) git ignores, in one process. The answer
// repeats each ignored path exactly as it was asked.
func ignoredPaths(ctx context.Context, root string, paths []string) (map[string]bool, error) {
	if len(paths) == 0 {
		return nil, nil
	}
	input := []byte(strings.Join(paths, "\x00") + "\x00")
	done, err := readGit(root, "check-ignore", "-z", "--stdin").stdin(input).exec(ctx)
	if err != nil {
		return nil, err
	}
	switch code, exited := done.status.Code(); {
	case exited && code == 0:
	case exited && code == 1:
		return nil, nil
	case strings.Contains(done.stderr, "is in submodule"):
		// Git will not answer for paths inside a submodule. The listing is still worth showing,
		// with nothing marked.
		return nil, nil
	default:
		return nil, done.failure()
	}
	ignored := map[string]bool{}
	for path := range fields(done.stdout) {
		ignored[text.Lossy(path)] = true
	}
	return ignored, nil
}

// ReadFile reads the file path inside the work directory dir.
//
// Hash (lowercase hex SHA-256 of the raw bytes) and Size are always set. Text is absent when the
// file is larger than limit (TooLarge) or is not text (Binary: a NUL byte or invalid UTF-8). A
// link that stays inside dir is followed.
//
// A [NotFoundError] when there is no such file, an [InvalidPathError] when path is unsafe or
// names something that is not a regular file.
func ReadFile(dir, path string, limit uint64) (proto.FileContent, error) {
	at, err := resolve(dir, path)
	if err != nil {
		return proto.FileContent{}, err
	}
	info, err := lstat(at.abs)
	if err != nil {
		return proto.FileContent{}, err
	}
	if info == nil {
		return proto.FileContent{}, &NotFoundError{at.abs}
	}
	if err := requireFile(path, info); err != nil {
		return proto.FileContent{}, err
	}
	read, err := at.read(path, limit)
	if err != nil {
		return proto.FileContent{}, err
	}
	content := proto.FileContent{Path: at.rel, TooLarge: !read.fits, Size: read.size, Hash: read.hash}
	if read.fits {
		if said, ok := decode(read.content); ok {
			content.Text = &said
		} else {
			content.Binary = true
		}
	}
	return content, nil
}

func (at resolved) read(path string, limit uint64) (hashed, error) {
	file, err := at.open()
	if errors.Is(err, errNotRegular) {
		return hashed{}, &InvalidPathError{path, err.Error()}
	}
	if err != nil {
		return hashed{}, useError(path, at, err)
	}
	defer file.Close()
	read, err := readHashed(file, limit)
	if err != nil {
		return hashed{}, fsError(at.abs, err)
	}
	return read, nil
}

// requireFile refuses what is not a regular file: opening a pipe or a device could block for ever.
func requireFile(path string, info fs.FileInfo) error {
	switch {
	case info.IsDir():
		return &InvalidPathError{path, "is a directory"}
	case !info.Mode().IsRegular():
		return &InvalidPathError{path, errNotRegular.Error()}
	}
	return nil
}

// joinFrom is path seen from dir: itself when it is absolute.
func joinFrom(dir, path string) string {
	if filepath.IsAbs(path) {
		return path
	}
	return filepath.Join(dir, path)
}
