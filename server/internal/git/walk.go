package git

import (
	"context"
	"io/fs"
	"iter"
	"math"
	"os"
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
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	var total uint64
	for pending := []string{dir}; len(pending) > 0; {
		last := len(pending) - 1
		bytes, inner, inTime := sizeOf(ctx, pending[last])
		if !inTime {
			return 0, false
		}
		total += min(bytes, math.MaxUint64-total)
		pending = append(pending[:last], inner...)
	}
	return total, true
}

func sizeOf(ctx context.Context, folder string) (bytes uint64, inner []string, inTime bool) {
	open, err := os.OpenFile(folder, openFolder, 0)
	if err != nil {
		return 0, nil, true
	}
	defer open.Close()
	for entry := range entries(open) {
		if ctx.Err() != nil {
			return 0, nil, false
		}
		if entry.IsDir() {
			inner = append(inner, joinFrom(folder, entry.Name()))
		} else if entry.Type().IsRegular() {
			if info, err := entry.Info(); err == nil {
				bytes += min(uint64(info.Size()), math.MaxUint64-bytes)
			}
		}
	}
	return bytes, inner, true
}
