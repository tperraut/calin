package term

import (
	"errors"
	"os"
	"strconv"

	"golang.org/x/sys/unix"
)

func waitAndSweep(leader int) {
	var info unix.Siginfo
	for {
		err := unix.Waitid(unix.P_PID, leader, &info, unix.WEXITED|unix.WNOWAIT, nil)
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if err == nil {
			sweep(func() members { return sessionMembers(leader) })
		}
		return
	}
}

func sessionMembers(leader int) members {
	m := members{groups: make(map[int]bool)}
	entries, err := os.ReadDir("/proc")
	if err != nil {
		m.add(leader, true)
		return m
	}
	for _, e := range entries {
		if _, err := strconv.Atoi(e.Name()); err != nil {
			continue
		}
		b, err := os.ReadFile("/proc/" + e.Name() + "/stat")
		if err != nil {
			continue
		}
		if stat, ok := parseStat(string(b)); ok && stat.session == leader {
			m.add(stat.group, stat.zombie)
		}
	}
	return m
}

func (t *Terminal) kill() { t.child.Kill() }
