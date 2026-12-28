package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"calin/internal/core"
	"calin/internal/core/store"
)

func TestTheMedianAndThe99thPercentileFollowTheirRanks(t *testing.T) {
	for _, c := range []struct {
		samples int
		median  float64
		p99     int64
	}{{1, 1, 1}, {2, 1.5, 2}, {99, 50, 99}, {100, 50.5, 99}, {101, 51, 100}, {1000, 500.5, 990}} {
		times := make([]time.Duration, c.samples)
		for i := range times {
			times[i] = time.Duration(c.samples - i)
		}
		var got latency
		got.rank(times)
		if got != (latency{Median: c.median, P99: c.p99, Samples: c.samples}) {
			t.Errorf("%d samples give %+v", c.samples, got)
		}
	}
}

func TestEachOperationReportsOnWhatIsInTheHome(t *testing.T) {
	t.Setenv("CALIN_HOME", t.TempDir())
	dir := t.TempDir()
	appended, err := run([]string{"append", "--home", dir, "--count", "3"})
	if err != nil {
		t.Fatal(err)
	}
	for name, samples := range map[string]int{"one": 3, "ten": 30} {
		if p := appended.(map[string]latency)[name]; p.Samples != samples || p.Wall <= 0 || p.CPU <= 0 {
			t.Errorf("append with %s gives %+v", name, p)
		}
	}
	rebuilt, err := run([]string{"rebuild", "--home", dir})
	if err != nil {
		t.Fatal(err)
	}
	if r := rebuilt.(rebuildResult); r.Sessions != 11 || r.Events != 33 || r.Rebuild <= 0 || r.RebuildCPU <= 0 {
		t.Errorf("rebuild gives %+v", r)
	}
	replayed, err := run([]string{"read", "--home", dir})
	if err != nil {
		t.Fatal(err)
	}
	if r := replayed.(readResult); r.Sessions != 11 || r.Events != 3 || r.LogBytes <= 0 {
		t.Errorf("read gives %+v", r)
	}
}

func TestAServerHomeOrAnOpenOneIsRefused(t *testing.T) {
	user := t.TempDir()
	server := filepath.Join(user, ".calin")
	if err := os.Mkdir(server, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", user)
	configured := t.TempDir()
	t.Setenv("CALIN_HOME", configured)
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(server, link); err != nil {
		t.Fatal(err)
	}
	open := t.TempDir()
	s, err := store.Open(core.NewHome(open))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, dir := range []string{"", server, link, configured, open} {
		if _, err := run([]string{"rebuild", "--home", dir}); err == nil {
			t.Errorf("a rebuild of %q was not refused", dir)
		}
	}
	if _, err := os.Stat(s.Home().DBPath()); err != nil {
		t.Errorf("the refused rebuild touched the index: %v", err)
	}
}
