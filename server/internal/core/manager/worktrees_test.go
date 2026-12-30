package manager

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"calin/internal/agents"
	"calin/internal/core"
	"calin/internal/proto"
)

// settled is a session on the puppet runner with `api` as its worktree, in review.
type settled struct {
	*fixture
	id    string
	repo  proto.SessionRepo
	clone string
	agent *puppetAgent
}

func startSettled(t *testing.T) *settled {
	f := newFixture(t)
	return f.settledOn(f.register(t.TempDir(), "api"))
}

func (f *fixture) settledOn(api proto.Repo) *settled {
	f.t.Helper()
	id := f.createIn("start", attach(api))
	agent := f.agent()
	f.settleTurn(agent)
	return &settled{fixture: f, id: id, repo: f.get(id).Repos[0], clone: api.Path, agent: agent}
}

func (s *settled) remove(discardUnsaved, deleteAttachments bool) string {
	s.t.Helper()
	return s.removeWorktree(s.id, s.repo.ID, discardUnsaved, deleteAttachments)
}

func (f *fixture) worktrees() []proto.WorktreeInfo {
	f.t.Helper()
	listed, err := f.m.Worktrees(f.ctx)
	check(f.t, err)
	return listed
}

func commitAll(t *testing.T, dir, message string) {
	t.Helper()
	runGit(t, dir, "add", "-A")
	runGit(t, dir, "commit", "-q", "-m", message)
}

func TestWorktreesListNewestFirst(t *testing.T) {
	f := newFixture(t)
	api := f.register(t.TempDir(), "api")
	var ids []string
	for range 3 {
		one := f.settledOn(api)
		check(t, f.m.SetArchived(f.ctx, one.id, true))
		one.agent.obeyStop(t)
		ids = append(ids, one.id)
	}
	var listed []string
	for _, one := range f.worktrees() {
		listed = append(listed, one.SessionID)
	}
	plan, err := f.m.CleanupPlan(f.ctx, nil)
	check(t, err)
	var planned []string
	for _, item := range plan.Items {
		planned = append(planned, item.SessionID)
	}
	equal(t, planned, ids)
	slices.Reverse(ids)
	equal(t, listed, ids)
}

func TestWorktreeReadsOverlapWithASharedLimitAndReturnInInputOrder(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := &Manager{worktreeSlots: make(chan struct{}, worktreeReads)}
		inputs := []int{0, 1, 2, 3, 4, 5, 6, 7}
		var active, peak atomic.Int32
		read := func(index int) (int, error) {
			now := active.Add(1)
			for seen := peak.Load(); now > seen && !peak.CompareAndSwap(seen, now); seen = peak.Load() {
			}
			// By the bubble's clock, so every read that may run does: the first ones end last.
			time.Sleep(time.Duration(len(inputs)-index) * time.Second)
			active.Add(-1)
			return index, nil
		}
		asking := func() <-chan []int {
			answer := make(chan []int, 1)
			go func() {
				found, err := readWorktrees(m, inputs, read)
				if err != nil {
					t.Error(err)
				}
				answer <- found
			}()
			return answer
		}
		a, b := asking(), asking()
		equal(t, <-a, inputs)
		equal(t, <-b, inputs)
		equal(t, peak.Load(), int32(worktreeReads))
	})
}

func TestAWorktreeIsListedAndRemovedOnlyWhenNothingIsLostOrTheUserSaysSo(t *testing.T) {
	s := startSettled(t)
	worktree := s.repo.Path
	writeFile(t, worktree, "notes.md", "draft\n")

	listed := s.worktrees()
	equal(t, len(listed), 1)
	one := listed[0]
	equal(t, one.SessionID, s.id)
	equal(t, one.RepoName, "api")
	equal(t, one.Uncommitted, uint32(1))
	equal(t, one.Unpushed, uint32(0))
	equal(t, len(one.PullRequests), 0)
	// The size is measured in the background: unknown at first, then known.
	eventually(t, "the size is known", func() bool {
		size := s.worktrees()[0].SizeBytes
		return size != nil && *size > 0
	})

	// Unsaved work refuses the removal, and says what it would lose.
	wantIn(t, s.remove(false, false), "1 uncommitted paths")
	equal(t, exists(worktree), true)

	// Committed on the branch, then removed: the branch stays, the diff reads from it.
	commitAll(t, worktree, "notes")
	wantIn(t, s.remove(false, false), "1 unpushed commits")
	before := s.headOf(s.id)
	equal(t, s.remove(true, false), "")
	equal(t, exists(worktree), false)
	s.events(s.id, before, isLabel("worktree_removed"))
	equal(t, len(s.worktrees()), 0)
	changes := s.changes(s.id)
	equal(t, len(changes[0].Files), 1)
	equal(t, changes[0].Files[0].Path, "notes.md")
	equal(t, s.diff(s.id, s.repo.ID, "notes.md").New, new("draft\n"))
	// Twice is refused: it is gone already.
	wantIn(t, s.remove(true, false), "already gone")

	// Recreated on the same branch, with the commit in it.
	back, err := s.m.RestoreWorktree(s.ctx, s.id, s.repo.ID)
	check(t, err)
	equal(t, back.Path, s.repo.Path)
	equal(t, readBack(t, worktree, "notes.md"), "draft\n")
	_, err = s.m.RestoreWorktree(s.ctx, s.id, s.repo.ID)
	refused(t, err, core.Conflict, "")
}

func TestABusySessionKeepsItsWorktreeAndAMessageBringsADeletedOneBack(t *testing.T) {
	s := startSettled(t)
	worktree := s.repo.Path
	staged, err := s.m.StageAttachment("a.txt", []byte("a"))
	check(t, err)
	_, err = s.m.SendMessage(s.ctx, s.id, "go", []string{staged.ID}, nil)
	check(t, err)
	s.agent.input(t)
	// Running: refused.
	wantIn(t, s.remove(true, false), "running")
	equal(t, exists(worktree), true)
	s.settleTurn(s.agent)

	// Removed with the session's attachments.
	equal(t, len(s.attachments(s.id)), 1)
	equal(t, s.remove(true, true), "")
	equal(t, exists(worktree), false)
	equal(t, len(s.attachments(s.id)), 0)

	// The next message recreates it before the turn.
	s.send(s.id, "again")
	equal(t, exists(filepath.Join(worktree, ".git")), true)
	events := s.events(s.id, 0, isLabel("worktree_restored"))
	equal(t, slices.Contains(labels(events), "attachments_deleted:"+staged.ID), true)
	s.agent.wantInput(t, agents.UserMessage("again"))
}

func TestAWorktreeListsThePullRequestsLinkedToItsSessionWithTheirLastKnownState(t *testing.T) {
	s := startSettled(t)
	detail := s.get(s.id)
	link := func(number uint32, repoID string, origin proto.LinkOrigin) proto.WorkLink {
		return proto.WorkLink{
			SessionID: s.id,
			RepoID:    repoID,
			Kind:      proto.WorkKindPullRequest,
			Number:    number,
			URL:       fmt.Sprintf("https://github.com/o/api/pull/%d", number),
			Title:     fmt.Sprintf("linked %d", number),
			Origin:    origin,
			Branch:    s.repo.Branch,
			LinkedAt:  5,
		}
	}
	detail.Links = []proto.WorkLink{
		link(7, s.repo.RepoID, proto.LinkOriginBranch),
		link(8, s.repo.RepoID, proto.LinkOriginUser),
		// Another repo's pull request is not this worktree's.
		link(9, "other", proto.LinkOriginUser),
	}
	seen := proto.WorkPullRequest{
		RepoID:    s.repo.RepoID,
		Number:    7,
		Title:     "Merged upstream",
		State:     proto.PullRequestStateMerged,
		UpdatedAt: 42,
		URL:       "https://github.com/o/api/pull/7",
		Checks:    proto.CheckStatePassing,
		Review:    proto.ReviewStateApproved,
	}
	equal(t, pullRequestsOf(detail, &s.repo, []proto.WorkPullRequest{seen}), []proto.PullRequest{
		{
			SessionRepoID: s.repo.ID,
			Number:        7,
			URL:           "https://github.com/o/api/pull/7",
			Title:         "Merged upstream",
			State:         proto.PullRequestStateMerged,
			Checks:        proto.CheckStatePassing,
			Review:        proto.ReviewStateApproved,
			UpdatedAt:     42,
		},
		// Nothing known about it yet: open, so never "safe to delete" on a guess.
		{
			SessionRepoID: s.repo.ID,
			Number:        8,
			URL:           "https://github.com/o/api/pull/8",
			Title:         "linked 8",
			State:         proto.PullRequestStateOpen,
			Checks:        proto.CheckStateNone,
			Review:        proto.ReviewStateNone,
			UpdatedAt:     5,
		},
	})
}

func TestChangesAreMeasuredAgainstTheBranchAPullRequestWouldTarget(t *testing.T) {
	s := startSettled(t)
	worktree := s.repo.Path
	paths := func(changes []proto.RepoChanges) []string {
		var paths []string
		for _, file := range changes[0].Files {
			paths = append(paths, file.Path)
		}
		return paths
	}

	// No remote: the commit the session started from, and no target to name.
	writeFile(t, worktree, "notes.md", "draft\n")
	commitAll(t, worktree, "notes")
	before := s.changes(s.id)
	equal(t, before[0].Target, (*string)(nil))
	equal(t, before[0].BaseRef, s.repo.BaseRef)
	equal(t, paths(before), []string{"notes.md"})

	// A remote, and the target branch moves on without the session.
	runGit(t, s.clone, "remote", "add", "origin", "https://example.invalid/api.git")
	writeFile(t, s.clone, "theirs.md", "landed\n")
	commitAll(t, s.clone, "landed")
	runGit(t, s.clone, "update-ref", "refs/remotes/origin/main", "main")
	runGit(t, worktree, "rebase", "-q", "main")
	writeFile(t, worktree, "notes.md", "draft\nmore\n")

	after := s.changes(s.id)
	equal(t, after[0].Target, new("main"))
	equal(t, after[0].PullRequest == nil, true)
	equal(t, paths(after), []string{"notes.md"})
	equal(t, []uint32{after[0].Added, after[0].Removed}, []uint32{2, 0})
	// The diff of a file is read against the same commit.
	diff := s.diff(s.id, s.repo.ID, "notes.md")
	equal(t, diff.Old, (*string)(nil))
	equal(t, diff.New, new("draft\nmore\n"))
}

func TestASessionOwnsItsFolderInTheRepoAndOneMadeBeforeInTheDataDirectory(t *testing.T) {
	dir := t.TempDir()
	work, clone := filepath.Join(dir, "sessions/s1/work"), filepath.Join(dir, "cocon")
	made, old := filepath.Join(clone, ".worktrees/fix-s1"), filepath.Join(work, "cocon")
	for _, path := range []string{made, old} {
		check(t, os.MkdirAll(path, 0o755))
		if !ownFolder(path, work, clone, "s1") {
			t.Errorf("%s is the session's", path)
		}
	}
	// Not Calin's: the checkout itself, a folder nested deeper, elsewhere. Another session's folder
	// in the same repo is not this one's.
	theirs := filepath.Join(clone, ".worktrees/fix-s2")
	check(t, os.MkdirAll(theirs, 0o755))
	// A link there is never followed to what it points to, whatever its name.
	linked, named := filepath.Join(clone, ".worktrees/linked"), filepath.Join(clone, ".worktrees/linked-s1")
	check(t, os.Symlink(dir, linked))
	check(t, os.Symlink(dir, named))
	for _, path := range []string{clone, filepath.Join(made, "src"), theirs, filepath.Join(dir, "elsewhere"), linked, named} {
		if ownFolder(path, work, clone, "s1") {
			t.Errorf("%s is not the session's", path)
		}
	}
}

func TestALiveTailKeepsTheEndOfWhatCameAndEmptiesWhenTaken(t *testing.T) {
	var tail liveTail
	equal(t, len(tail), 0)
	tail.push([]byte("one\n"))
	tail.push([]byte(strings.Repeat("x", liveCap)))
	equal(t, tail.take(), strings.Repeat("x", liveCap))
	equal(t, len(tail), 0)
}
