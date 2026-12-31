package server

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"calin/internal/agents"
	"calin/internal/core/manager"
	"calin/internal/proto"
)

func TestManagedHealth(t *testing.T) {
	for _, tc := range []struct {
		name                 string
		live, claude, off    bool
		gh, runners, problem string
	}{
		{"dry", false, false, false, "", "mock", ""},
		{"missing", true, false, false, "", "mock", "was not found"},
		{"signed out", true, true, false, "exit 1", "claude,mock", "not signed in"},
		{"signed in", true, true, true, "exit 0", "claude,mock", ""},
		{"offline", false, true, true, "exit 1", "mock", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			cli := &agents.ClaudeRunner{Bin: filepath.Join(dir, "claude"), AdvisorOffInServer: tc.off}
			if tc.claude {
				check(t, os.WriteFile(cli.Bin, []byte("#!/bin/sh\necho '2.1.332 (Claude Code)'\n"), 0755))
			}
			m := manage(t, managedOptions{live: tc.live, registry: agents.RegistryConfig{Claude: cli}, config: func(c *manager.Config) {
				if tc.gh != "" {
					c.GHBin = filepath.Join(dir, "gh")
					check(t, os.WriteFile(c.GHBin, []byte("#!/bin/sh\n"+tc.gh+"\n"), 0755))
				}
			}})
			w := m.call("GET", "/health", "")
			h := read[proto.Health](t, w, 200)
			equal(t, h.Name, "calin")
			equal(t, h.Version, Version)
			equal(t, h.DryRun, !tc.live)
			equal(t, strings.Join(h.Runners, ","), tc.runners)
			equal(t, h.PrivateNetwork == nil, true)
			if tc.live && tc.off {
				equal(t, strings.Contains(*h.AdvisorProblem, "DISABLE_ADVISOR"), true)
			} else {
				equal(t, h.AdvisorProblem == nil, true)
			}
			if tc.problem == "" {
				equal(t, h.GithubProblem == nil, true)
				equal(t, strings.Contains(w.Body.String(), `"github_problem":null`), true)
			} else {
				equal(t, strings.Contains(*h.GithubProblem, tc.problem), true)
			}
		})
	}
}

func TestSystemMemory(t *testing.T) {
	m := manage(t, managedOptions{})
	use := read[proto.SystemMemory](t, m.call("GET", "/system/memory", ""), 200)
	if use.ServerBytes == 0 || use.ChildrenCount == nil || use.ChildrenBytes == nil || *use.MachineUsedBytes >= *use.MachineTotalBytes || *use.CPUPercent > 100 || *use.DiskFreeBytes > *use.DiskTotalBytes || *use.DiskTotalBytes == 0 {
		t.Fatal(use)
	}
	for start := time.Now(); use.CalinDisk == nil; time.Sleep(10 * time.Millisecond) {
		if time.Since(start) > 10*time.Second {
			t.Fatal("what Calin uses on the disk is never measured")
		}
		use = read[proto.SystemMemory](t, m.call("GET", "/system/memory", ""), 200)
	}
	if use.CalinDisk.DatabaseBytes == 0 {
		t.Fatal(use.CalinDisk)
	}
}
