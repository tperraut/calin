package term

import (
	"context"
	"time"

	"golang.org/x/sys/unix"
)

func waitAndSweep(leader int) {
	fd, err := unix.Kqueue()
	if err != nil {
		return
	}
	defer unix.Close(fd)
	unix.CloseOnExec(fd)
	events := []unix.Kevent_t{{Ident: uint64(leader), Filter: unix.EVFILT_PROC, Flags: unix.EV_ADD | unix.EV_ONESHOT, Fflags: unix.NOTE_EXIT}}
	for {
		_, err := unix.Kevent(fd, events, make([]unix.Kevent_t, 1), nil)
		if err == unix.EINTR {
			continue
		}
		if err == nil || err == unix.ESRCH {
			_ = unix.Kill(-leader, unix.SIGKILL)
		}
		return
	}
}

func (t *Terminal) kill() {
	leader := t.PID()
	_ = unix.Kill(-leader, unix.SIGSTOP)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	sweep(func() members {
		table, err := PS(ctx, "pid=,ppid=,pgid=,stat=")
		if err != nil {
			return members{}
		}
		return jobsBelow(parsePS(table), leader)
	})
	t.child.Kill()
}
