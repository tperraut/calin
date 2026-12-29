package manager

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"calin/internal/core"
	"calin/internal/git"
	"calin/internal/proto"
)

func (f *fixture) prDetail(id string, n uint32) proto.PullRequestDetail {
	f.t.Helper()
	detail, err := f.m.PullRequestDetail(f.ctx, id, n)
	check(f.t, err)
	return detail
}

func TestReviewersAndBranches(t *testing.T) {
	for _, s := range []string{"octocat", "mona-lisa", "a1", "acme/core", "acme/web_team.v2"} {
		equal(t, isReviewer(s), true)
	}
	for _, s := range []string{"", "-x", "x-", "a b", "a;b", "acme/", "/core", "--admin", strings.Repeat("x", 40), "a/b/c"} {
		equal(t, isReviewer(s), false)
	}
	check(t, sharedBranch("fix/x", new("main"), new("main")))
	check(t, sharedBranch("fix/x", nil, nil))
	for _, branch := range []string{"main", "release"} {
		refused(t, sharedBranch(branch, new("release"), new("main")), core.Conflict, "")
	}
}

func TestWorkActions(t *testing.T) {
	f, repo, _ := issueSession(t)
	id := repo.ID
	m, ctx := f.m, f.ctx
	comment, err := m.Comment(ctx, id, proto.WorkKindPullRequest, 5, "  Looks **good**  ")
	check(t, err)
	equal(t, comment.Body, "Looks **good**")
	equal(t, f.prDetail(id, 5).Comments[1], comment)
	for _, s := range []string{"", "   ", strings.Repeat("é", 65537)} {
		_, err = m.Comment(ctx, id, proto.WorkKindIssue, 4, s)
		refused(t, err, core.Invalid, "")
	}
	_, err = m.Comment(ctx, id, proto.WorkKindIssue, 99, "x")
	refused(t, err, core.Missing, "")
	for _, s := range []string{"@octocat", " @copilot ", "@octocat"} {
		check(t, m.RequestReview(ctx, id, 5, s))
	}
	equal(t, f.prDetail(id, 5).ReviewRequests, []string{"sample-reviewer", "octocat", "@copilot"})
	for _, s := range []string{"--admin", "@copilot x", "@copilot/", "copilot;x"} {
		refused(t, m.RequestReview(ctx, id, 5, s), core.Invalid, "")
	}
	head := *f.prDetail(id, 6).HeadSHA
	merge := func(n uint32, sha *string) error {
		return m.Merge(ctx, id, 6, proto.MergeRequest{Method: proto.MergeMethodSquash, Confirm: n, HeadSHA: sha})
	}
	refused(t, merge(6, &head), core.Conflict, "")
	check(t, m.MarkReady(ctx, id, 6))
	refused(t, m.MarkReady(ctx, id, 6), core.Conflict, "")
	refused(t, merge(5, &head), core.Invalid, "")
	for _, sha := range []*string{nil, new("HEAD"), new(strings.ToUpper(head)), new(head[:12]), new("--admin")} {
		refused(t, merge(6, sha), core.Invalid, "")
	}
	refused(t, merge(6, new(strings.Repeat("f", 40))), core.Conflict, "")
	check(t, merge(6, &head))
	equal(t, f.prDetail(id, 6).PullRequest.State, proto.PullRequestStateMerged)
	check(t, m.SetIssueState(ctx, id, 4, proto.IssueStateClosed))
	closed, err := m.WorkIssues(ctx, &id, proto.IssueStateClosed, false, false)
	check(t, err)
	equal(t, closed.Items[1].Issue.Number, uint32(4))
	equal(t, *closed.Items[1].Issue.StateReason, proto.IssueStateReasonCompleted)
	runs, err := m.WorkRuns(ctx, &id, false)
	check(t, err)
	equal(t, runs.Items[2].State, proto.RunStateFailure)
	check(t, m.RerunFailed(ctx, id, runs.Items[2].ID))
	runs, err = m.WorkRuns(ctx, &id, false)
	check(t, err)
	equal(t, runs.Items[2].State, proto.RunStateQueued)
}

func TestReadyOutsideList(t *testing.T) {
	gh := newWorkGH(t)
	f := gh.page("api")
	draft := strings.Replace(ghPull(5, "OPEN"), "false", "true", 1)
	gh.set("prs.json", "["+draft+"]")
	gh.set("pr-5.json", draft)
	gh.set("ready.json", ghPull(5, "OPEN"))
	equal(t, f.pulls(git.OpenPullRequests, false).Items[0].State, proto.PullRequestStateDraft)
	gh.set("prs.json", "[]")
	check(t, f.m.MarkReady(f.ctx, f.m.ListRepos()[0].ID, 5))
	equal(t, f.pulls(git.OpenPullRequests, false).Items[0].State, proto.PullRequestStateOpen)
	equal(t, len(gh.calls("pr view")), 2)
	equal(t, len(gh.calls("pr ready")), 1)
}

func TestMergeOnce(t *testing.T) {
	gh := newWorkGH(t)
	f := gh.page("api")
	sha := strings.Repeat("a", 40)
	gh.set("pr-5.json", strings.Replace(ghPull(5, "OPEN"), "{", `{"headRefOid":"`+sha+`",`, 1))
	gh.set("merged.json", ghPull(5, "MERGED"))
	id := f.m.ListRepos()[0].ID
	merge := func(ctx context.Context, s string) error {
		return f.m.Merge(ctx, id, 5, proto.MergeRequest{Method: proto.MergeMethodRebase, Confirm: 5, HeadSHA: &s})
	}
	refused(t, merge(f.ctx, strings.Repeat("b", 40)), core.Conflict, "")
	equal(t, len(gh.calls("pr merge")), 0)
	gh.set("block-merge", "")
	ctx, cancel := context.WithCancel(f.ctx)
	defer cancel()
	done := async(func() error { return merge(ctx, sha) })
	eventually(t, "merge", func() bool { return len(gh.calls("pr merge")) > 0 })
	cancel()
	gh.clear("block-merge")
	check(t, finish(t, done))
	equal(t, gh.calls("pr merge"), []string{"api|pr merge 5 --rebase --match-head-commit=" + sha})
	equal(t, f.prDetail(id, 5).PullRequest.State, proto.PullRequestStateMerged)
}

func TestADryMergeNeedsNoReadableClone(t *testing.T) {
	f := dryFixture(t)
	repo := f.register(t.TempDir(), "api")
	check(t, f.m.MarkReady(f.ctx, repo.ID, 6))
	check(t, os.RemoveAll(filepath.Join(repo.Path, ".git")))
	check(t, f.m.Merge(f.ctx, repo.ID, 6, proto.MergeRequest{Method: proto.MergeMethodSquash, Confirm: 6, HeadSHA: f.prDetail(repo.ID, 6).HeadSHA}))
	equal(t, f.prDetail(repo.ID, 6).PullRequest.State, proto.PullRequestStateMerged)
}

func TestFailingCI(t *testing.T) {
	f := dryFixture(t)
	repo := f.register(t.TempDir(), "api")
	id := repo.ID
	sent, err := f.m.SendFailingCI(f.ctx, id, 5, nil)
	check(t, err)
	equal(t, sent.Started, true)
	f.until(sent.SessionID, 0, proto.SessionStatusReview)
	d := f.get(sent.SessionID)
	equal(t, *d.Repos[0].Branch, "sample/bump-dependencies")
	wantParts(t, d.Session.Prompt, "ci / test", "panicked")
	equal(t, slices.ContainsFunc(d.Links, func(l proto.WorkLink) bool { return l.Number == 5 }), true)
	again, err := f.m.SendFailingCI(f.ctx, id, 5, nil)
	check(t, err)
	equal(t, again.Started, false)
	equal(t, again.SessionID, sent.SessionID)
	_, err = f.m.SendFailingCI(f.ctx, id, 5, new("nope"))
	refused(t, err, core.Invalid, "")
	_, err = f.m.SendFailingCI(f.ctx, id, 6, nil)
	refused(t, err, core.Conflict, "")
	review := proto.PullRequestSessionRequest{Preset: proto.PullRequestPresetReview}
	started, err := f.m.SessionFromPullRequest(f.ctx, id, 6, review)
	check(t, err)
	f.until(started.Session.ID, 0, proto.SessionStatusReview)
	d = f.get(started.Session.ID)
	equal(t, *d.Repos[0].Branch, "sample/dark-theme")
	equal(t, strings.HasPrefix(d.Session.Title, "Review #6"), true)
	_, err = f.m.SessionFromPullRequest(f.ctx, id, 7, review)
	refused(t, err, core.Conflict, "")
}

func TestFailingCISkipsImported(t *testing.T) {
	f, api, first := issueSession(t)
	second := f.session("Second", "")
	f.until(second, 0, proto.SessionStatusReview)
	for _, id := range []string{first, second} {
		_, err := f.m.Link(f.ctx, id, itemRef(api, proto.WorkKindPullRequest, 5))
		check(t, err)
	}
	head := f.head(second)
	f.shutdown()
	writeFile(t, core.NewHome(f.dir).SessionDir(second), "imported.json", "{}")
	next := f.restart(options{dryRun: true})
	_, err := next.m.SendFailingCI(next.ctx, api.ID, 5, &second)
	refused(t, err, core.Conflict, "")
	sent, err := next.m.SendFailingCI(next.ctx, api.ID, 5, nil)
	check(t, err)
	equal(t, sent.SessionID, first)
	equal(t, next.head(second), head)
	equal(t, next.m.hasDriver(second), false)
}

func TestActionObserved(t *testing.T) {
	for _, shipping := range []bool{false, true} {
		t.Run(map[bool]string{true: "shipping", false: "review"}[shipping], func(t *testing.T) {
			f, api, first := issueSession(t)
			f.recordPull(first, 1, proto.PullRequestStateDraft)
			id, n := first, uint32(1)
			if shipping {
				req := request("Review from preview", "")
				req.Repos = []proto.AttachRepoRequest{attach(api)}
				id = f.create(req).Session.ID
				f.until(id, 0, proto.SessionStatusReview)
				n = 2
				f.recordPull(id, n, proto.PullRequestStateDraft)
				for _, who := range []string{first, id} {
					check(t, f.m.tell(f.ctx, who, func(d *driver) error { return d.settle(proto.SessionStatusShipping) }))
				}
			}
			head := f.head(id)
			check(t, f.m.MarkReady(f.ctx, api.ID, n))
			f.stepOver(id)
			equal(t, f.get(id).PullRequests[0].State, proto.PullRequestStateOpen)
			check(t, f.m.Merge(f.ctx, api.ID, n, proto.MergeRequest{Method: proto.MergeMethodSquash, Confirm: n, HeadSHA: f.prDetail(api.ID, n).HeadSHA}))
			f.stepOver(id)
			d := f.get(id)
			equal(t, d.PullRequests[0].State, proto.PullRequestStateMerged)
			equal(t, d.Session.PullRequests[0].State, proto.PullRequestStateMerged)
			if shipping {
				equal(t, d.Session.Status, proto.SessionStatusDone)
				check(t, f.m.SetArchived(f.ctx, id, true))
				equal(t, f.get(id).Session.Archived, true)
				card := f.cards(id)[0]
				equal(t, card.State, proto.PullRequestStateMerged)
				equal(t, card.Unread == nil, true)
				equal(t, f.get(first).Session.Status, proto.SessionStatusShipping)
				equal(t, f.get(first).PullRequests[0].State, proto.PullRequestStateDraft)
			} else {
				wantLabels(t, f.log(id)[head:], "pull_request_updated", "pull_request_updated")
				equal(t, d.Session.Status, proto.SessionStatusReview)
			}
		})
	}
}
