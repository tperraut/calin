package git

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"calin/internal/text"
)

// ResolvePath turns a path relative to root into an absolute path that is inside root, with every
// link on the way resolved.
//
// rel uses `/`; empty names the root itself. Empty and `.` segments are dropped. The path is
// refused with an [InvalidPathError] when it is absolute or has a `..` segment, when a component
// is named `.git` in any letter case or a link leads into one, and when it goes through a link
// that leads outside root or cannot be resolved.
//
// The path does not have to exist: its deepest existing ancestor is resolved and checked.
//
// This tells how the disk is now. What this package opens or changes itself goes through
// [resolved.parent], which also refuses a folder swapped for a link since.
func ResolvePath(root, rel string) (string, error) {
	at, err := resolve(root, rel)
	return at.abs, err
}

type resolved struct {
	root string

	abs string

	rel string
}

func resolve(root, rel string) (resolved, error) {
	root, parts, err := split(root, rel)
	if err != nil {
		return resolved{}, err
	}
	abs, err := contain(root, parts, rel)
	return resolved{root, abs, strings.Join(parts, "/")}, err
}

func resolveNoFollow(root, rel string) (resolved, error) {
	root, parts, err := split(root, rel)
	if err != nil {
		return resolved{}, err
	}
	if len(parts) == 0 {
		return resolved{}, &InvalidPathError{rel, "names the root, not a file"}
	}
	last := len(parts) - 1
	parent, err := contain(root, parts[:last], rel)
	if err != nil {
		return resolved{}, err
	}
	return resolved{root, filepath.Join(parent, parts[last]), strings.Join(parts, "/")}, nil
}

func split(root, rel string) (string, []string, error) {
	real, err := canonicalize(root)
	if err != nil {
		return "", nil, fsError(root, err)
	}
	parts, err := clean(rel)
	return real, parts, err
}

func clean(rel string) ([]string, error) {
	if strings.ContainsRune(rel, 0) {
		return nil, &InvalidPathError{rel, "contains a NUL byte"}
	}
	if strings.HasPrefix(rel, "/") {
		return nil, &InvalidPathError{rel, "is absolute"}
	}
	var parts []string
	for part := range strings.SplitSeq(rel, "/") {
		switch {
		case part == "" || part == ".":
		case part == "..":
			return nil, &InvalidPathError{rel, "contains a `..` segment"}
		case isDotGit(part):
			return nil, &InvalidPathError{rel, "`.git` is off limits"}
		default:
			parts = append(parts, part)
		}
	}
	return parts, nil
}

func cleanRel(rel string) (string, error) {
	parts, err := clean(rel)
	return strings.Join(parts, "/"), err
}

// isDotGit ignores case because the filesystems of macOS and Windows do.
func isDotGit(name string) bool { return sameName(name, ".git") }

func contain(root string, parts []string, rel string) (string, error) {
	for existing := len(parts); existing >= 0; existing-- {
		candidate := join(root, parts[:existing])
		info, err := lstat(candidate)
		if err != nil {
			return "", err
		}
		if info == nil {
			continue
		}
		real, err := canonicalize(candidate)
		if err != nil {
			return "", &InvalidPathError{rel, "goes through a symlink that does not resolve"}
		}
		inside, ok := below(root, real)
		if !ok {
			return "", &InvalidPathError{rel, "leads outside the root through a symlink"}
		}
		for _, name := range inside {
			if isDotGit(name) {
				return "", &InvalidPathError{rel, "leads into `.git` through a symlink"}
			}
		}
		return join(real, parts[existing:]), nil
	}
	return "", &NotFoundError{root}
}

func join(dir string, parts []string) string {
	return filepath.Join(append([]string{dir}, parts...)...)
}

func below(dir, path string) ([]string, bool) {
	if path == dir {
		return nil, true
	}
	rest, ok := strings.CutPrefix(path, strings.TrimSuffix(dir, "/")+"/")
	if !ok {
		return nil, false
	}
	return strings.Split(rest, "/"), true
}

func lstat(path string) (fs.FileInfo, error) {
	info, err := os.Lstat(path)
	switch {
	case err == nil:
		return info, nil
	case errors.Is(err, fs.ErrNotExist), errors.Is(err, syscall.ENOTDIR):
		return nil, nil
	}
	return nil, fsError(path, err)
}

func isLink(info fs.FileInfo) bool { return info.Mode().Type() == fs.ModeSymlink }

func canonicalize(path string) (string, error) {
	if path == "" {
		return "", syscall.ENOENT
	}
	if !filepath.IsAbs(path) {
		here, err := os.Getwd()
		if err != nil {
			return "", err
		}
		// Not filepath.Join: `link/..` means the parent of the link's target.
		path = here + "/" + path
	}
	// filepath follows up to 255 links, the system fewer: past its limit, Rust's canonicalize fails.
	if _, err := os.Stat(path); err != nil {
		return "", err
	}
	real, err := filepath.EvalSymlinks(path)
	if _, known := text.Errno(err); err != nil && !known {
		// filepath says "too many links" in words of its own.
		return "", syscall.ELOOP
	}
	return real, err
}

func absolutize(path string) (string, error) {
	if !filepath.IsAbs(path) {
		return "", &InvalidPathError{path, "must be absolute"}
	}
	parts := strings.FieldsFunc(path, func(r rune) bool { return r == '/' })
	var kept []string
	for _, part := range parts {
		switch part {
		case ".":
		case "..":
			return "", &InvalidPathError{path, "contains a `..` segment"}
		default:
			kept = append(kept, part)
		}
	}
	for existing := len(kept); existing >= 0; existing-- {
		real, err := canonicalize(join("/", kept[:existing]))
		if err != nil {
			continue
		}
		if existing == len(kept) {
			return strings.TrimSuffix(real, "/") + "/", nil
		}
		return join(real, kept[existing:]), nil
	}
	return path, nil
}

func samePath(a, b string) bool { return slices.Equal(components(a), components(b)) }

// components are the names a path is made of, as Rust's Path compares them: `..` stays, for what
// it leads to depends on the links before it.
func components(path string) []string {
	var parts []string
	if strings.HasPrefix(path, "/") {
		parts = append(parts, "/")
	}
	for i, part := range strings.Split(path, "/") {
		if part != "" && (part != "." || i == 0) {
			parts = append(parts, part)
		}
	}
	return parts
}

// joinFrom is path seen from dir. It does not clean the path, as [filepath.Join] does: `link/..`
// is the parent of the link's target.
func joinFrom(dir, path string) string {
	if dir == "" || filepath.IsAbs(path) {
		return path
	}
	return strings.TrimSuffix(dir, "/") + "/" + path
}
