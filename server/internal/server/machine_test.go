package server

import "testing"

func TestMeminfo(t *testing.T) {
	m, ok := parseMeminfo("MemTotal: 49034424 kB\nMemFree: 433764 kB\nMemAvailable: 13599944 kB\n")
	equal(t, ok, true)
	equal(t, m, machineMemory{(49034424 - 13599944) * 1024, 49034424 * 1024})
	for _, s := range []string{"", "MemAvailable: lots kB"} {
		_, ok := parseMeminfo("MemTotal: 5 kB\n" + s)
		equal(t, ok, false)
	}
}
func TestVMStat(t *testing.T) {
	used, ok := parseVMStat("Mach Virtual Memory Statistics: (page size of 16384 bytes)\nPages free: 10000.\nPages active: 400000.\nPages wired down: 100000.\nPages purgeable: 5000.\nAnonymous pages: 305000.\nPages stored in compressor: 900000.\nPages occupied by compressor: 50000.\n")
	equal(t, ok, true)
	equal(t, used, 450000*16384)
	for _, s := range []string{"", "page size of 4096 bytes)\n"} {
		_, ok := parseVMStat(s)
		equal(t, ok, false)
	}
}
func TestCPUStat(t *testing.T) {
	times, ok := parseStat("cpu  100 10 50 800 20 5 15 0 40 0\ncpu0 1 1 1 1 1 1 1 1 1 1\n")
	equal(t, ok, true)
	equal(t, times, cpuTimes{180, 1000})
	for _, s := range []string{"cpu  1 2 3\n", "cpu0 1 2 3 4 5 6 7 8\n"} {
		_, ok := parseStat(s)
		equal(t, ok, false)
	}
}
func TestPercentBetween(t *testing.T) {
	equal(t, *percentBetween(cpuTimes{100, 1000}, cpuTimes{146, 1200}), 23)
	equal(t, *percentBetween(cpuTimes{}, cpuTimes{200, 200}), 100)
	equal(t, percentBetween(cpuTimes{5, 10}, cpuTimes{5, 10}), nil)
	equal(t, percentBetween(cpuTimes{5, 10}, cpuTimes{4, 9}), nil)
}
func TestPSCPU(t *testing.T) {
	equal(t, parsePSCPU("  0.0\n 150.5\n 49.5\njunk\n", 8), 25)
	equal(t, parsePSCPU(" 50,0\n", 2), 25)
	equal(t, parsePSCPU(" 300.0\n", 2), 100)
}
func TestDiskUse(t *testing.T) {
	d, ok := diskUse(t.TempDir())
	if !ok || d.free == 0 || d.free > d.total {
		t.Fatal(d, ok)
	}
	_, ok = diskUse(t.TempDir() + "/absent")
	equal(t, ok, false)
}
func TestMachine(t *testing.T) {
	m, ok := machineUse(t.Context())
	if !ok || m.used == 0 || m.used >= m.total {
		t.Fatal(m)
	}
	p := new(cpuSample).percent(t.Context())
	if p == nil || *p > 100 {
		t.Fatal(p)
	}
}
