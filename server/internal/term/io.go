package term

import (
	"errors"

	"golang.org/x/sys/unix"
)

func (t *Terminal) poll(interest int16, draining bool) (ready, exited bool) {
	fds := []unix.PollFd{{Fd: int32(t.fd), Events: interest}, {Fd: int32(t.exit.Fd()), Events: unix.POLLIN}}
	timeout := -1
	if draining {
		fds = fds[:1]
		timeout = 200
	}
	for {
		_, err := unix.Poll(fds, timeout)
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if err != nil {
			return false, false
		}
		return fds[0].Revents != 0, draining || fds[1].Revents != 0
	}
}

func (t *Terminal) read(out chan<- []byte) {
	var buf [8192]byte
	draining := false
	after := 0
	for {
		ready, exited := t.poll(unix.POLLIN, draining)
		if !ready {
			if draining || !exited {
				return
			}
			draining = true
			continue
		}
		draining = exited
		n, err := unix.Read(t.fd, buf[:])
		if err == unix.EAGAIN || err == unix.EINTR {
			continue
		}
		if err != nil || n == 0 {
			return
		}
		select {
		case out <- append([]byte(nil), buf[:n]...):
		case <-t.closed:
			// macOS ends a killed session leader only once its output is read.
			// https://github.com/apple-oss-distributions/xnu/blob/main/bsd/kern/kern_exit.c
			if draining {
				return
			}
		}
		if draining {
			after += n
			if after > 1024*1024 {
				return
			}
		}
	}
}

func (t *Terminal) write() {
	defer close(t.inputEnded)
	for {
		select {
		case <-t.done:
			return
		case data := <-t.input:
			if !t.writeAll(data) {
				return
			}
		}
	}
}

func (t *Terminal) writeAll(data []byte) bool {
	for len(data) > 0 {
		n, err := unix.Write(t.fd, data)
		switch {
		case err == unix.EINTR:
			continue
		case err == unix.EAGAIN:
			if ready, exited := t.poll(unix.POLLOUT, false); !ready || exited {
				return false
			}
		case err != nil || n == 0:
			return false
		default:
			data = data[n:]
		}
	}
	return true
}
