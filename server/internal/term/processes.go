package term

import (
	"context"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"calin/internal/process"
	"calin/internal/text"
	"golang.org/x/sys/unix"
)

func PS(ctx context.Context, columns string) (string, error) {
	r, err := process.Run(ctx, exec.Command("ps", "-A", "-o", columns), process.Options{})
	if err != nil {
		return "", err
	}
	if !r.Status.Success() {
		return "", fmt.Errorf("ps exited with %s", r.Status)
	}
	return text.Lossy(r.Stdout), nil
}

func Descendants[R any, P comparable](table []R, root P, ids func(R) (P, P)) []R {
	children := make(map[P][]R)
	for _, r := range table {
		_, parent := ids(r)
		children[parent] = append(children[parent], r)
	}
	seen := map[P]bool{root: true}
	stack := []P{root}
	var found []R
	for len(stack) > 0 {
		n := len(stack) - 1
		parent := stack[n]
		stack = stack[:n]
		for _, r := range children[parent] {
			pid, _ := ids(r)
			if !seen[pid] {
				seen[pid] = true
				found = append(found, r)
				stack = append(stack, pid)
			}
		}
	}
	return found
}

type row struct {
	pid, parent, group int
	zombie             bool
}

func parsePS(s string) []row {
	var rows []row
	for line := range strings.Lines(s) {
		f := strings.Fields(line)
		if len(f) < 4 {
			continue
		}
		pid, e := strconv.Atoi(f[0])
		parent, e2 := strconv.Atoi(f[1])
		group, e3 := strconv.Atoi(f[2])
		if e == nil && e2 == nil && e3 == nil {
			rows = append(rows, row{pid, parent, group, f[3][0] == 'Z'})
		}
	}
	return rows
}

type members struct {
	groups map[int]bool
	alive  bool
}

func (m *members) add(group int, zombie bool) {
	if group > 0 {
		m.groups[group] = true
		m.alive = m.alive || !zombie
	}
}

func jobsBelow(table []row, leader int) members {
	m := members{groups: make(map[int]bool)}
	for _, r := range Descendants(table, leader, func(r row) (int, int) { return r.pid, r.parent }) {
		if r.group != leader {
			m.add(r.group, r.zombie)
		}
	}
	return m
}

type stat struct {
	group, session int
	zombie         bool
}

func parseStat(s string) (stat, bool) {
	i := strings.LastIndexByte(s, ')')
	if i < 0 {
		return stat{}, false
	}
	f := strings.Fields(s[i+1:])
	if len(f) < 4 {
		return stat{}, false
	}
	group, e := strconv.Atoi(f[2])
	session, e2 := strconv.Atoi(f[3])
	return stat{group, session, f[0] == "Z" || f[0] == "X"}, e == nil && e2 == nil
}

func sweep(list func() members) {
	deadline := time.Now().Add(time.Second)
	for {
		jobs := list()
		for group := range jobs.groups {
			_ = unix.Kill(-group, unix.SIGKILL)
		}
		if !jobs.alive || time.Now().After(deadline) {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
}
