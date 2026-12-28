package workspace

import (
	"calin/internal/proto"
	"reflect"
	"testing"
)

func TestCleanupRules(t *testing.T) {
	pull := &proto.CleanupMergedPullRequest{Number: 7}
	target := &proto.CleanupMergedTarget{Target: "main"}
	clean := func(m proto.CleanupMerged) Cleanup { return Cleanup{Worktree: true, Merged: m} }
	kept := func(why string) Cleanup { return Cleanup{Worktree: true, BranchKept: why} }
	open := kept("not merged: pull request #8 is still open")
	absent := kept("not merged: its commits are not in main")
	for i, r := range []struct {
		change func(*Facts)
		want   Cleanup
	}{
		{func(*Facts) {}, clean(pull)},
		{func(f *Facts) { *f.MergedPull.After = 1 }, kept("not merged: 1 commit after pull request #7 was merged")},
		{func(f *Facts) { *f.MergedPull.After = 2 }, kept("not merged: 2 commits after pull request #7 was merged")},
		{func(f *Facts) { *f.MergedPull.After = 1; *f.InTarget = true }, clean(target)},
		{func(f *Facts) { f.MergedPull.After = nil }, kept("not merged: pull request #7 is merged, but its last commit is not known here")},
		{func(f *Facts) { f.MergedPull.Base = new("feature"); f.MergedPull.BaseMerged = false }, kept("not merged: pull request #7 was merged into feature, which is not merged")},
		{func(f *Facts) { f.OpenPull = new(uint32(8)) }, open},
		{func(f *Facts) { f.MergedPull = nil; f.OpenPull = new(uint32(8)); *f.InTarget = true }, open},
		{func(f *Facts) { f.MergedPull = nil; *f.InTarget = true }, clean(target)},
		{func(f *Facts) { f.MergedPull = nil; *f.InTarget = true; f.TargetMerged = false }, absent},
		{func(f *Facts) { f.Uncommitted = 2 }, Cleanup{Worktree: true, Merged: pull, Unsaved: Unsaved{2, 0}}},
		{func(f *Facts) { f.Stray = 1 }, Cleanup{Worktree: true, Merged: pull, Unsaved: Unsaved{0, 1}}},
		{func(f *Facts) { f.MergedPull = nil; f.ClosedPull = new(uint32(7)) }, kept("not merged: pull request #7 was closed without merging")},
		{func(f *Facts) { f.MergedPull = nil; f.ClosedPull = new(uint32(7)); *f.InTarget = true }, clean(target)},
		{func(f *Facts) { f.MergedPull = nil; f.Stray = 1 }, Cleanup{Worktree: true, BranchKept: absent.BranchKept, Unsaved: Unsaved{0, 1}}},
		{func(f *Facts) { f.MergedPull = nil; f.Target = nil; f.InTarget = nil }, kept("not merged: no pull request, and no branch to compare it with")},
		{func(f *Facts) { f.MergedPull = nil; *f.OwnCommits = 0; *f.InTarget = true }, clean(&proto.CleanupMergedEmpty{})},
		{func(f *Facts) { f.MergedPull = nil; *f.OwnCommits = 0; f.Uncommitted = 1 }, Cleanup{Worktree: true, BranchKept: "nothing committed, and its worktree holds uncommitted work", Unsaved: Unsaved{1, 0}}},
		{func(f *Facts) { f.MergedPull = nil; f.Target = nil; f.InTarget = nil; f.InMergedParent = true }, clean(&proto.CleanupMergedParent{})},
		{func(f *Facts) { f.Remote = Remote{true, true, true} }, Cleanup{Worktree: true, Merged: pull, RemoteKept: "origin has commits this machine does not"}},
		{func(f *Facts) { f.Remote = Remote{true, false, false} }, Cleanup{Worktree: true, Merged: pull, RemoteKept: PullsUnknown}},
		{func(f *Facts) { f.Remote = Remote{true, false, true} }, clean(pull)},
		{func(f *Facts) { f.CalinBranch = false }, kept("not a branch Calin created for this task")},
		{func(f *Facts) { f.DefaultBranch = true }, kept("the repository's default branch")},
		{func(f *Facts) { f.CheckedOutElsewhere = true }, kept("checked out in another worktree")},
		{func(f *Facts) { f.UsedByActive = true }, kept("a task that is not archived uses it")},
		{func(f *Facts) { f.BaseOfOpenPull = true }, kept("an open pull request targets it")},
		{func(f *Facts) { f.Busy = new("running") }, Cleanup{Skip: "the task is running: its agent may still work there"}},
		{func(f *Facts) { f.Archived = false }, Cleanup{Skip: "its task is not archived"}},
		{func(f *Facts) { f.Archived = false; f.Scope = Task }, clean(pull)},
		{func(f *Facts) { f.Worktree = false; f.Uncommitted = 4; f.Stray = 1 }, Cleanup{Merged: pull}},
		{func(f *Facts) { f.Worktree = false; f.OpenPull = new(uint32(7)) }, Cleanup{Skip: "worktree already gone; branch kept: not merged: pull request #7 is still open"}},
		{func(f *Facts) { f.BranchExists = false }, kept("already deleted")},
		{func(f *Facts) { f.BranchExists = false; f.Worktree = false }, Cleanup{}},
	} {
		f := Facts{Scope: Unused, Archived: true, CalinBranch: true, Worktree: true, BranchExists: true, Delivery: Delivery{MergedPull: &MergedPull{7, new(uint32(0)), new("main"), true}, Target: new("main"), TargetMerged: true, InTarget: new(false), OwnCommits: new(uint32(2))}, Remote: Remote{PullsKnown: true}}
		r.change(&f)
		if got := DecideCleanup(f); !reflect.DeepEqual(got, r.want) {
			t.Errorf("row %d: %+v want %+v", i, got, r.want)
		}
	}
}
func TestUnsaved(t *testing.T) {
	u := Unsaved{1, 2}
	if (Unsaved{}).Words() != "" || u.Words() != "1 uncommitted paths and 2 unpushed commits" || u.WordsIfOverLimit(u) != "" || u.WordsIfOverLimit(Unsaved{1, 1}) != u.Words() {
		t.Fatal()
	}
}
