package git

import (
	"errors"
	"io/fs"
	"os"
	"syscall"
)

var errSwapped = errors.New("a symlink took its place while it was opened")

func useError(path string, at resolved, err error) error {
	if errors.Is(err, errSwapped) {
		return &InvalidPathError{path, err.Error()}
	}
	return fsError(at.abs, err)
}

func (at resolved) parent() (*os.Root, string, error) {
	parts, ok := below(at.root, at.abs)
	if !ok || len(parts) == 0 {
		return nil, "", errSwapped
	}
	last := len(parts) - 1
	dir, err := descend(at.root, parts[:last])
	return dir, parts[last], err
}

func (at resolved) folder() (*os.Root, error) {
	parts, ok := below(at.root, at.abs)
	if !ok {
		return nil, errSwapped
	}
	return descend(at.root, parts)
}

func (at resolved) open() (*os.File, error) {
	dir, name, err := at.parent()
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	return openRegular(dir, name)
}

func (at resolved) readlink() (string, error) {
	dir, name, err := at.parent()
	if err != nil {
		return "", err
	}
	defer dir.Close()
	return dir.Readlink(name)
}

func descend(root string, parts []string) (*os.Root, error) {
	dir, err := os.OpenRoot(root)
	for _, part := range parts {
		if err != nil {
			break
		}
		outer := dir
		dir, err = enter(outer, part)
		_ = outer.Close()
	}
	if err != nil {
		return nil, err
	}
	return dir, nil
}

// enter opens the folder name of dir. An [os.Root] follows a link that stays inside it, which
// could lead into `.git`; comparing with what was looked at tells that none was followed.
func enter(dir *os.Root, name string) (*os.Root, error) {
	seen, err := dir.Lstat(name)
	switch {
	case err != nil:
		return nil, err
	case isLink(seen):
		return nil, errSwapped
	case !seen.IsDir():
		return nil, &fs.PathError{Op: "open", Path: name, Err: syscall.ENOTDIR}
	}
	inner, err := dir.OpenRoot(name)
	if err != nil {
		return nil, err
	}
	if opened, err := inner.Stat("."); err != nil || !os.SameFile(seen, opened) {
		_ = inner.Close()
		return nil, errSwapped
	}
	return inner, nil
}

const noFollow = os.O_RDONLY | syscall.O_NOFOLLOW | syscall.O_NONBLOCK

const maxOpenAttempts = 16

var errNotRegular = errors.New("is not a regular file")

// openRegular opens the regular file name of dir, without blocking on a pipe that takes its
// place. An [os.Root] follows a final link inside it whatever the flags, hence the comparison.
func openRegular(dir *os.Root, name string) (*os.File, error) {
	// An editor or an agent that saves by renaming changes the file between the two looks.
	for range maxOpenAttempts {
		seen, err := dir.Lstat(name)
		switch {
		case err != nil:
			return nil, err
		case isLink(seen):
			return nil, errSwapped
		case !seen.Mode().IsRegular():
			return nil, errNotRegular
		}
		file, err := dir.OpenFile(name, noFollow, 0)
		if err != nil {
			return nil, err
		}
		if opened, err := file.Stat(); err == nil && os.SameFile(seen, opened) {
			return file, nil
		}
		_ = file.Close()
	}
	return nil, errSwapped
}

// OpenNoFollow opens path for reading without following a final link and without blocking on a
// pipe that replaced the file after it was looked at.
func OpenNoFollow(path string) (*os.File, error) {
	file, err := os.OpenFile(path, noFollow, 0)
	if err != nil {
		return nil, fsError(path, err)
	}
	return file, nil
}
