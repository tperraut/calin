package server

import (
	"os"
	"os/exec"
	"reflect"
	"testing"

	"calin/internal/process"
)

func TestStatus(t *testing.T) {
	for _, tc := range []struct {
		text string
		ppid uint32
		rss  uint64
		ok   bool
	}{
		{"Name:\tcalin\nPid:\t4242\nPPid:\t17\nVmPeak: 900000 kB\nVmRSS:\t 145408 kB\nThreads: 12\n", 17, 145408 * 1024, true},
		{"Name: kthreadd\nPPid: 0\n", 0, 0, true}, {"Name: x\n", 0, 0, false}, {"PPid: 1\nVmRSS: lots kB\n", 0, 0, false},
	} {
		p, ok := parseStatus(tc.text)
		equal(t, ok, tc.ok)
		if ok {
			equal(t, p, proc{0, tc.ppid, tc.rss})
		}
	}
}

const psOutput = "    1     0   9120\n  400     1  31000\n  812   400 145408\n  900   812   2048\n  901   812   4096\n 1000     1   5000\nnot a line\n  7 8\n  1 2 3 4\n"

func TestPS(t *testing.T) {
	table := parsePS(psOutput)
	equal(t, len(table), 6)
	equal(t, table[2], proc{812, 400, 145408 * 1024})
	for _, tc := range []struct {
		pid     uint32
		own, kb uint64
		count   uint32
	}{{812, 145408, 6144, 2}, {400, 31000, 145408 + 6144, 3}, {900, 2048, 0, 0}} {
		m, err := memoryFrom(table, tc.pid, func(p proc) uint64 { return p.rss })
		check(t, err)
		equal(t, m.ServerBytes, tc.own*1024)
		equal(t, *m.ChildrenBytes, tc.kb*1024)
		equal(t, *m.ChildrenCount, tc.count)
	}
	if _, err := memoryFrom(table, 5, nil); err == nil {
		t.Fatal("missing server")
	}
}
func TestProportional(t *testing.T) {
	n, ok := kbBytes(field("Rss: 900 kB\nPss: 300 kB\nPss_Dirty: 5 kB\n", "Pss"))
	equal(t, ok, true)
	equal(t, n, 300*1024)
	equal(t, proportional(proc{^uint32(0), 1, 4096}), 4096)
	if got := proportional(proc{uint32(os.Getpid()), 1, 1}); got < 1<<20 {
		t.Fatalf("a live process counts %d bytes, its resident memory", got)
	}
}
func TestProcessMemory(t *testing.T) {
	child, err := process.Start(exec.Command("sleep", "30"), 0)
	check(t, err)
	defer func() { child.Kill(); _, err := child.Wait(t.Context()); check(t, err) }()
	var cache memoryCache
	m, err := cache.read(t.Context(), t.TempDir())
	check(t, err)
	if m.ServerBytes < 1<<20 || m.ServerBytes >= 1<<40 || *m.ChildrenCount < 1 || *m.ChildrenBytes == 0 {
		t.Fatal(m)
	}
	next, err := cache.read(t.Context(), t.TempDir())
	check(t, err)
	if !reflect.DeepEqual(next, m) {
		t.Fatal("cache changed")
	}
}
