package core

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/user"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
)

// Spec docs/specs/2026-12-28-go-server.md, sections 3 and 6: false at the switch.
const refuseRustHome = true

// RefuseRustHome fails when path is the Rust server's data directory, is inside it or contains
// it. It only reads.
func RefuseRustHome(path string) error {
	if !refuseRustHome {
		return nil
	}
	home := userHome()
	if home == "" {
		return ErrNoUserHome
	}
	live := filepath.Join(home, defaultDir)
	parent, err := landing(home)
	if err != nil {
		return err
	}
	followed, err := landing(live)
	if err != nil {
		return err
	}
	target, err := landing(path)
	if err != nil {
		return fmt.Errorf("cannot resolve the data directory %s: %w", path, err)
	}
	for _, protected := range []string{filepath.Join(parent, defaultDir), followed} {
		if within(protected, target) || within(target, protected) {
			return fmt.Errorf("the Go server does not use %s, which belongs to the Rust server: "+
				"%s is that folder, is inside it or contains it. Pass --home DIR or set %s to "+
				"another folder, or set CALIN_INSTANCE=go to use ~/.calin-go", live, path, EnvHome)
		}
	}
	return nil
}

func userHome() string {
	if home := os.Getenv("HOME"); home != "" {
		return home
	}
	if account, err := user.Current(); err == nil {
		return account.HomeDir
	}
	return ""
}

// landing is where the kernel would end up for path, which need not exist: ".." is read after
// the links before it, unlike filepath.Clean.
func landing(path string) (string, error) {
	if path == "" {
		return "", errEmptyPath
	}
	if !filepath.IsAbs(path) {
		here, err := syscall.Getwd()
		if err != nil {
			return "", err
		}
		path = here + "/" + path
	}
	resolved, rest, links := "/", strings.Split(path, "/"), 0
	for len(rest) > 0 {
		name := rest[0]
		rest = rest[1:]
		next := filepath.Join(resolved, name)
		if name == "" || name == "." || name == ".." {
			resolved = next
			continue
		}
		target, err := os.Readlink(next)
		switch {
		case err == nil:
			if links++; links > 40 {
				return "", syscall.ELOOP
			}
			if filepath.IsAbs(target) {
				resolved = "/"
			}
			rest = append(strings.Split(target, "/"), rest...)
		case errors.Is(err, syscall.EINVAL), errors.Is(err, fs.ErrNotExist), errors.Is(err, syscall.ENOTDIR):
			resolved = next
		default:
			return "", err
		}
	}
	return resolved, nil
}

func within(root, path string) bool {
	if rel, err := filepath.Rel(root, path); err == nil && filepath.IsLocal(rel) {
		return true
	}
	info, err := os.Stat(root)
	if err != nil {
		return false
	}
	// Another spelling of one folder: a bind mount, or a file system that ignores case.
	for {
		if other, err := os.Stat(path); err == nil && os.SameFile(info, other) {
			return true
		}
		if path == filepath.Dir(path) {
			return false
		}
		path = filepath.Dir(path)
	}
}

func goesUp(path string) bool { return slices.Contains(strings.Split(path, "/"), "..") }
