package server

import (
	"context"
	"math"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"calin/internal/process"
	"calin/internal/term"
)

func field(text, name string) string {
	for line := range strings.Lines(text) {
		if v, ok := strings.CutPrefix(line, name+":"); ok {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func kbBytes(value string) (uint64, bool) {
	s, ok := strings.CutSuffix(value, "kB")
	n, err := strconv.ParseUint(strings.TrimSpace(s), 10, 64)
	return n * 1024, ok && err == nil
}

type machineMemory struct{ used, total uint64 }

func parseMeminfo(text string) (machineMemory, bool) {
	total, t := kbBytes(field(text, "MemTotal"))
	avail, a := kbBytes(field(text, "MemAvailable"))
	return machineMemory{total - min(total, avail), total}, t && a
}

func parseVMStat(text string) (uint64, bool) {
	_, size, _ := strings.Cut(text, "page size of ")
	page, _, _ := strings.Cut(size, " ")
	bytes, err := strconv.ParseUint(page, 10, 64)
	pages := func(name string) (uint64, error) {
		return strconv.ParseUint(strings.TrimRight(field(text, name), "."), 10, 64)
	}
	anon, a := pages("Anonymous pages")
	purge, p := pages("Pages purgeable")
	wired, w := pages("Pages wired down")
	compressed, c := pages("Pages occupied by compressor")
	return (anon - min(anon, purge) + wired + compressed) * bytes, err == nil && a == nil && p == nil && w == nil && c == nil
}

func machineUse(ctx context.Context) (machineMemory, bool) {
	if runtime.GOOS == "linux" {
		data, _ := os.ReadFile("/proc/meminfo")
		return parseMeminfo(string(data))
	}
	sys, err := process.Run(ctx, exec.Command("sysctl", "-n", "hw.memsize"), process.Options{})
	if err != nil || !sys.Status.Success() {
		return machineMemory{}, false
	}
	total, err := strconv.ParseUint(strings.TrimSpace(string(sys.Stdout)), 10, 64)
	if err != nil {
		return machineMemory{}, false
	}
	vm, err := process.Run(ctx, exec.Command("vm_stat"), process.Options{})
	if err != nil || !vm.Status.Success() {
		return machineMemory{}, false
	}
	used, ok := parseVMStat(string(vm.Stdout))
	return machineMemory{used, total}, ok
}

type diskSpace struct{ free, total uint64 }

func diskUse(path string) (diskSpace, bool) {
	var fs unix.Statfs_t
	if err := unix.Statfs(path, &fs); err != nil {
		return diskSpace{}, false
	}
	block := uint64(fs.Bsize)
	return diskSpace{fs.Bavail * block, fs.Blocks * block}, fs.Blocks > 0
}

type cpuTimes struct{ busy, total uint64 }

func parseStat(text string) (cpuTimes, bool) {
	for line := range strings.Lines(text) {
		raw, ok := strings.CutPrefix(line, "cpu ")
		if !ok {
			continue
		}
		fields := strings.Fields(raw)
		var ticks [8]uint64
		var total uint64
		for i, s := range fields[:min(len(fields), len(ticks))] {
			n, err := strconv.ParseUint(s, 10, 64)
			if err != nil {
				return cpuTimes{}, false
			}
			total += n
			ticks[i] = n
		}
		return cpuTimes{total - ticks[3] - ticks[4], total}, len(fields) >= 5
	}
	return cpuTimes{}, false
}

func percentBetween(before, after cpuTimes) *uint8 {
	if after.total <= before.total {
		return nil
	}
	total := after.total - before.total
	busy := min(total, after.busy-min(before.busy, after.busy))
	return new(uint8((busy*100 + total/2) / total))
}

func parsePSCPU(text string, cores int) uint8 {
	var sum float64
	for line := range strings.Lines(text) {
		if n, err := strconv.ParseFloat(strings.ReplaceAll(strings.TrimSpace(line), ",", "."), 64); err == nil {
			sum += n
		}
	}
	return uint8(min(100, max(0, math.Round(sum/float64(max(1, cores))))))
}

type cpuSample struct {
	at    time.Time
	times cpuTimes
}

func cpuStat() (cpuTimes, bool) {
	data, _ := os.ReadFile("/proc/stat")
	return parseStat(string(data))
}

func (s *cpuSample) percent(ctx context.Context) *uint8 {
	if runtime.GOOS != "linux" {
		out, err := term.PS(ctx, "%cpu=")
		if err != nil {
			return nil
		}
		return new(parsePSCPU(out, runtime.NumCPU()))
	}
	before := s.times
	if time.Since(s.at) >= 30*time.Second {
		var ok bool
		before, ok = cpuStat()
		if !ok {
			return nil
		}
		time.Sleep(250 * time.Millisecond)
	}
	after, ok := cpuStat()
	if !ok {
		return nil
	}
	*s = cpuSample{time.Now(), after}
	return percentBetween(before, after)
}
