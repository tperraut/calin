package files

import (
	"errors"
	"io"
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
	if err := emptyFolder(folder); err != nil {
		return err
	}
	return removeEmpty(parent, name)
}

func emptyFolder(folder *os.Root) error {
	dir, err := folder.Open(".")
	if err != nil {
		return err
	}
	defer dir.Close()
	for {
		// Rust stops at the first error in directory order. fs.ReadDir sorts.
		names, err := dir.Readdirnames(128)
		for _, name := range names {
			info, err := folder.Lstat(name)
			if err != nil {
				return err
			}
			if info.IsDir() {
				if err := removeChild(folder, name); err != nil {
					return err
				}
			} else if err := unix.Unlinkat(int(dir.Fd()), name, 0); err != nil {
				return &fs.PathError{Op: "unlink", Path: name, Err: err}
			}
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
	}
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

func ValidChild(name string) bool {
	return name != "" && name != "." && name != ".." && !strings.Contains(name, "/")
}

func Enter(parent *os.Root, name string) (*os.Root, error) {
	if !ValidChild(name) {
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
