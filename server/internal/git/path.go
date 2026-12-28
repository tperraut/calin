package git

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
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

// resolved is a path that passed the checks of [ResolvePath].
type resolved struct {
	// root is canonical.
	root string

	// abs is inside root.
	abs string

	// rel is the request, cleaned: "" for the root.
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

// resolveNoFollow is resolve, but the last component is left as it is: when it is a link, abs
// names the link. Its parent went through the full check.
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

// clean applies the lexical rules: it splits rel into its segments or refuses it.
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

// cleanRel is [clean] as one path.
func cleanRel(rel string) (string, error) {
	parts, err := clean(rel)
	return strings.Join(parts, "/"), err
}

// isDotGit ignores case because the filesystems of macOS and Windows do.
func isDotGit(name string) bool { return strings.EqualFold(name, ".git") }

// contain applies the filesystem rules: it resolves the deepest existing prefix of parts under
// the canonical root and checks where it really is.
func contain(root string, parts []string, rel string) (string, error) {
	for existing := len(parts); existing >= 0; existing-- {
		candidate := join(root, parts[:existing])
		// Not there yet (or below a plain file): try one level up.
		info, err := lstat(candidate)
		if err != nil {
			return "", err
		}
		if info == nil {
			continue
		}
		// The entry exists, so a failure here is a dangling or looping link. Its target is
		// unknown, so it cannot be trusted.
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
	// Only reached when the root vanished after it was canonicalized.
	return "", &NotFoundError{root}
}

func join(dir string, parts []string) string {
	return filepath.Join(append([]string{dir}, parts...)...)
}

// below gives the components that lead from dir to path, both clean and absolute.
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

// lstat is what is at path, a final link not followed. Nil when nothing is there, or when a
// parent is a plain file.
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

// canonicalize is path, which must exist, absolute and without links.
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
	real, err := filepath.EvalSymlinks(path)
	if _, known := text.Errno(err); err != nil && !known {
		// filepath says "too many links" in words of its own.
		return "", syscall.ELOOP
	}
	return real, err
}

// absolutize is an absolute path with its existing part canonicalized, for comparing locations
// that may not exist yet. As in Rust, a path that exists ends with a slash, which git's command
// lines and the errors show; [samePath] ignores it.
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

func samePath(a, b string) bool { return filepath.Clean(a) == filepath.Clean(b) }
