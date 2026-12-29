package files

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"calin/internal/text"
)

func Canonicalize(path string) (string, error) {
	if path == "" {
		return "", syscall.ENOENT
	}
	// Stat enforces the OS link limit on the original path.
	if _, err := os.Stat(path); err != nil {
		return "", err
	}
	if !filepath.IsAbs(path) {
		// os.Getwd may reuse PWD with links the kernel never followed for this lookup.
		here, err := syscall.Getwd()
		if err != nil {
			return "", err
		}
		// Joining would collapse link/.. before resolving the link.
		path = here + "/" + path
	}
	real, err := filepath.EvalSymlinks(path)
	if _, known := text.Errno(err); err != nil && !known {
		return "", syscall.ELOOP
	}
	return real, err
}

// Resolve is Canonicalize for a path that need not exist: its deepest existing ancestor is
// resolved, and the rest follows as it is.
func Resolve(path string) (string, error) {
	if path == "" {
		return "", errors.New("empty path")
	}
	real, err := Canonicalize(path)
	if !errors.Is(err, os.ErrNotExist) {
		return real, err
	}
	if _, e := os.Lstat(path); !errors.Is(e, os.ErrNotExist) {
		return "", err
	}
	parent, base := filepath.Split(strings.TrimRight(path, "/"))
	if base == ".." || base == "." || base == "" {
		return "", err
	}
	if parent == "" {
		parent = "."
	}
	real, err = Resolve(parent)
	if err != nil {
		return "", err
	}
	return filepath.Join(real, base), nil
}

// Within is true for root and for what is under it, by their names alone.
func Within(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	return err == nil && filepath.IsLocal(rel)
}
