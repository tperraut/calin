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
	if !filepath.IsAbs(path) {
		here, err := os.Getwd()
		if err != nil {
			return "", err
		}
		// Joining would collapse link/.. before resolving the link.
		path = here + "/" + path
	}
	// Stat enforces the OS link limit. EvalSymlinks alone follows up to 255.
	if _, err := os.Stat(path); err != nil {
		return "", err
	}
	real, err := filepath.EvalSymlinks(path)
	if _, known := text.Errno(err); err != nil && !known {
		return "", syscall.ELOOP
	}
	return real, err
}
