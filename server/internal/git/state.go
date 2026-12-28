package git

import (
	"errors"
	"io/fs"

	"calin/internal/text"
)

// FileState is what a file is on disk right now, reduced to a value that changes whenever its
// content, kind or executable bit does. Two equal values mean the file did not change in any way
// git would record.
//
//sumtype:decl
type FileState interface{ fileState() }

// FileAbsent is nothing at the path.
type FileAbsent struct{}

// FileRegular is a regular file.
type FileRegular struct {
	// SHA256 of its bytes, in lowercase hex.
	SHA256 string

	// Executable is what git would store.
	Executable bool
}

// FileLink is a symbolic link, by its target, which git stores as its content.
type FileLink struct{ Target string }

// FileOther is a directory (a nested repository), a pipe, a socket, or a path that could not be
// read or that leaves the root. It is never opened.
type FileOther struct{}

func (FileAbsent) fileState()  {}
func (FileRegular) fileState() {}
func (FileLink) fileState()    {}
func (FileOther) fileState()   {}

// FileStates gives the state of each of paths, relative to dir, in order.
//
// Every file is read whole and hashed: no stat cache can be fooled by a write that keeps the size
// and lands in the same timestamp tick. A link is never followed and nothing but a regular file
// is opened, so a link to /dev/zero or a pipe cannot hang the caller.
//
// Only a dir that is not a directory fails the call.
func FileStates(dir string, paths []string) ([]FileState, error) {
	dir, err := workDir(dir)
	if err != nil {
		return nil, err
	}
	states := make([]FileState, len(paths))
	for i, path := range paths {
		states[i] = fileState(dir, path)
	}
	return states, nil
}

func fileState(dir, path string) FileState {
	at, err := resolveNoFollow(dir, path)
	if err != nil {
		return FileOther{}
	}
	info, err := lstat(at.abs)
	switch {
	case err != nil:
		return FileOther{}
	case info == nil:
		return FileAbsent{}
	case isLink(info):
		target, err := at.readlink()
		if err != nil {
			return FileOther{}
		}
		return FileLink{text.Lossy([]byte(target))}
	case !info.Mode().IsRegular():
		return FileOther{}
	}
	state, err := hashFile(at)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return FileAbsent{}
	case err != nil:
		return FileOther{}
	}
	return state
}

func hashFile(at resolved) (FileState, error) {
	file, err := at.open()
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	read, err := readHashed(file, 0)
	if err != nil {
		return nil, err
	}
	return FileRegular{read.hash, info.Mode()&0o100 != 0}, nil
}
