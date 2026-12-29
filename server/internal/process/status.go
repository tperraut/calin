package process

import (
	"fmt"
	"syscall"
)

// Status is how a program ended. Its text is shown to the user and kept in logs.
type Status struct {
	wait syscall.WaitStatus
}

func (s Status) Success() bool { return s.wait.Exited() && s.wait.ExitStatus() == 0 }

// Code is the exit code; false when a signal ended the program.
func (s Status) Code() (int, bool) {
	if !s.wait.Exited() {
		return 0, false
	}
	return s.wait.ExitStatus(), true
}

func (s Status) String() string {
	if code, exited := s.Code(); exited {
		return fmt.Sprintf("exit status: %d", code)
	}
	text := fmt.Sprintf("signal: %d", int(s.wait.Signal()))
	if name, known := signalNames[s.wait.Signal()]; known {
		text += " (" + name + ")"
	}
	if s.wait.CoreDump() {
		text += " (core dumped)"
	}
	return text
}

var signalNames = map[syscall.Signal]string{
	syscall.SIGHUP:    "SIGHUP",
	syscall.SIGINT:    "SIGINT",
	syscall.SIGQUIT:   "SIGQUIT",
	syscall.SIGILL:    "SIGILL",
	syscall.SIGTRAP:   "SIGTRAP",
	syscall.SIGABRT:   "SIGABRT",
	syscall.SIGBUS:    "SIGBUS",
	syscall.SIGFPE:    "SIGFPE",
	syscall.SIGKILL:   "SIGKILL",
	syscall.SIGUSR1:   "SIGUSR1",
	syscall.SIGSEGV:   "SIGSEGV",
	syscall.SIGUSR2:   "SIGUSR2",
	syscall.SIGPIPE:   "SIGPIPE",
	syscall.SIGALRM:   "SIGALRM",
	syscall.SIGTERM:   "SIGTERM",
	syscall.SIGCHLD:   "SIGCHLD",
	syscall.SIGCONT:   "SIGCONT",
	syscall.SIGSTOP:   "SIGSTOP",
	syscall.SIGTSTP:   "SIGTSTP",
	syscall.SIGTTIN:   "SIGTTIN",
	syscall.SIGTTOU:   "SIGTTOU",
	syscall.SIGURG:    "SIGURG",
	syscall.SIGXCPU:   "SIGXCPU",
	syscall.SIGXFSZ:   "SIGXFSZ",
	syscall.SIGVTALRM: "SIGVTALRM",
	syscall.SIGPROF:   "SIGPROF",
	syscall.SIGWINCH:  "SIGWINCH",
	syscall.SIGIO:     "SIGIO",
	syscall.SIGSYS:    "SIGSYS",
}
