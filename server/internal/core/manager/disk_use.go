package manager

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"calin/internal/core"
	"calin/internal/core/workspace"
	"calin/internal/files"
	"calin/internal/git"
	"calin/internal/proto"
)

const diskWalkLimit = 2 * time.Minute

type diskUse struct {
	mu        sync.Mutex
	last      *proto.CalinDisk
	at        time.Time
	measuring bool
}

// DiskUse is what Calin uses on the disk as last measured; nil before the first measure ends. It
// never waits for a walk: one is started in the background when none is fresh.
func (m *Manager) DiskUse() *proto.CalinDisk {
	d := &m.disk
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.measuring && time.Since(d.at) >= workspace.FreshFor {
		d.measuring = m.background.start(func(ctx context.Context) {
			found := m.measureDisk(ctx)
			d.mu.Lock()
			defer d.mu.Unlock()
			d.measuring, d.at = false, time.Now()
			if found != nil {
				d.last = found
			}
		})
	}
	return d.last
}

func (m *Manager) measureDisk(ctx context.Context) *proto.CalinDisk {
	var clones []string
	for _, repo := range m.repos.List() {
		clones = append(clones, repo.Path)
	}
	// What lies in a task's folder is counted with it.
	inTask := func(folder string) bool {
		sessions, err := files.Canonicalize(m.store.Home().SessionsDir())
		return err == nil && files.Within(sessions, folder)
	}
	return m.measureOf(ctx, slices.DeleteFunc(worktreeFolders(clones), inTask))
}

// measureOf is nil when the walks take longer than diskWalkLimit together, or ctx is done.
func (m *Manager) measureOf(ctx context.Context, worktrees []string) *proto.CalinDisk {
	ctx, cancel := context.WithTimeout(ctx, diskWalkLimit)
	defer cancel()
	home := m.store.Home()
	found := proto.CalinDisk{DatabaseBytes: databaseSize(home)}
	var a, b bool
	found.TasksBytes, a = sizeOfAll(ctx, []string{home.SessionsDir(), home.UploadsDir()})
	found.WorktreesBytes, b = sizeOfAll(ctx, worktrees)
	if !a || !b {
		slog.Warn("could not measure the disk space Calin uses in time")
		return nil
	}
	root, err := files.Canonicalize(home.Root())
	if err == nil && slices.ContainsFunc(worktrees, func(folder string) bool { return files.Within(folder, root) }) {
		found.WorktreesBytes -= min(found.WorktreesBytes, found.TasksBytes+found.DatabaseBytes)
	}
	return &found
}

// worktreeFolders are the `.worktrees` folders of these clones, each file under only one of them.
// As for a new worktree, one that is a link is not taken.
func worktreeFolders(clones []string) []string {
	var found []string
	for _, clone := range clones {
		if clone == "" {
			continue
		}
		folder := filepath.Join(clone, git.WorktreesDir)
		if info, err := os.Lstat(folder); err != nil || !info.IsDir() {
			continue
		}
		if real, err := files.Canonicalize(folder); err == nil {
			found = append(found, real)
		}
	}
	slices.Sort(found)
	var apart []string
	for _, folder := range found {
		if !slices.ContainsFunc(apart, func(kept string) bool { return files.Within(kept, folder) }) {
			apart = append(apart, folder)
		}
	}
	return apart
}

func databaseSize(home core.Home) uint64 {
	var sum uint64
	for _, suffix := range []string{"", "-wal", "-shm"} {
		if info, err := os.Stat(home.DBPath() + suffix); err == nil {
			sum += uint64(info.Size())
		}
	}
	return sum
}

func sizeOfAll(ctx context.Context, folders []string) (uint64, bool) {
	var sum uint64
	for _, folder := range folders {
		bytes, whole := git.SizeWithin(ctx, folder, diskWalkLimit)
		if !whole {
			return 0, false
		}
		sum += bytes
	}
	return sum, ctx.Err() == nil
}
