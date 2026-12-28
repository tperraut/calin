package core

import (
	"os"
	"path/filepath"
)

func CanonicalPath(path string) (string, error) {
	// Stat enforces the OS link limit. EvalSymlinks alone follows up to 255.
	if _, err := os.Stat(path); err != nil {
		return "", err
	}
	if !filepath.IsAbs(path) {
		cwd, err := os.Getwd()
		if err != nil {
			return "", err
		}
		path = cwd + "/" + path
	}
	return filepath.EvalSymlinks(path)
}
