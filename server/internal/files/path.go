package files

import (
	"os"
	"path/filepath"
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
