package files

import (
	"errors"
	"io/fs"
	"os"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

var ErrSwapped = errors.New("a symlink took its place while it was opened")

// RemoveFolder rejects links in the path from root to the folder itself.
func RemoveFolder(root *os.Root, path string) error {
	if path == "." || !fs.ValidPath(path) {
		return &fs.PathError{Op: "rmdir", Path: path, Err: fs.ErrInvalid}
	}
	parent := root
	for {
		name, rest, more := strings.Cut(path, "/")
		if !more {
			if parent != root {
				defer parent.Close()
			}
			return removeChild(parent, name)
		}
		next, err := Enter(parent, name)
		if parent != root {
			_ = parent.Close()
		}
		if err != nil {
			return err
		}
		parent, path = next, rest
	}
}

func removeChild(parent *os.Root, name string) error {
	folder, err := Enter(parent, name)
	if err != nil {
		return err
	}
	defer folder.Close()
	entries, err := fs.ReadDir(folder.FS(), ".")
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if err := folder.RemoveAll(entry.Name()); err != nil {
			return err
		}
	}
	return removeEmpty(parent, name)
}

// Root.Remove would also delete a file or link that replaced the empty folder.
func removeEmpty(parent *os.Root, name string) error {
	open, err := parent.Open(".")
	if err != nil {
		return err
	}
	defer open.Close()
	if err := unix.Unlinkat(int(open.Fd()), name, unix.AT_REMOVEDIR); err != nil {
		return &fs.PathError{Op: "rmdir", Path: name, Err: err}
	}
	return nil
}

func Enter(parent *os.Root, name string) (*os.Root, error) {
	if name == "." || !fs.ValidPath(name) || strings.Contains(name, "/") {
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrInvalid}
	}
	seen, err := parent.Lstat(name)
	switch {
	case err != nil:
		return nil, err
	case seen.Mode()&os.ModeSymlink != 0:
		return nil, ErrSwapped
	case !seen.IsDir():
		return nil, &fs.PathError{Op: "open", Path: name, Err: syscall.ENOTDIR}
	}
	inner, err := parent.OpenRoot(name)
	if err != nil {
		return nil, err
	}
	// OpenRoot can follow a substituted link inside the parent.
	if opened, err := inner.Stat("."); err != nil || !os.SameFile(seen, opened) {
		_ = inner.Close()
		return nil, ErrSwapped
	}
	return inner, nil
}
