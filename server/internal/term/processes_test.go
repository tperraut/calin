package term

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"calin/internal/testkit"
)

func TestMain(m *testing.M) { testkit.Main(m) }
func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
func equal[T comparable](t *testing.T, got, want T) {
	t.Helper()
	if got != want {
		t.Fatalf("got %v, want %v", got, want)
	}
}
func TestShell(t *testing.T) { equal(t, defaultShell("/bin/sh"), "/bin/sh") }
func TestFallback(t *testing.T) {
	fallback := "/bin/sh"
	if _, err := os.Stat("/bin/bash"); err == nil {
		fallback = "/bin/bash"
	}
	for _, shell := range []string{"", "/nonexistent/shell", "/"} {
		equal(t, defaultShell(shell), fallback)
	}
}
func TestInteractive(t *testing.T) {
	p, args := NewConfig("/").command()
	fi, err := os.Stat(p)
	check(t, err)
	equal(t, fi.Mode().IsRegular(), true)
	equal(t, slices.Equal(args, []string{"-i"}), true)
}
func TestCommand(t *testing.T) {
	c := sh("true")
	p, args := c.command()
	equal(t, p, "/bin/sh")
	equal(t, slices.Equal(args, []string{"-c", "true"}), true)
}

type pair [2]int

func below(rows []pair, root int) []int {
	var pids []int
	for _, r := range Descendants(rows, root, func(v pair) (int, int) { return v[0], v[1] }) {
		pids = append(pids, r[0])
	}
	slices.Sort(pids)
	return pids
}
func TestDescendants(t *testing.T) {
	rows := []pair{{1, 0}, {10, 1}, {11, 10}, {12, 10}, {13, 11}, {20, 1}}
	for root, want := range map[int][]int{10: {11, 12, 13}, 11: {13}, 13: nil, 99: nil} {
		equal(t, slices.Equal(below(rows, root), want), true)
	}
}
func TestCycle(t *testing.T) {
	equal(t, slices.Equal(below([]pair{{2, 3}, {3, 2}}, 2), []int{3}), true)
	equal(t, len(below([]pair{{5, 5}}, 5)), 0)
}
func TestDuplicatePID(t *testing.T) {
	equal(t, slices.Equal(below([]pair{{10, 1}, {11, 10}, {11, 10}, {12, 11}}, 10), []int{11, 12}), true)
}
func TestPS(t *testing.T) {
	text, err := PS(t.Context(), "pid=,ppid=")
	check(t, err)
	for line := range strings.Lines(text) {
		if strings.Fields(line)[0] == fmt.Sprint(os.Getpid()) {
			return
		}
	}
	t.Fatal("missing process")
}
func TestStat(t *testing.T) {
	s, ok := parseStat("4242 (a b) c)) S 1 4200 4100 34816 4242 0 0")
	equal(t, ok, true)
	equal(t, s, stat{group: 4200, session: 4100})
	s, ok = parseStat("7 (sh) Z 1 7 7 0 -1")
	equal(t, ok && s.zombie, true)
	_, ok = parseStat("garbage")
	equal(t, ok, false)
}
func TestJobs(t *testing.T) {
	table := parsePS("100 1 100 Ss\n101 100 100 S+\n102 100 102 S\n103 101 103 R\n104 102 102 S\n105 100 105 Z\n200 1 200 S\ngarbage line\n300 300 300 S\n")
	equal(t, len(table), 8)
	jobs := jobsBelow(table, 100)
	equal(t, len(jobs.groups), 3)
	for _, g := range []int{102, 103, 105} {
		equal(t, jobs.groups[g], true)
	}
	equal(t, jobs.alive, true)
	equal(t, jobsBelow(parsePS("100 1 100 Ss\n105 100 105 Z\n"), 100).alive, false)
	equal(t, len(jobsBelow(table, 300).groups), 0)
}
