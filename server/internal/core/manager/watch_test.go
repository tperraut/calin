package manager

import (
	"fmt"
	"testing"
	"time"

	"calin/internal/core"
	"calin/internal/git"
	"calin/internal/proto"
)

func listedPull(n uint32, state proto.PullRequestState) proto.WorkPullRequest {
	return proto.WorkPullRequest{Number: n, State: state, URL: fmt.Sprintf("https://github.com/acme/api/pull/%d", n), Title: fmt.Sprintf("#%d", n), Checks: proto.CheckStateNone, Review: proto.ReviewStateNone, Repository: new("acme/api")}
}

func TestMissingRotation(t *testing.T) {
	r := newWorkBoard().repo("api")
	links := map[uint32]bool{}
	for n := uint32(1); n <= 52; n++ {
		links[n] = true
	}
	r.storeList(git.AllPullRequests, nil, links)
	for n := uint32(1); n <= 2; n++ {
		p := listedPull(n, proto.PullRequestStateOpen)
		r.storeDetails([]proto.WorkPullRequest{p})
	}
	first := r.nextMissing(links)
	equal(t, len(first), 50)
	for i, n := range first {
		equal(t, n, uint32(i+3))
	}
	equal(t, r.nextMissing(links)[:2], []uint32{1, 2})
	equal(t, r.nextMissing(links)[:2], []uint32{51, 52})
}

func TestPullLists(t *testing.T) {
	b := newWorkBoard()
	r := b.repo("api")
	open, merged, closed := proto.PullRequestStateOpen, proto.PullRequestStateMerged, proto.PullRequestStateClosed
	r.storeList(git.OpenPullRequests, []proto.WorkPullRequest{listedPull(5, open), listedPull(7, open)}, nil)
	r.storeList(git.AllPullRequests, []proto.WorkPullRequest{listedPull(5, merged), listedPull(8, open), listedPull(9, merged)}, nil)
	read, _ := r.pulls(git.OpenPullRequests, time.Minute)
	equal(t, len(read.items), 3)
	for i, p := range read.items {
		equal(t, p.RepoID, "api")
		equal(t, p.Number, []uint32{5, 7, 8}[i])
		equal(t, p.State, []proto.PullRequestState{merged, open, open}[i])
	}
	r.storeList(git.OpenPullRequests, []proto.WorkPullRequest{listedPull(6, open)}, nil)
	read, _ = r.pulls(git.OpenPullRequests, time.Minute)
	equal(t, read.items[0].Number, uint32(6))
	r.storeList(git.AllPullRequests, []proto.WorkPullRequest{listedPull(1, merged), listedPull(2, closed), listedPull(3, closed)}, nil)
	next := []proto.WorkPullRequest{listedPull(1, open), listedPull(2, open), listedPull(4, open)}
	next[0].UpdatedAt, next[1].UpdatedAt = 5, 5
	r.storeList(git.OpenPullRequests, next, nil)
	for _, state := range []git.PullRequestStates{git.AllPullRequests, git.OpenPullRequests} {
		list, _ := r.pulls(state, time.Minute)
		equal(t, list.items[0].State, merged)
		equal(t, list.items[1].State, open)
	}
	r.storeList(git.AllPullRequests, []proto.WorkPullRequest{listedPull(1, open), listedPull(2, closed)}, nil)
	last, _ := r.latestPulls()
	equal(t, len(last), 3)
	for i, n := range []uint32{2, 1, 4} {
		equal(t, last[i].Number, n)
		equal(t, last[i].State, map[uint32]proto.PullRequestState{1: merged, 2: open, 4: open}[n])
	}
	for n := uint32(5); n < 105; n++ {
		r.storeList(git.AllPullRequests, []proto.WorkPullRequest{listedPull(n, merged)}, nil)
	}
	last, _ = r.latestPulls()
	equal(t, len(last), 4)
}

func TestAnOldOpenPullOutlivesItsList(t *testing.T) {
	r := newWorkBoard().repo("api")
	open, all := git.OpenPullRequests, git.AllPullRequests
	r.storeList(open, []proto.WorkPullRequest{listedPull(1, proto.PullRequestStateOpen)}, nil)
	r.open.at = time.Now().Add(-time.Hour)
	var newest []proto.WorkPullRequest
	for n := range uint32(maxPullRequests) {
		newest = append(newest, listedPull(100+n, proto.PullRequestStateMerged))
	}
	r.storeList(all, newest, nil)
	_, ok := r.pulls(open, time.Minute)
	equal(t, ok, false)
	equal(t, r.pullsDue(open, time.Minute), true)
	kept, ok := r.pulls(open, keptForever)
	equal(t, ok, true)
	equal(t, kept.items[0].Number, uint32(1))
	r.open = nil
	_, ok = r.pulls(open, keptForever)
	equal(t, ok, true)

	r.storeList(all, newest[1:], nil)
	_, ok = r.pulls(open, time.Minute)
	equal(t, ok, true)
	equal(t, r.pullsDue(open, time.Minute), false)
}

func TestWatchedRepos(t *testing.T) {
	b := newWorkBoard()
	open, all := git.OpenPullRequests, git.AllPullRequests
	b.viewed("api", open)
	b.viewed("web", all)
	b.viewed("web", open)
	equal(t, b.watched(nil), map[string]git.PullRequestStates{"api": open, "web": all})
	equal(t, b.watched(map[string]bool{"api": true, "cli": true}), map[string]git.PullRequestStates{"api": all, "cli": all, "web": all})
	r := b.repo("api")
	equal(t, r.pullsDue(open, time.Minute), true)
	r.storeList(open, nil, nil)
	equal(t, r.pullsDue(open, time.Minute), false)
	equal(t, r.pullsDue(all, time.Minute), true)
	r.storeList(all, nil, nil)
	equal(t, r.pullsDue(all, time.Minute), false)
	equal(t, r.pullsDue(open, 0), true)
	equal(t, r.runsDue(time.Minute), true)
	r.storeRuns(nil)
	equal(t, r.runsDue(time.Minute), false)
	r.failed(time.Minute)
	equal(t, r.pullsDue(open, 0), false)
	equal(t, r.runsDue(0), false)
	r.storeList(open, nil, nil)
	equal(t, r.failures, 0)
	equal(t, r.runsDue(0), true)
}

func TestIssuesKeptPerList(t *testing.T) {
	b := newWorkBoard()
	r := b.repo("api")
	key := issueKey{proto.IssueStateOpen, false}
	r.storeIssues(key, issueRead{})
	_, ok := r.issues(key, nil, time.Minute)
	equal(t, ok, true)
	for _, other := range []issueKey{{proto.IssueStateOpen, true}, {proto.IssueStateClosed, false}} {
		_, ok = r.issues(other, nil, time.Minute)
		equal(t, ok, false)
	}
	_, ok = r.issues(key, &git.ProjectRef{Owner: "acme", Number: 3}, time.Minute)
	equal(t, ok, false)
	_, ok = r.issues(key, nil, 0)
	equal(t, ok, false)
	_, ok = b.repo("web").issues(key, nil, time.Minute)
	equal(t, ok, false)
}

func TestALinkedRepoIsWatchedUntilItsPullRequestIsOver(t *testing.T) {
	f, repo, id := issueSession(t)
	f.linkOpened(id, 1)
	board := f.m.board.repo(repo.ID)
	board.storeList(git.AllPullRequests, nil, nil)
	watched := func(want bool) {
		t.Helper()
		links, err := f.m.linkedRepos(f.ctx)
		check(t, err)
		equal(t, links[repo.ID], want)
	}
	watched(true)
	check(t, f.m.Stop(f.ctx, id))
	watched(true)
	check(t, f.m.SetArchived(f.ctx, id, true))
	watched(true)
	board.storeDetails([]proto.WorkPullRequest{listedPull(1, proto.PullRequestStateMerged)})
	watched(false)
	// Back in review, it may open another.
	check(t, f.m.SetArchived(f.ctx, id, false))
	watched(true)
}

func TestWatcherSkipsImported(t *testing.T) {
	f := newFixture(t).gitHubTree()
	p := f.root
	p.shell("gh pr create --fill", createdOutput)
	p.endTurn()
	equal(t, len(f.get(p.id).Links), 1)
	before := f.head(p.id)
	f.shutdown()
	writeFile(t, core.NewHome(f.dir).SessionDir(p.id), "imported.json", "{}")
	gh := newWorkGH(t)
	next := f.restart(options{config: gh.config})
	watched, err := next.m.linkedRepos(next.ctx)
	check(t, err)
	equal(t, len(watched), 0)
	next.m.watchWork(next.ctx)
	next.m.checkOpened(next.ctx)
	equal(t, len(gh.calls("")), 0)
	equal(t, next.head(p.id), before)
	equal(t, next.m.hasDriver(p.id), false)
}

func TestPollRetriesOpenedAndRefreshesWatchedRuns(t *testing.T) {
	gh := newWorkGH(t)
	f := gh.tree(20 * time.Millisecond)
	f.configure(proto.Settings{GithubRefreshMinutes: new(uint32(1))})
	f.pulls(git.OpenPullRequests, false)
	f.m.opened.owe(nowMS())
	eventually(t, "retry opened pulls", func() bool { return len(gh.calls(myPulls)) > 0 })
	eventually(t, "refresh CI", func() bool { return len(gh.calls("run list")) > 0 })
}

func TestWatcherBesideOpened(t *testing.T) {
	gh := newWorkGH(t)
	f := gh.tree(time.Hour)
	gh.set("wait", "")
	f.m.opened.owe(nowMS())
	f.m.wakeOpened()
	eventually(t, "look", func() bool { return len(gh.calls(myPulls)) > 0 })
	f.m.board.viewed(f.m.ListRepos()[0].ID, git.AllPullRequests)
	f.m.watchWork(f.ctx)
	equal(t, len(gh.calls("pr list")), 1)
	gh.clear("wait")
}

func TestRefreshAfterActionWaitsForPriorList(t *testing.T) {
	f := newFixture(t)
	api := askedRepo{repo: proto.Repo{ID: "api"}}
	r := f.m.board.repo("api")
	completedEarlierRead := func(time.Duration) (fetched[proto.PullRequestState], bool) {
		return fetched[proto.PullRequestState]{time.Now(), proto.PullRequestStateDraft}, true
	}
	read := func() (proto.PullRequestState, error) { return proto.PullRequestStateOpen, nil }
	list, err := workRead(f.m, api, &r.pullRead, true, completedEarlierRead, read)
	check(t, err)
	equal(t, list.items, proto.PullRequestStateOpen)
}
