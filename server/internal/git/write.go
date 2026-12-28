package git

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"

	"calin/internal/proto"
)

// WriteFile writes content to the file path inside the work directory dir and returns what
// [ReadFile] would now return.
//
// expected is the hash of the content the edit started from. Given, the file must still have that
// content: if it changed or is gone, the write is refused with a [ConflictError]. Absent, the
// file is being created and must not exist yet, else the same.
//
// Nothing is changed when the write is refused. Otherwise the content goes to a temporary file in
// the same directory that is then renamed over the target, so a reader sees the old content or
// the new, never a mix. Missing parent directories are created, and an existing file keeps its
// permission bits.
//
// The check and the rename are not one atomic step: an agent writing the same file in between
// loses its write.
//
// An [InvalidPathError] when path is unsafe, is a link (wherever it points) or names something
// that is not a regular file.
func WriteFile(dir, path, content string, expected *string) (proto.FileContent, error) {
	at, err := resolveNoFollow(dir, path)
	if err != nil {
		return proto.FileContent{}, err
	}
	existing, err := lstat(at.abs)
	if err != nil {
		return proto.FileContent{}, err
	}
	if existing != nil {
		if isLink(existing) {
			return proto.FileContent{}, &InvalidPathError{path, "is a symlink"}
		}
		if err := requireFile(path, existing); err != nil {
			return proto.FileContent{}, err
		}
	}
	if err := checkExpected(at, path, expected, existing != nil); err != nil {
		return proto.FileContent{}, err
	}
	if err := replace(at, path, []byte(content), existing); err != nil {
		return proto.FileContent{}, err
	}
	written := proto.FileContent{Path: at.rel, Size: uint64(len(content)), Hash: hash([]byte(content))}
	if strings.ContainsRune(content, 0) {
		written.Binary = true
	} else {
		written.Text = &content
	}
	return written, nil
}

// checkExpected refuses the write unless the file is where the edit started: absent for a new
// file, else still with the content whose hash is expected.
func checkExpected(at resolved, path string, expected *string, exists bool) error {
	switch {
	case expected == nil && !exists:
		return nil
	case expected == nil:
		return conflict("%s already exists", at.rel)
	case !exists:
		return conflict("%s no longer exists", at.rel)
	}
	// Only the hash is needed, so keep none of the content.
	current, err := at.read(path, 0)
	if err != nil {
		return err
	}
	if !strings.EqualFold(current.hash, *expected) {
		return conflict("%s changed since it was read", at.rel)
	}
	return nil
}

// replace puts content at at through a temporary file in the same directory that is renamed over
// the target.
func replace(at resolved, path string, content []byte, existing fs.FileInfo) error {
	parent := resolved{root: at.root, abs: filepath.Dir(at.abs)}
	if err := parent.makeAll(); err != nil {
		return useError(path, parent, err)
	}
	dir, name, err := at.parent()
	if err != nil {
		return useError(path, parent, err)
	}
	defer dir.Close()
	temp, file, err := createTemp(dir, parent.abs)
	if err != nil {
		return err
	}
	if err = fill(file, content, existing); err != nil {
		err = fsError(filepath.Join(parent.abs, temp), err)
	} else if err = dir.Rename(temp, name); err != nil {
		err = fsError(at.abs, err)
	}
	if err != nil {
		// Best effort: the write already failed, and that is the error to report.
		_ = dir.Remove(temp)
	}
	return err
}

// makeAll creates the folder at and those above it that are missing.
func (at resolved) makeAll() error {
	parts, ok := below(at.root, at.abs)
	if !ok {
		return errSwapped
	}
	dir, err := os.OpenRoot(at.root)
	if err != nil {
		return err
	}
	for i, part := range parts {
		inner, err := enter(dir, part)
		if errors.Is(err, fs.ErrNotExist) {
			if err = dir.Mkdir(part, 0o777); err == nil || errors.Is(err, fs.ErrExist) {
				inner, err = enter(dir, part)
			}
		} else if errors.Is(err, syscall.ENOTDIR) && i == len(parts)-1 {
			err = syscall.EEXIST
		}
		_ = dir.Close()
		if err != nil {
			return err
		}
		dir = inner
	}
	return dir.Close()
}

// tempCounter distinguishes the temporary files of concurrent writes in one process.
var tempCounter atomic.Uint64

func tempName(n uint64) string { return fmt.Sprintf(".calin-write-%d-%d.tmp", os.Getpid(), n) }

// createTemp makes a new, empty file in dir, which is at path. It is created the ordinary way
// rather than with owner-only permissions, so a new file gets the mode the umask gives.
func createTemp(dir *os.Root, path string) (string, *os.File, error) {
	// A name can only be taken by a leftover of a crashed process with the same pid.
	for range 32 {
		name := tempName(tempCounter.Add(1) - 1)
		file, err := dir.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o666)
		if err == nil {
			return name, file, nil
		}
		if !errors.Is(err, fs.ErrExist) {
			return "", nil, fsError(filepath.Join(path, name), err)
		}
	}
	return "", nil, &IOError{"creating a temporary file in " + path, syscall.EEXIST}
}

// fill writes the content and makes the temporary file look like the one it replaces.
func fill(file *os.File, content []byte, existing fs.FileInfo) error {
	defer file.Close()
	if _, err := file.Write(content); err != nil {
		return err
	}
	if existing != nil {
		if err := file.Chmod(existing.Mode()); err != nil {
			return err
		}
	}
	// On disk before the rename, so a crash cannot leave an empty file behind.
	return file.Sync()
}
