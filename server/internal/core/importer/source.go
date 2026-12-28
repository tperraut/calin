package importer

import (
	"errors"
	"io"
	"os"
	"runtime"

	"calin/internal/files"
	"golang.org/x/sys/unix"
)

type sourceError struct{ error }

func (e sourceError) Unwrap() error { return e.error }

func fromSource(err error) error {
	if err == nil || err == io.EOF {
		return err
	}
	return sourceError{err}
}

func failedSource(err error) bool {
	_, ok := errors.AsType[sourceError](err)
	return ok
}

type sourceReader struct{ r io.Reader }

func (s sourceReader) Read(p []byte) (int, error) {
	n, err := s.r.Read(p)
	return n, fromSource(err)
}

type sourceDir struct{ *os.File }

func (d sourceDir) open(name string, dir bool) (*os.File, error) {
	if !files.ValidChild(name) {
		return nil, os.ErrInvalid
	}
	var info unix.Stat_t
	if err := unix.Fstatat(int(d.Fd()), name, &info, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return nil, err
	}
	flags := unix.O_RDONLY | unix.O_CLOEXEC | unix.O_NOFOLLOW | unix.O_NONBLOCK
	if dir {
		flags |= unix.O_DIRECTORY
	} else if info.Mode&unix.S_IFMT != unix.S_IFREG {
		return nil, errors.New("expected a regular source file")
	}
	fd, err := unix.Openat(int(d.Fd()), name, flags, 0)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), name)
	if !sameFile(fd, info) {
		f.Close()
		return nil, files.ErrSwapped
	}
	return f, nil
}

func sameFile(fd int, info unix.Stat_t) bool {
	var opened unix.Stat_t
	return unix.Fstat(fd, &opened) == nil && opened.Dev == info.Dev && opened.Ino == info.Ino
}

func (d sourceDir) read(name string) ([]byte, error) {
	for attempt := 1; ; attempt++ {
		f, err := d.open(name, false)
		if attempt < 4 && (errors.Is(err, files.ErrSwapped) || errors.Is(err, os.ErrNotExist)) {
			runtime.Gosched()
			continue
		}
		if err != nil {
			return nil, fromSource(err)
		}
		defer f.Close()
		data, err := io.ReadAll(f)
		return data, fromSource(err)
	}
}
