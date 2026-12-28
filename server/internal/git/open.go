package git

import (
	"errors"
	"os"
	"syscall"

	"calin/internal/files"
)

func useError(path string, at resolved, err error) error {
	if errors.Is(err, files.ErrSwapped) {
		return &InvalidPathError{path, err.Error()}
	}
	return fsError(at.abs, err)
}

func (at resolved) parent() (*os.Root, string, error) {
	parts, ok := below(at.root, at.abs)
	if !ok || len(parts) == 0 {
		return nil, "", files.ErrSwapped
	}
	last := len(parts) - 1
	dir, err := descend(at.root, parts[:last])
	return dir, parts[last], err
}

func (at resolved) folder() (*os.Root, error) {
	parts, ok := below(at.root, at.abs)
	if !ok {
		return nil, files.ErrSwapped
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

func (at resolved) removeFolder(_ operation) error {
	dir, name, err := at.parent()
	if err != nil {
		return err
	}
	defer dir.Close()
	return files.RemoveFolder(dir, name)
}

func descend(root string, parts []string) (*os.Root, error) {
	dir, err := os.OpenRoot(root)
	for _, part := range parts {
		if err != nil {
			break
		}
		outer := dir
		dir, err = files.Enter(outer, part)
		_ = outer.Close()
	}
	if err != nil {
		return nil, err
	}
	return dir, nil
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
			return nil, files.ErrSwapped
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
	return nil, files.ErrSwapped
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
