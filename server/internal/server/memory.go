package server

import (
	"context"
	"errors"
	"fmt"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"calin/internal/proto"
	"calin/internal/term"
)

type proc struct {
	pid, ppid uint32
	rss       uint64
}

func parseStatus(text string) (proc, bool) {
	parent, err := strconv.ParseUint(field(text, "PPid"), 10, 32)
	if err != nil {
		return proc{}, false
	}
	p := proc{ppid: uint32(parent)}
	if value := field(text, "VmRSS"); value != "" {
		var ok bool
		p.rss, ok = kbBytes(value)
		return p, ok
	}
	return p, true
}

func parsePS(text string) []proc {
	var table []proc
	for line := range strings.Lines(text) {
		parts := strings.Fields(line)
		if len(parts) != 3 {
			continue
		}
		pid, a := strconv.ParseUint(parts[0], 10, 32)
		ppid, b := strconv.ParseUint(parts[1], 10, 32)
		kb, c := strconv.ParseUint(parts[2], 10, 64)
		if a == nil && b == nil && c == nil {
			table = append(table, proc{uint32(pid), uint32(ppid), kb * 1024})
		}
	}
	return table
}

func processTable(ctx context.Context) ([]proc, error) {
	if runtime.GOOS != "linux" {
		ps, err := term.PS(ctx, "pid=,ppid=,rss=")
		return parsePS(ps), err
	}
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil, err
	}
	var table []proc
	for _, entry := range entries {
		pid, err := strconv.ParseUint(entry.Name(), 10, 32)
		if err != nil {
			continue
		}
		data, err := os.ReadFile("/proc/" + entry.Name() + "/status")
		if err != nil || !utf8.Valid(data) {
			continue
		}
		if p, ok := parseStatus(string(data)); ok {
			p.pid = uint32(pid)
			table = append(table, p)
		}
	}
	return table, nil
}

func proportional(p proc) uint64 {
	data, err := os.ReadFile(fmt.Sprintf("/proc/%d/smaps_rollup", p.pid))
	if err == nil {
		if bytes, ok := kbBytes(field(string(data), "Pss")); ok {
			return bytes
		}
	}
	return p.rss
}

func memoryFrom(table []proc, own uint32, bytesOf func(proc) uint64) (proto.SystemMemory, error) {
	for _, p := range table {
		if p.pid != own {
			continue
		}
		children := term.Descendants(table, own, func(p proc) (uint32, uint32) { return p.pid, p.ppid })
		var sum uint64
		for _, child := range children {
			sum += bytesOf(child)
		}
		return proto.SystemMemory{ServerBytes: bytesOf(p), ChildrenBytes: &sum, ChildrenCount: new(uint32(len(children)))}, nil
	}
	return proto.SystemMemory{}, errors.New("this process is not in the process list")
}

type memoryCache struct {
	mu     sync.Mutex
	at     time.Time
	last   proto.SystemMemory
	sample cpuSample
}

func (c *memoryCache) read(ctx context.Context) (proto.SystemMemory, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if time.Since(c.at) < 5*time.Second {
		return c.last, nil
	}
	ctx = context.WithoutCancel(ctx)
	cpu := c.sample.percent(ctx)
	table, err := processTable(ctx)
	if err != nil {
		return proto.SystemMemory{}, err
	}
	m, err := memoryFrom(table, uint32(os.Getpid()), proportional)
	if err != nil {
		return m, err
	}
	m.CPUPercent = cpu
	if machine, ok := machineUse(ctx); ok {
		m.MachineUsedBytes = &machine.used
		m.MachineTotalBytes = &machine.total
	}
	c.at, c.last = time.Now(), m
	return m, nil
}
