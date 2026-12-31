package manager

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"calin/internal/core/workspace"
	"calin/internal/proto"
)

func TestDiskUseCountsWorktreesTaskFilesAndTheDatabaseApart(t *testing.T) {
	s := startSettled(t)
	measured := func() *proto.CalinDisk {
		found := s.m.measureDisk(t.Context())
		if found == nil {
			t.Fatal("not measured")
		}
		return found
	}
	before := measured()
	if before.WorktreesBytes == 0 || before.TasksBytes == 0 || before.DatabaseBytes == 0 {
		t.Fatal(before)
	}

	writeFile(t, s.repo.Path, "big.bin", strings.Repeat("x", 300_000))
	after := measured()
	equal(t, after.WorktreesBytes-before.WorktreesBytes, uint64(300_000))

	writeFile(t, s.m.store.Home().WorkDir(s.id), "scratch/data.bin", strings.Repeat("x", 500_000))
	last := measured()
	equal(t, last.WorktreesBytes, after.WorktreesBytes)
	if grown := last.TasksBytes - after.TasksBytes; grown < 500_000 || grown > 600_000 {
		t.Fatalf("task files grew by %d bytes", grown)
	}

}

func TestDiskUseIsNotMeasuredOnceItsContextIsDone(t *testing.T) {
	m := startSettled(t).m
	ended, cancel := context.WithCancel(t.Context())
	cancel()
	equal(t, m.measureOf(ended, nil) == nil, true)
	_, whole := sizeOfAll(ended, []string{t.TempDir()})
	equal(t, whole, false)
}

func TestDiskUseCountsEachWorktreeFolderOnceAndFollowsNoLink(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "clone/.worktrees/a/file", "1234567")
	writeFile(t, root, "clone/.worktrees/a/.worktrees/b/file", "1234567")
	writeFile(t, root, "elsewhere/file", "unrelated")
	check(t, os.MkdirAll(filepath.Join(root, "linked"), 0o755))
	check(t, os.Symlink(filepath.Join(root, "elsewhere"), filepath.Join(root, "linked", ".worktrees")))
	check(t, os.Symlink(filepath.Join(root, "clone"), filepath.Join(root, "alias")))
	writeFile(t, root, "server/.worktrees/file", "unrelated")
	t.Chdir(filepath.Join(root, "server"))

	clones := []string{"", root + "/clone/.worktrees/a", root + "/clone", root + "/alias", root + "/linked", root + "/absent"}
	folders := worktreeFolders(clones)
	equal(t, len(folders), 1)
	bytes, whole := sizeOfAll(t.Context(), folders)
	equal(t, whole, true)
	equal(t, bytes, uint64(14))
}

func TestDiskUseCountsADataDirectoryInsideAWorktreeOnce(t *testing.T) {
	m := startSettled(t).m
	home := m.store.Home().Root()
	clone := filepath.Join(t.TempDir(), "clone")
	check(t, os.MkdirAll(filepath.Join(clone, ".worktrees", "a"), 0o755))
	apart := m.measureOf(t.Context(), worktreeFolders([]string{clone}))
	equal(t, apart.WorktreesBytes, uint64(0))

	outer := filepath.Dir(home)
	nested := m.measureOf(t.Context(), []string{outer})
	equal(t, nested.TasksBytes, apart.TasksBytes)
	equal(t, nested.DatabaseBytes, apart.DatabaseBytes)
	whole, _ := sizeOfAll(t.Context(), []string{outer})
	equal(t, nested.WorktreesBytes+nested.TasksBytes+nested.DatabaseBytes, whole)
}

func TestDiskUseKeepsTheLastMeasureWhileANewOneRuns(t *testing.T) {
	s := startSettled(t)
	equal(t, s.m.DiskUse() == nil, true)
	eventually(t, "the disk is measured", func() bool { return s.m.DiskUse() != nil })
	first := s.m.DiskUse()
	equal(t, s.m.DiskUse() == first, true)

	d := &s.m.disk
	d.mu.Lock()
	d.at = time.Now().Add(-workspace.FreshFor)
	d.mu.Unlock()
	equal(t, s.m.DiskUse() == first, true)
	eventually(t, "it is measured again", func() bool { return s.m.DiskUse() != first })
}

func TestDiskUseCountsACloneInATaskFolderWithTheTask(t *testing.T) {
	s := startSettled(t)
	clone := filepath.Join(s.m.store.Home().WorkDir(s.id), "clone")
	check(t, os.MkdirAll(clone, 0o755))
	runGit(t, clone, "init", "-q")
	_, err := s.m.repos.Register(t.Context(), clone, "inner")
	check(t, err)
	before := s.m.measureDisk(t.Context())
	writeFile(t, clone, ".worktrees/a/file", strings.Repeat("x", 200_000))
	after := s.m.measureDisk(t.Context())
	equal(t, after.WorktreesBytes, before.WorktreesBytes)
	if after.TasksBytes < before.TasksBytes+200_000 {
		t.Fatal(before, after)
	}
}
