// Package testkit holds helpers that tests of several packages share. Only tests import it.
package testkit

import (
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
)

// Alive tells whether process pid is still running. A zombie, which has exited but is not
// reaped yet, counts as gone.
func Alive(pid int) bool {
	if _, err := os.Stat("/proc/self/stat"); err == nil {
		stat, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
		if err != nil {
			return false
		}
		state, _, ok := parseStat(string(stat))
		return ok && state != 'Z' && state != 'X'
	}
	// ps prints nothing, and fails, for a pid that does not exist.
	state, err := exec.Command("ps", "-o", "stat=", "-p", strconv.Itoa(pid)).Output()
	if _, failed := err.(*exec.ExitError); err != nil && !failed {
		panic(fmt.Sprintf("ps could not be run to check process %d: %v", pid, err))
	}
	said := strings.TrimSpace(string(state))
	return said != "" && said[0] != 'Z'
}

// parseStat reads the state and the parent of "pid (name) state parent ...", see proc(5). The
// name may hold spaces and parentheses.
func parseStat(stat string) (state byte, parent int, ok bool) {
	fields := strings.Fields(stat[strings.LastIndexByte(stat, ')')+1:])
	if len(fields) < 2 {
		return 0, 0, false
	}
	parent, err := strconv.Atoi(fields[1])
	return fields[0][0], parent, err == nil
}
