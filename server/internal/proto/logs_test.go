package proto

import (
	"bytes"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func realLogs(tb testing.TB) (lines [][]byte, size int64) {
	dir := os.Getenv("CALIN_BENCH_SESSIONS")
	if dir == "" {
		tb.Skip("CALIN_BENCH_SESSIONS is not set")
	}
	paths, err := filepath.Glob(filepath.Join(dir, "*", "events.ndjson"))
	if err != nil {
		tb.Fatal(err)
	}
	for _, path := range paths {
		log, err := os.ReadFile(path)
		if err != nil {
			tb.Fatal(err)
		}
		log = log[:bytes.LastIndexByte(log, '\n')+1]
		for line := range bytes.Lines(log) {
			lines = append(lines, bytes.TrimSuffix(line, []byte("\n")))
		}
		size += int64(len(log))
	}
	if len(lines) == 0 {
		tb.Fatalf("no log under %s", dir)
	}
	return lines, size
}

func reportCPU(b *testing.B, before time.Duration) {
	b.ReportMetric(float64((cpuTime()-before).Milliseconds())/float64(b.N), "cpu-ms/op")
}

func cpuTime() time.Duration {
	var usage syscall.Rusage
	_ = syscall.Getrusage(syscall.RUSAGE_SELF, &usage)
	return time.Duration(usage.Utime.Nano() + usage.Stime.Nano())
}

func TestRealLogsAreWrittenBackByteForByte(t *testing.T) {
	lines, _ := realLogs(t)
	for i, line := range lines {
		event, err := Unmarshal[Event](line)
		if err != nil {
			t.Fatalf("event %d of %d was refused", i, len(lines))
		}
		back, err := Marshal(&event)
		if err != nil {
			t.Fatalf("event %d of %d could not be written", i, len(lines))
		}
		if !bytes.Equal(back, line) {
			t.Fatalf("event %d of %d, a %T, came back different", i, len(lines), event.Body)
		}
	}
	t.Logf("%d events", len(lines))
}

func BenchmarkDecodeRealLogs(b *testing.B) {
	lines, size := realLogs(b)
	b.SetBytes(size)
	b.ReportAllocs()
	defer reportCPU(b, cpuTime())
	for b.Loop() {
		for _, line := range lines {
			if _, err := Unmarshal[Event](line); err != nil {
				b.Fatal("an event was refused")
			}
		}
	}
}

func BenchmarkEncodeRealLogs(b *testing.B) {
	lines, size := realLogs(b)
	events := make([]Event, len(lines))
	for i, line := range lines {
		events[i], _ = Unmarshal[Event](line)
	}
	b.SetBytes(size)
	b.ReportAllocs()
	defer reportCPU(b, cpuTime())
	var buf []byte
	for b.Loop() {
		for i := range events {
			buf, _ = Append(buf[:0], &events[i])
		}
	}
}
