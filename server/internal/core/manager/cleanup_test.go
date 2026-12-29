package manager

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"calin/internal/agents"
	"calin/internal/core"
	"calin/internal/core/workspace"
	"calin/internal/git"
	"calin/internal/proto"
)

type cleanupTask struct {
	*settled
	origin string
	listed []proto.WorkPullRequest
}

func cleanupFixture(t *testing.T) *cleanupTask {
	t.Helper()
	s := startSettled(t)
	origin := bareOrigin(t, s.clone)
	runGit(t, s.clone, "remote", "set-head", "origin", "main")
	return &cleanupTask{settled: s, origin: origin}
}

func bareOrigin(t *testing.T, clone string) string {
	t.Helper()
	origin := filepath.Join(t.TempDir(), filepath.Base(clone)+".git")
	check(t, os.Mkdir(origin, 0755))
	runGit(t, origin, "init", "-q", "--bare", "-b", "main")
	runGit(t, clone, "remote", "add", "origin", origin)
	runGit(t, clone, "push", "-q", "origin", "main")
	return origin
}

func (s *cleanupTask) merge() {
	s.t.Helper()
	runGit(s.t, s.clone, "merge", "-q", "--no-ff", "-m", "merge", *s.repo.Branch)
	runGit(s.t, s.clone, "push", "-q", "origin", "main")
}

func (s *cleanupTask) recordPull(state proto.PullRequestState) {
	s.t.Helper()
	s.append(s.id, &proto.EventPullRequestOpened{PullRequest: proto.PullRequest{SessionRepoID: s.repo.ID, Number: 7, URL: "https://github.com/o/api/pull/7", Title: "fix", State: state, Checks: proto.CheckStateNone, Review: proto.ReviewStateNone}})
}

func cleanupTargets(plan proto.CleanupPlan) []proto.CleanupTarget {
	var targets []proto.CleanupTarget
	for _, i := range plan.Items {
		targets = append(targets, proto.CleanupTarget{SessionID: i.SessionID, SessionRepoID: i.SessionRepoID, Branch: i.Branch, Worktree: i.Worktree, LocalTip: i.LocalTip, RemoteTip: i.RemoteTip, Uncommitted: i.Uncommitted, UnsavedCommits: i.UnsavedCommits})
	}
	return targets
}

func (s *cleanupTask) pulls(_ context.Context, id string) ([]proto.WorkPullRequest, bool) {
	return s.listed, id == s.repo.RepoID
}

func (s *cleanupTask) plan() proto.CleanupPlan {
	s.t.Helper()
	if s.listed != nil {
		batch, err := s.m.gather(s.ctx, &proto.CleanupScopeTask{SessionID: s.id}, s.pulls)
		check(s.t, err)
		return batch.plan()
	}
	plan, err := s.m.CleanupPlan(s.ctx, &s.id)
	check(s.t, err)
	return plan
}

func (s *cleanupTask) clean(plan proto.CleanupPlan, discard bool) proto.CleanupOutcome {
	s.t.Helper()
	request := proto.CleanupRequest{Scope: &proto.CleanupScopeTask{SessionID: s.id}, Items: cleanupTargets(plan), DiscardUnsaved: discard}
	if s.listed != nil {
		batch, err := s.m.gather(s.ctx, request.Scope, s.pulls)
		check(s.t, err)
		return s.m.applyCleanup(s.ctx, request, batch).Items[0]
	}
	result, err := s.m.CleanUp(s.ctx, request)
	check(s.t, err)
	return result.Items[0]
}

func (s *cleanupTask) archiveTask() { s.t.Helper(); check(s.t, s.archive(s.id, true)) }
func (s *cleanupTask) followUp() {
	s.t.Helper()
	check(s.t, s.archive(s.id, false))
	s.send(s.id, "continue")
}

func restartCleaned(t *testing.T, summary string, clean bool) string {
	t.Helper()
	s := cleanupFixture(t)
	if summary != "" {
		s.send(s.id, "prepare")
		s.agent.input(t)
		s.agent.event(t, idleText("handoff", summary))
		s.settleTurn(s.agent)
	}
	s.archiveTask()
	if clean {
		equal(t, s.clean(s.plan(), false).LocalDeleted, true)
	}
	s.fixture = s.restart(options{})
	s.followUp()
	params := s.fixture.agent().params
	equal(t, params.Resume, (*string)(nil))
	contains(t, params.Prompt, `"start"`)
	equal(t, strings.HasSuffix(params.Prompt, "continue"), true)
	equal(t, len(params.Prompt) <= 8192+len("continue"), true)
	return params.Prompt
}

func TestCleanupRecoveryHandoff(t *testing.T) {
	for _, clean := range []bool{true, false} {
		contains(t, restartCleaned(t, "Next, check the importer.", clean), "Calin checkpoint", "Next, check the importer.")
	}
}

func TestCleanupRecoveryNoResult(t *testing.T) {
	prompt := restartCleaned(t, "", true)
	equal(t, strings.Contains(prompt, "Calin checkpoint"), false)
	contains(t, prompt, "Review the current code and git history")
}

func TestCleanupRecoveryBudget(t *testing.T) {
	restartCleaned(t, strings.Repeat("Notes from the test. ", 365), true)
}

func TestCleanupContinueUsesDefault(t *testing.T) {
	s := cleanupFixture(t)
	commitFile(t, s.repo.Path, "fix.txt", "fix")
	s.merge()
	s.archiveTask()
	done := s.clean(s.plan(), false)
	equal(t, done.WorktreeRemoved && done.LocalDeleted, true)
	merged := runGit(t, s.clone, "rev-parse", "origin/main")
	runGit(t, s.clone, "switch", "-qc", "unrelated")
	commitFile(t, s.clone, "other.txt", "unrelated")
	s.followUp()
	equal(t, runGit(t, s.repo.Path, "branch", "--show-current"), *s.repo.Branch)
	equal(t, runGit(t, s.repo.Path, "rev-parse", "HEAD"), merged)
	equal(t, exists(filepath.Join(s.repo.Path, "fix.txt")), true)
	words := string(s.agent.input(t).(agents.UserMessage))
	contains(t, words, "handoff")
	equal(t, strings.HasSuffix(words, "continue"), true)
}

func TestCleanupDryRunKeepsOrigin(t *testing.T) {
	f := shippingWith(t, true, 0, nil)
	detail := f.reviewed("api")
	id, repo := detail.Session.ID, detail.Repos[0]
	commitAll(t, repo.Path, "fix")
	runGit(t, repo.Path, "push", "-q", "origin", *repo.Branch, *repo.Branch+":main")
	check(t, f.archive(id, true))
	plan, err := f.m.CleanupPlan(f.ctx, &id)
	check(t, err)
	item := plan.Items[0]
	equal(t, item.LocalTip, new(f.tip("api", *repo.Branch)))
	equal(t, item.RemoteKept, (*string)(nil))
	equal(t, item.RemoteTip, (*string)(nil))
}

func TestCleanupRechecksOpenPullBases(t *testing.T) {
	gh := newWorkGH(t)
	f := gh.page("api")
	s := &cleanupTask{settled: f.settledOn(f.m.ListRepos()[0])}
	s.archiveTask()
	before := s.plan()
	equal(t, before.AllMerged, true)
	pull := strings.Replace(ghPull(8, "OPEN"), "{", `{"baseRefName":"`+*s.repo.Branch+`",`, 1)
	gh.set("prs.json", "["+pull+"]")
	equal(t, len(f.pulls(git.AllPullRequests, true).Items), 1)
	equal(t, s.plan().Items[0].BranchKept, new("an open pull request targets it"))
	done := s.clean(before, true)
	equal(t, done.Refused != nil && s.hasBranch(s.clone) && exists(s.repo.Path), true)
}

func TestCleanupMergedTargetOnlyOnceArchived(t *testing.T) {
	s := cleanupFixture(t)
	runGit(t, s.clone, "branch", "review-base")
	tip := commitFile(t, s.repo.Path, "fix.txt", "fix")
	s.merge()
	changes := func(targets map[string]string) proto.RepoChanges {
		files, err := s.m.Files(s.ctx, s.id)
		check(t, err)
		list, err := files.Changes(s.ctx, targets)
		check(t, err)
		return list[0]
	}
	review := map[string]string{s.repo.ID: "review-base"}
	comparison := changes(review)
	equal(t, *comparison.Target, "review-base")
	equal(t, comparison.Files[0].Path, "fix.txt")
	plan := s.plan()
	equal(t, plan.AllMerged, true)
	equal(t, len(plan.Skipped), 0)
	item := plan.Items[0]
	equal(t, item.Worktree, true)
	equal(t, item.Merged, &proto.CleanupMergedTarget{Target: "main"})
	equal(t, *item.LocalTip, tip)
	equal(t, item.RemoteTip, (*string)(nil))
	equal(t, item.UnsavedCommits, uint32(0))
	equal(t, *s.clean(plan, false).Refused, "its task is not archived")
	equal(t, exists(s.repo.Path) && s.hasBranch(s.clone), true)
	s.archiveTask()
	before := s.head(s.id)
	done := s.clean(plan, false)
	equal(t, done, proto.CleanupOutcome{SessionID: s.id, SessionRepoID: s.repo.ID, Branch: *s.repo.Branch, WorktreeRemoved: true, LocalDeleted: true})
	equal(t, exists(s.repo.Path) || s.hasBranch(s.clone), false)
	wantLabels(t, s.log(s.id)[before:], "worktree_removed", "branch_deleted:"+*s.repo.Branch)
	for _, changed := range []proto.RepoChanges{changes(nil), changes(review)} {
		equal(t, changed.BranchDeleted, true)
		equal(t, len(changed.Files), 0)
	}
	_, err := s.m.RestoreWorktree(s.ctx, s.id, s.repo.ID)
	refused(t, err, core.Conflict, "")
	again := s.plan()
	equal(t, len(again.Items), 0)
	equal(t, again.AllMerged, false)
}

func (s *cleanupTask) pushedFix() string {
	s.t.Helper()
	head := commitFile(s.t, s.repo.Path, "fix.txt", "fix")
	runGit(s.t, s.repo.Path, "push", "-q", "origin", *s.repo.Branch)
	return head
}

func (s *cleanupTask) mergedPull() string {
	head := s.pushedFix()
	s.recordPull(proto.PullRequestStateMerged)
	s.listed = []proto.WorkPullRequest{{Number: 7, State: proto.PullRequestStateMerged, Branch: s.repo.Branch, Base: new("main"), HeadSHA: &head}}
	s.archiveTask()
	return head
}

func TestCleanupSquashMergeAtConfirmedCommits(t *testing.T) {
	s := cleanupFixture(t)
	head := s.mergedPull()
	plan := s.plan()
	item := plan.Items[0]
	equal(t, item.Merged, &proto.CleanupMergedPullRequest{Number: 7})
	equal(t, *item.RemoteTip, head)
	equal(t, item.LocalTip, item.RemoteTip)
	equal(t, item.UnsavedCommits, uint32(0))
	equal(t, item.RemoteKept, (*string)(nil))
	done := s.clean(plan, false)
	equal(t, done.Refused, (*string)(nil))
	equal(t, done.LocalDeleted && done.RemoteDeleted, true)
	equal(t, s.hasBranch(s.clone) || s.hasBranch(s.origin), false)
}

func TestCleanupCommitAfterMergeKeepsBothBranches(t *testing.T) {
	s := cleanupFixture(t)
	s.mergedPull()
	before := s.plan()
	commitFile(t, s.repo.Path, "late.txt", "late")
	runGit(t, s.repo.Path, "push", "-q", "origin", *s.repo.Branch)
	plan := s.plan()
	item := plan.Items[0]
	equal(t, *item.BranchKept, "not merged: 1 commit after pull request #7 was merged")
	equal(t, item.Merged == nil && item.LocalTip == nil && item.RemoteTip == nil && !plan.AllMerged, true)
	contains(t, *s.clean(before, true).Refused, "branch stays")
	equal(t, exists(s.repo.Path) && s.hasBranch(s.clone) && s.hasBranch(s.origin), true)
	done := s.clean(plan, false)
	equal(t, done.WorktreeRemoved && !done.LocalDeleted, true)
	equal(t, s.hasBranch(s.clone) && s.hasBranch(s.origin), true)
}

func TestCleanupMergeRequiresHeadMergedBaseAndNoOpenPull(t *testing.T) {
	s := cleanupFixture(t)
	head := s.pushedFix()
	runGit(t, s.clone, "branch", "feature", head)
	commitFile(t, s.clone, "other.txt", "on main")
	runGit(t, s.clone, "push", "-q", "origin", "main", "feature")
	s.archiveTask()
	merged := proto.WorkPullRequest{Number: 7, State: proto.PullRequestStateMerged, Branch: s.repo.Branch, Base: new("feature"), HeadSHA: &head}
	s.listed = []proto.WorkPullRequest{merged}
	equal(t, *s.plan().Items[0].BranchKept, "not merged: pull request #7 was merged into feature, which is not merged")
	merged.Base = new("main")
	s.listed = []proto.WorkPullRequest{merged, {Number: 8, State: proto.PullRequestStateOpen, Branch: s.repo.Branch, Base: new("main")}}
	equal(t, *s.plan().Items[0].BranchKept, "not merged: pull request #8 is still open")
	merged.HeadSHA = nil
	s.listed = []proto.WorkPullRequest{merged}
	const unknown = "not merged: pull request #7 is merged, but its last commit is not known here"
	equal(t, *s.plan().Items[0].BranchKept, unknown)
	fresh := cleanupFixture(t)
	fresh.pushedFix()
	fresh.recordPull(proto.PullRequestStateMerged)
	fresh.archiveTask()
	equal(t, *fresh.plan().Items[0].BranchKept, unknown)
	fresh.merge()
	item := fresh.plan().Items[0]
	equal(t, item.Merged, &proto.CleanupMergedTarget{Target: "main"})
	equal(t, item.RemoteTip, (*string)(nil))
	equal(t, *item.RemoteKept, "this repo's pull requests were not read since the server started")
}

func TestCleanupRemoteAheadKeepsBranch(t *testing.T) {
	s := cleanupFixture(t)
	runGit(t, s.repo.Path, "push", "-q", "origin", *s.repo.Branch)
	s.listed = []proto.WorkPullRequest{}
	other := t.TempDir()
	runGit(t, other, "clone", "-q", s.origin, ".")
	runGit(t, other, "config", "user.name", "Test")
	runGit(t, other, "config", "user.email", "test@calin.invalid")
	runGit(t, other, "switch", "-q", *s.repo.Branch)
	tip := commitFile(t, other, "theirs.txt", "theirs")
	runGit(t, other, "push", "-q", "origin", *s.repo.Branch)
	runGit(t, s.clone, "fetch", "-q", "origin")
	s.archiveTask()
	plan := s.plan()
	item := plan.Items[0]
	equal(t, item.Merged, &proto.CleanupMergedEmpty{})
	equal(t, item.RemoteTip, (*string)(nil))
	equal(t, *item.RemoteKept, "origin has commits this machine does not")
	done := s.clean(plan, false)
	equal(t, done.LocalDeleted && !done.RemoteDeleted, true)
	equal(t, runGit(t, s.origin, "rev-parse", "refs/heads/"+*s.repo.Branch), tip)
}

func TestCleanupNeverDiscardsNewWork(t *testing.T) {
	s := cleanupFixture(t)
	commitFile(t, s.repo.Path, "fix.txt", "fix")
	s.merge()
	s.archiveTask()
	plan := s.plan()
	equal(t, plan.Items[0].Uncommitted+plan.Items[0].UnsavedCommits, uint32(0))
	writeFile(t, s.repo.Path, "new.md", "new")
	equal(t, *s.clean(plan, true).Refused, "it holds unsaved work the dialog did not show: look at it again")
	equal(t, exists(filepath.Join(s.repo.Path, "new.md")), true)
	plan = s.plan()
	equal(t, plan.Items[0].Uncommitted, uint32(1))
	equal(t, s.clean(plan, true).WorktreeRemoved, true)
}

func TestCleanupConsentOnlyCoversTheConfirmedWorktreeAndTips(t *testing.T) {
	item := proto.CleanupItem{SessionID: "task", SessionRepoID: "api", Branch: "topic", Worktree: true, LocalTip: new("local"), RemoteTip: new("origin"), Uncommitted: 1, UnsavedCommits: 1}
	asked := cleanupTargets(proto.CleanupPlan{Items: []proto.CleanupItem{item}})[0]
	fresh := cleanupBatch{{item: item, archived: true}}
	discard, why := fresh.check(asked, true)
	equal(t, why, "")
	equal(t, discard, workspace.Unsaved{Uncommitted: 1, Commits: 1})
	for name, change := range map[string]func(*proto.CleanupItem){
		"branch":      func(i *proto.CleanupItem) { i.Branch = "other" },
		"worktree":    func(i *proto.CleanupItem) { i.Worktree = false; i.Merged = &proto.CleanupMergedEmpty{} },
		"local":       func(i *proto.CleanupItem) { i.LocalTip = new("later") },
		"remote":      func(i *proto.CleanupItem) { i.RemoteTip = new("later") },
		"uncommitted": func(i *proto.CleanupItem) { i.Uncommitted++ },
		"unpushed":    func(i *proto.CleanupItem) { i.UnsavedCommits++ },
	} {
		t.Run(name, func(t *testing.T) {
			now := item
			change(&now)
			fresh := cleanupBatch{{item: now, archived: true}}
			discard, why := fresh.check(asked, true)
			equal(t, discard, workspace.Unsaved{})
			contains(t, why, "look at it again")
		})
	}
}

func TestCleanupNamesAndKeepsAgentBranch(t *testing.T) {
	s := cleanupFixture(t)
	runGit(t, s.repo.Path, "switch", "-qc", "tp-own-work")
	tip := commitFile(t, s.repo.Path, "own.txt", "own")
	runGit(t, s.repo.Path, "push", "-q", "origin", "tp-own-work")
	s.archiveTask()
	plan := s.plan()
	equal(t, plan.Items[0].Merged, &proto.CleanupMergedEmpty{})
	equal(t, plan.Items[0].OtherBranch, &proto.CleanupOtherBranch{Branch: "tp-own-work", State: "not merged: its commits are not in main; on origin"})
	equal(t, plan.AllMerged, false)
	runGit(t, s.clone, "merge", "-q", "--no-ff", "-m", "merge", "origin/tp-own-work")
	runGit(t, s.clone, "push", "-q", "origin", "main")
	plan = s.plan()
	equal(t, plan.Items[0].OtherBranch, &proto.CleanupOtherBranch{Branch: "tp-own-work", Merged: true, State: "merged into main; on origin"})
	equal(t, plan.AllMerged, true)
	done := s.clean(plan, false)
	equal(t, done.WorktreeRemoved && done.LocalDeleted, true)
	equal(t, runGit(t, s.clone, "rev-parse", "tp-own-work"), tip)
}

func (s *cleanupTask) unused() proto.CleanupPlan {
	s.t.Helper()
	plan, err := s.m.CleanupPlan(s.ctx, nil)
	check(s.t, err)
	return plan
}

func TestCleanupSkipsActiveBeforeGit(t *testing.T) {
	s := cleanupFixture(t)
	check(t, os.Rename(s.clone, s.clone+"-moved"))
	unused := s.unused()
	equal(t, len(unused.Items), 0)
	equal(t, unused.Skipped[0].Reason, "its task is not archived")
	preview := s.plan()
	equal(t, len(preview.Items), 0)
	equal(t, preview.Skipped[0].Reason, "git could not read it")
}

func (s *cleanupTask) reclaim(plan proto.CleanupPlan) {
	s.t.Helper()
	result, err := s.m.CleanUp(s.ctx, proto.CleanupRequest{Scope: &proto.CleanupScopeUnused{}, Items: cleanupTargets(plan)})
	check(s.t, err)
	equal(s.t, result.Items, []proto.CleanupOutcome{{SessionID: s.id, SessionRepoID: s.repo.ID, Branch: *s.repo.Branch, WorktreeRemoved: true}})
	equal(s.t, exists(s.repo.Path), false)
}

func TestCleanupClosedPullKeepsBranch(t *testing.T) {
	s := cleanupFixture(t)
	s.pushedFix()
	s.recordPull(proto.PullRequestStateClosed)
	plan := s.plan()
	equal(t, plan.AllMerged, false)
	equal(t, *plan.Items[0].BranchKept, "not merged: pull request #7 was closed without merging")
	unused := s.unused()
	equal(t, len(unused.Items), 0)
	equal(t, unused.Skipped[0].Reason, "its task is not archived")
	s.archiveTask()
	unused = s.unused()
	item := unused.Items[0]
	equal(t, item.Worktree && item.Merged == nil && item.LocalTip == nil, true)
	s.reclaim(unused)
	equal(t, s.hasBranch(s.clone) && s.hasBranch(s.origin), true)
	left := s.unused()
	equal(t, len(left.Items), 0)
	contains(t, left.Skipped[0].Reason, "worktree already gone; branch kept")
}

func TestCleanupKeepsLocalCommits(t *testing.T) {
	s := cleanupFixture(t)
	tip := commitFile(t, s.repo.Path, "draft.txt", "local")
	s.archiveTask()
	plan := s.unused()
	item := plan.Items[0]
	equal(t, item.Worktree && item.BranchKept != nil && item.Merged == nil, true)
	equal(t, item.UnsavedCommits, uint32(0))
	s.reclaim(plan)
	equal(t, runGit(t, s.clone, "rev-parse", *s.repo.Branch), tip)
	equal(t, runGit(t, s.clone, "show", *s.repo.Branch+":draft.txt"), "content")
	s.followUp()
	equal(t, runGit(t, s.repo.Path, "rev-parse", "HEAD"), tip)
	s.agent.wantInput(t, agents.UserMessage("continue"))
}

func TestCleanupUncommittedNeedsConsent(t *testing.T) {
	s := cleanupFixture(t)
	s.archiveTask()
	plan := s.plan()
	equal(t, plan.Items[0].Merged, &proto.CleanupMergedEmpty{})
	equal(t, plan.AllMerged, true)
	writeFile(t, s.repo.Path, "notes.md", "draft")
	plan = s.plan()
	equal(t, plan.Items[0].Merged, nil)
	equal(t, plan.Items[0].Uncommitted, uint32(1))
	equal(t, *s.clean(plan, false).Refused, "it holds 1 uncommitted paths: confirm again to discard them")
	equal(t, exists(s.repo.Path), true)
	done := s.clean(plan, true)
	equal(t, done.WorktreeRemoved && !done.LocalDeleted && s.hasBranch(s.clone), true)
}

func TestCleanupProtectsSharedBranchAndFolder(t *testing.T) {
	for _, kind := range []string{"active", "imported branch", "imported branch of the clone under another id", "imported folder", "live folder", "archived live folder"} {
		t.Run(kind, func(t *testing.T) {
			s := cleanupFixture(t)
			commitFile(t, s.repo.Path, "fix.txt", "fix")
			s.merge()
			s.archiveTask()
			before := s.plan()
			other := s.session("other", "mock")
			s.until(other, 0, proto.SessionStatusReview)
			borrowed := s.repo
			borrowed.ID, borrowed.SessionID, borrowed.Primary = "borrowed", other, false
			folder := strings.HasSuffix(kind, "folder")
			if folder {
				borrowed.Branch = nil
				borrowed.Mode = proto.RepoModeLive
			} else {
				borrowed.Path = t.TempDir()
			}
			if strings.HasSuffix(kind, "another id") {
				borrowed.RepoID, borrowed.Path = "elsewhere", filepath.Join(s.clone, git.WorktreesDir, "gone")
			}
			s.append(other, &proto.EventRepoAttached{Repo: borrowed})
			if kind == "archived live folder" {
				s.append(other, &proto.EventSessionArchived{Archived: true})
			}
			if strings.HasPrefix(kind, "imported") {
				s.append(other, &proto.EventSessionArchived{Archived: true})
				writeFile(t, s.m.store.Home().SessionDir(other), "imported.json", "{}")
				s.fixture = s.restart(options{})
			}
			plan := s.plan()
			if folder {
				equal(t, len(plan.Items), 0)
				equal(t, len(plan.Skipped), 1)
			} else {
				equal(t, *plan.Items[0].BranchKept, "a task that is not archived uses it")
			}
			equal(t, plan.AllMerged, false)
			refused := s.clean(before, true)
			if kind == "active" {
				equal(t, *refused.Refused, "the branch stays: a task that is not archived uses it")
			}
			equal(t, refused.Refused != nil && exists(s.repo.Path) && s.hasBranch(s.clone), true)
		})
	}
}

func TestCleanupIncludesMergedChild(t *testing.T) {
	f := newTree(t)
	root := f.get(f.root.id).Repos[0]
	commitFile(t, root.Path, "root.txt", "root")
	child := f.dispatch("Write docs")
	docs := f.get(child.id).Repos[0]
	commitFile(t, docs.Path, "docs.txt", "docs")
	child.endLastTurn()
	f.untilLabel(f.root.id, 0, "message_received:report")
	runGit(t, root.Path, "merge", "-q", "--no-edit", *docs.Branch)
	f.root.endTurn()
	f.root.message()
	f.root.endLastTurn()
	f.append(f.root.id, &proto.EventPullRequestOpened{PullRequest: proto.PullRequest{SessionRepoID: root.ID, Number: 9, URL: "https://github.com/o/api/pull/9", Title: "root", State: proto.PullRequestStateMerged, Checks: proto.CheckStateNone, Review: proto.ReviewStateNone}})
	tip := runGit(t, root.Path, "rev-parse", "HEAD")
	listed := []proto.WorkPullRequest{{Number: 9, State: proto.PullRequestStateMerged, Branch: root.Branch, Base: new("main"), HeadSHA: &tip}}
	pulls := func(context.Context, string) ([]proto.WorkPullRequest, bool) { return listed, true }
	batch, err := f.m.gather(f.ctx, &proto.CleanupScopeTask{SessionID: child.id}, pulls)
	check(t, err)
	plan := batch.plan()
	equal(t, plan.Items[0].Merged, &proto.CleanupMergedPullRequest{Number: 9})
	equal(t, plan.Items[1].Merged, &proto.CleanupMergedParent{})
	equal(t, plan.AllMerged, true)
	equal(t, plan.Items[1].UnsavedCommits, uint32(0))
	listed = append(listed, proto.WorkPullRequest{Number: 10, State: proto.PullRequestStateClosed, Branch: docs.Branch})
	withPull, err := f.m.gather(f.ctx, &proto.CleanupScopeTask{SessionID: child.id}, pulls)
	check(t, err)
	equal(t, withPull.plan().Items[1].BranchKept, new("not merged: pull request #10 was closed without merging"))
	listed = listed[:1]
	check(t, f.archive(f.root.id, true))
	request := proto.CleanupRequest{Scope: &proto.CleanupScopeTask{SessionID: f.root.id}, Items: cleanupTargets(plan), DiscardUnsaved: true}
	fresh, err := f.m.gather(f.ctx, request.Scope, pulls)
	check(t, err)
	done := f.m.applyCleanup(f.ctx, request, fresh)
	equal(t, len(done.Items), 2)
	for _, item := range done.Items {
		equal(t, item.Refused == nil && item.WorktreeRemoved && item.LocalDeleted, true)
	}
	equal(t, exists(root.Path) || exists(docs.Path), false)
}

func TestCleanupFinalCheckCountsDetachedCommits(t *testing.T) {
	s := cleanupFixture(t)
	runGit(t, s.repo.Path, "checkout", "-q", "--detach")
	commitFile(t, s.repo.Path, "lost.txt", "on no branch")
	writeFile(t, s.repo.Path, "notes.txt", "uncommitted")
	remove := func(limit workspace.Unsaved) error {
		return s.m.tell(s.ctx, s.id, func(d *driver) error { return d.removeWorktree(s.repo.ID, limit, true) })
	}
	refusedSaying(t, remove(workspace.Unsaved{Uncommitted: 1}), core.Conflict, "1 unpushed commits")
	equal(t, exists(s.repo.Path), true)
	check(t, remove(workspace.Unsaved{Uncommitted: 1, Commits: 1}))
	equal(t, exists(s.repo.Path), false)
}

func TestCleanupRefusesImportedTask(t *testing.T) {
	s := cleanupFixture(t)
	s.archiveTask()
	plan := s.plan()
	s.shutdown()
	writeFile(t, s.m.store.Home().SessionDir(s.id), "imported.json", "{}")
	s.fixture = s.restart(options{})
	before := content(t, s.repo.Path)
	equal(t, len(s.unused().Items), 0)
	_, err := s.m.CleanUp(s.ctx, proto.CleanupRequest{Scope: &proto.CleanupScopeTask{SessionID: s.id}, Items: cleanupTargets(plan), DiscardUnsaved: true})
	refused(t, err, core.Conflict, refusedImported)
	sameContent(t, before, content(t, s.repo.Path))
	equal(t, s.hasBranch(s.clone), true)
}
