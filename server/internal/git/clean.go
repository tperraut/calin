package git

import (
	"context"
	"slices"
	"strings"
	"time"

	"calin/internal/text"
)

// CleanRun is a clean command that ran, however it ended.
type CleanRun struct {
	SetupRun

	// ChangedTracked is the tracked files whose state in `git status` it changed, relative to the
	// worktree, sorted. They are reported, never restored.
	ChangedTracked []string
}

// RunClean runs a repo's clean command in the worktree dir as [RunSetup] runs a setup command
// (workspace spec, section 5, "Freeing build folders"), and compares the tracked files' status
// before and after. A file that had changes before and was changed again keeps its status line,
// so it is not seen.
func RunClean(ctx context.Context, dir, command string, limit time.Duration) (CleanRun, error) {
	root, err := workDir(dir)
	if err != nil {
		return CleanRun{}, err
	}
	before, err := trackedStatus(ctx, root)
	if err != nil {
		return CleanRun{}, err
	}
	ran, err := RunSetup(ctx, root, command, limit, nil)
	if err != nil {
		return CleanRun{}, err
	}
	// The command may have been cancelled; what it did is told all the same.
	after, err := trackedStatus(context.WithoutCancel(ctx), root)
	if err != nil {
		return CleanRun{}, err
	}
	var changed []string
	for entry := range before {
		if !after[entry] {
			changed = append(changed, entry.path)
		}
	}
	for entry := range after {
		if !before[entry] {
			changed = append(changed, entry.path)
		}
	}
	slices.Sort(changed)
	return CleanRun{ran, slices.Compact(changed)}, nil
}

type statusEntry struct{ status, path string }

// trackedStatus gives each tracked file with changes.
func trackedStatus(ctx context.Context, root string) (map[statusEntry]bool, error) {
	listing, err := readGit(root, "status", "--porcelain", "-z", "--untracked-files=no").run(ctx)
	if err != nil {
		return nil, err
	}
	entries := map[statusEntry]bool{}
	for record := range statusRecords(listing) {
		record := text.Lossy(record)
		at := min(len(record), len("XY "))
		entries[statusEntry{strings.TrimRight(record[:at], " "), record[at:]}] = true
	}
	return entries, nil
}
