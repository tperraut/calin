package process

import (
	"os"

	"golang.org/x/sys/unix"
)

// awaitExit returns once the child pid has exited, without reaping it. [os.Process.Wait] holds a
// thread for as long as the child runs; a pidfd is watched by the runtime's poller instead. Where
// the kernel has none that can be polled, it returns at once and the wait that follows blocks.
// https://man7.org/linux/man-pages/man2/pidfd_open.2.html
func awaitExit(pid int) {
	fd, err := unix.PidfdOpen(pid, unix.PIDFD_NONBLOCK)
	if err != nil {
		return
	}
	file := os.NewFile(uintptr(fd), "pidfd")
	defer file.Close()
	conn, err := file.SyscallConn()
	if err != nil {
		return
	}
	_ = conn.Read(func(fd uintptr) bool {
		ready, err := unix.Poll([]unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}}, 0)
		return ready > 0 || (err != nil && err != unix.EINTR)
	})
}
