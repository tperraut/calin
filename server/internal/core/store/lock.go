package store

import (
	"errors"
	"log/slog"
	"os"
	"syscall"
	"time"

	"calin/internal/core"
)

// lockPatience is how long to wait for the lock on the data directory. A store that was just
// closed in this process can still hold it for an instant: a child process being spawned at that
// moment has a copy of the descriptor until it executes.
const lockPatience = 250 * time.Millisecond

// lockHome takes the data directory for this process: two of them appending to the same logs would
// each hand out the same sequence numbers.
func lockHome(home core.Home, strict bool) (*os.File, error) {
	flags := os.O_CREATE | os.O_WRONLY
	if strict {
		flags |= syscall.O_NOFOLLOW
	}
	file, err := os.OpenFile(home.LockPath(), flags, 0o666)
	if err != nil {
		return nil, core.Storage(err)
	}
	deadline := time.Now().Add(lockPatience)
	for {
		err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		switch {
		case err == nil:
			return file, nil
		case errors.Is(err, syscall.EINTR):
		case !errors.Is(err, syscall.EWOULDBLOCK):
			if strict {
				file.Close()
				return nil, core.Storage(err)
			}
			// Some file systems cannot lock. Starting anyway beats refusing to run.
			slog.Warn("cannot lock the data directory; make sure only one server uses it", "err", err)
			return file, nil
		case time.Now().After(deadline):
			file.Close()
			return nil, core.DirectoryInUse(home.Root())
		default:
			time.Sleep(5 * time.Millisecond)
		}
	}
}
