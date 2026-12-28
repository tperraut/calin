package git

import (
	"context"
	"io/fs"
	"iter"
	"math"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

// openFolder is for a folder that something else may take the place of: a pipe would block.
const openFolder = os.O_RDONLY | syscall.O_DIRECTORY | syscall.O_NONBLOCK

func entries(dir *os.File) iter.Seq[fs.DirEntry] {
	return func(yield func(fs.DirEntry) bool) {
		for {
			some, err := dir.ReadDir(256)
			for _, entry := range some {
				if !yield(entry) {
					return
				}
			}
			if err != nil {
				return
			}
		}
	}
}

// SizeWithin is the bytes of every regular file under dir, links not followed; what cannot be
// read counts as nothing. False when the walk takes longer than limit or ctx is done: a tree that
// large is told as of unknown size, not waited for.
func SizeWithin(ctx context.Context, dir string, limit time.Duration) (uint64, bool) {
	found, inTime := surveyWithin(ctx, dir, limit)
	return found.bytes, inTime
}

type survey struct {
	bytes uint64

	holdsGit bool
}

func surveyWithin(ctx context.Context, dir string, limit time.Duration) (survey, bool) {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	var found survey
	for pending := []string{dir}; len(pending) > 0; {
		last := len(pending) - 1
		next := pending[last]
		inner, inTime := found.add(ctx, next)
		if !inTime {
			return survey{}, false
		}
		pending = append(pending[:last], inner...)
	}
	return found, true
}

func (s *survey) add(ctx context.Context, folder string) (inner []string, inTime bool) {
	open, err := os.OpenFile(folder, openFolder, 0)
	if err != nil {
		return nil, true
	}
	defer open.Close()
	for entry := range entries(open) {
		if ctx.Err() != nil {
			return nil, false
		}
		s.holdsGit = s.holdsGit || isDotGit(entry.Name())
		if entry.IsDir() {
			inner = append(inner, filepath.Join(folder, entry.Name()))
		} else if entry.Type().IsRegular() {
			if info, err := entry.Info(); err == nil {
				s.bytes += min(uint64(info.Size()), math.MaxUint64-s.bytes)
			}
		}
	}
	return inner, true
}
