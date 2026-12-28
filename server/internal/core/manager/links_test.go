package manager

import (
	"context"
	"fmt"
	"testing"
	"time"

	"calin/internal/core"
	"calin/internal/core/store"
	"calin/internal/proto"
)

func itemRef(repo proto.Repo, kind proto.WorkKind, n uint32) proto.WorkRef {
	return proto.WorkRef{RepoID: repo.ID, Kind: kind, Number: n}
}

func issueSession(t *testing.T) (*fixture, proto.Repo, string) {
	f := dryFixture(t)
	api := f.register(t.TempDir(), "api")
	r := request("Fix it", "")
	r.Issue = &proto.FromIssue{RepoID: api.ID, Number: 4}
	id := f.create(r).Session.ID
	f.until(id, 0, proto.SessionStatusReview)
	return f, api, id
}

func (f *fixture) recordPull(id string, number uint32, state proto.PullRequestState) proto.PullRequest {
	f.t.Helper()
	repo := f.get(id).Repos[0]
	p := proto.PullRequest{SessionRepoID: repo.ID, Number: number, Title: "Fix it", URL: fmt.Sprintf("https://example.invalid/%s/pull/%d", repo.Name, number), State: state, Checks: proto.CheckStateNone, Review: proto.ReviewStateNone, UpdatedAt: nowMS()}
	check(f.t, f.m.tell(f.ctx, id, func(d *driver) error { return d.record(&proto.EventPullRequestOpened{PullRequest: p}) }))
	return p
}

func TestLinksAfterReindex(t *testing.T) {
	f, api, id := issueSession(t)
	web := f.register(t.TempDir(), "web")
	issue := itemRef(web, proto.WorkKindIssue, 3)
	linked, err := f.m.Link(f.ctx, id, issue)
	check(t, err)
	equal(t, linked.URL, "https://example.invalid/web/issues/3")
	_, err = f.m.Link(f.ctx, id, itemRef(api, proto.WorkKindPullRequest, 5))
	check(t, err)
	f.recordPull(id, 1, proto.PullRequestStateDraft)
	links := f.get(id).Links
	equal(t, len(links), 4)
	for i, l := range links {
		equal(t, l.Origin, []proto.LinkOrigin{proto.LinkOriginStartedFrom, proto.LinkOriginUser, proto.LinkOriginUser, proto.LinkOriginOpened}[i])
		equal(t, l.Number, []uint32{4, 3, 5, 1}[i])
		equal(t, l.Kind == proto.WorkKindIssue, i < 2)
	}
	equal(t, links[3].RepoID, api.ID)
	startsWith(t, *links[3].Branch, "calin/")
	prs, err := f.m.store.RecordedPullRequests(f.ctx, api.ID)
	check(t, err)
	equal(t, len(prs), 1)
	equal(t, prs[0].SessionID, id)
	equal(t, prs[0].PullRequest.Number, uint32(1))
	equal(t, prs[0].Branch, links[3].Branch)
	for _, filter := range []store.LinkFilter{{RepoID: &web.ID}, {RepoID: &web.ID, Number: &issue.Number, Kind: &issue.Kind}} {
		got, err := f.m.Links(f.ctx, filter)
		check(t, err)
		equal(t, got, []proto.WorkLink{linked})
	}
	f.shutdown()
	rebuilt, err := reindexed(t, f.dir).Session(f.ctx, id)
	check(t, err)
	equal(t, rebuilt.Links, links)
}

func (f *fixture) upserts() *store.Live[store.Feed] {
	_, feed, err := f.m.store.SubscribeSessions(f.ctx)
	check(f.t, err)
	f.t.Cleanup(feed.Close)
	return feed
}

func nextUpdate(t *testing.T, feed *store.Live[store.Feed]) store.Feed {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	event, err := feed.Next(ctx)
	check(t, err)
	return event
}

func TestLinkAndUnlink(t *testing.T) {
	f, api, id := issueSession(t)
	two := itemRef(api, proto.WorkKindIssue, 2)
	own := itemRef(api, proto.WorkKindIssue, 4)
	feed := f.upserts()
	head := f.head(id)
	link, err := f.m.Link(f.ctx, id, two)
	check(t, err)
	announced := nextUpdate(t, feed).Session
	listed, err := f.m.List(f.ctx)
	check(t, err)
	for _, s := range []proto.Session{*announced, listed[0], f.get(id).Session} {
		equal(t, s.LinkedIssues, []proto.LinkedIssue{{RepoID: api.ID, Number: 2, Title: "Sample issue: document the release steps"}})
	}
	for _, item := range []proto.WorkRef{two, own} {
		_, err = f.m.Link(f.ctx, id, item)
		refused(t, err, core.Conflict, "")
	}
	refused(t, f.m.Unlink(f.ctx, id, own), core.Conflict, "issue #4 is where the session comes from or what it delivered, and stays linked")
	check(t, f.m.Unlink(f.ctx, id, two))
	equal(t, len(f.get(id).Session.LinkedIssues), 0)
	refused(t, f.m.Unlink(f.ctx, id, two), core.Missing, "the session is not linked to issue #2")
	_, err = f.m.Link(f.ctx, id, two)
	check(t, err)
	equal(t, link.Origin, proto.LinkOriginUser)
	equal(t, len(f.get(id).Links), 2)
	wantLabels(t, f.log(id)[head:], "work_linked", "work_unlinked", "work_linked")
}

func TestManualPullLink(t *testing.T) {
	f, api, id := issueSession(t)
	f.recordPull(id, 1, proto.PullRequestStateDraft)
	five := itemRef(api, proto.WorkKindPullRequest, 5)
	feed := f.upserts()
	_, err := f.m.Link(f.ctx, id, five)
	check(t, err)
	row := nextUpdate(t, feed).Session
	equal(t, row.LinkedPullRequests, []proto.WorkRef{five})
	equal(t, len(row.PullRequests), 1)
	equal(t, len(row.LinkedIssues), 0)
	listed, err := f.m.List(f.ctx)
	check(t, err)
	equal(t, listed[0].LinkedPullRequests, row.LinkedPullRequests)
	pulls := f.cards(id)
	equal(t, len(pulls), 2)
	equal(t, pulls[1].Number, uint32(5))
	equal(t, pulls[1].Checks, proto.CheckStateFailing)
	equal(t, pulls[1].Sessions[0].Origin, proto.LinkOriginUser)
	check(t, f.m.Unlink(f.ctx, id, five))
	equal(t, len(f.cards(id)), 1)
	equal(t, len(f.get(id).Session.LinkedPullRequests), 0)
}

func TestAgentReviewLink(t *testing.T) {
	f := dryFixture(t)
	f.m.SetToolEndpoint(nobodyListening(t))
	web := f.register(t.TempDir(), "web")
	id := f.session("Review", "")
	events := f.until(id, 0, proto.SessionStatusReview)
	agent := core.AgentRef{SessionID: id, AgentID: leadIn(t, events)}
	numbered := ReviewTarget{Repo: "web", Number: 5}
	_, err := f.m.AgentLinkPullRequest(f.ctx, core.AgentRef{SessionID: id, AgentID: "not-the-lead"}, numbered)
	refused(t, err, core.Conflict, "the lead is no longer running")
	for _, bad := range []ReviewTarget{{URL: "https://github.com/Sample-Org/web/issues/5"}, {Repo: "web"}, {Repo: "web", Number: 5, URL: "https://github.com/Sample-Org/web/pull/5"}} {
		_, err = f.m.AgentLinkPullRequest(f.ctx, agent, bad)
		refused(t, err, core.Invalid, "")
	}
	var first proto.WorkLink
	done := async(func() error {
		var err error
		first, err = f.m.AgentLinkPullRequest(f.ctx, agent, ReviewTarget{URL: "https://github.com/Sample-Org/web/pull/5"})
		return err
	})
	link, err := f.m.AgentLinkPullRequest(f.ctx, agent, numbered)
	check(t, err)
	check(t, finish(t, done))
	equal(t, first, link)
	equal(t, link.Origin, proto.LinkOriginUser)
	equal(t, link.URL, "https://example.invalid/web/pull/5")
	equal(t, link.Title, "Sample pull request: bump the dependencies")
	five := itemRef(web, proto.WorkKindPullRequest, 5)
	d := f.get(id)
	equal(t, d.Session.LinkedPullRequests, []proto.WorkRef{five})
	equal(t, len(d.Session.PullRequests)+len(d.Repos), 0)
	equal(t, d.Links, []proto.WorkLink{link})
	again, err := f.m.AgentLinkPullRequest(f.ctx, agent, ReviewTarget{Repo: "sample-org/web", Number: 5})
	check(t, err)
	equal(t, again, link)
	_, err = f.m.Link(f.ctx, id, five)
	refused(t, err, core.Conflict, "")
	added := f.log(id)[len(events):]
	wantLabels(t, added, "work_linked")
	equal(t, added[0].AgentID, &agent.AgentID)
	pulls := f.cards(id)
	equal(t, len(pulls), 1)
	equal(t, pulls[0].Number, uint32(5))
	equal(t, pulls[0].Checks, proto.CheckStateFailing)
	equal(t, pulls[0].Sessions[0].Origin, proto.LinkOriginUser)
	check(t, f.m.Unlink(f.ctx, id, five))
	equal(t, len(f.cards(id)), 0)
	equal(t, len(f.get(id).Links), 0)
}

func TestInvalidLink(t *testing.T) {
	f, api, id := issueSession(t)
	_, err := f.m.Link(f.ctx, "nope", itemRef(api, proto.WorkKindIssue, 4))
	refused(t, err, core.NotFound, "")
	for _, bad := range []proto.WorkRef{itemRef(api, proto.WorkKindIssue, 99), itemRef(api, proto.WorkKindPullRequest, 99), {RepoID: "nope", Kind: proto.WorkKindIssue, Number: 1}} {
		_, err := f.m.Link(f.ctx, id, bad)
		refused(t, err, core.Invalid, "")
	}
}

func TestBranchLink(t *testing.T) {
	f, api, id := issueSession(t)
	branch := *f.get(id).Repos[0].Branch
	seen := seenPullRequest{api.ID, 42, "https://example.invalid/api/pull/42", "Opened on GitHub", branch}
	for _, want := range []int{1, 0} {
		got, err := f.m.linkByBranch(f.ctx, seen)
		check(t, err)
		equal(t, got, want)
	}
	other := seen
	other.branch = "someone/else"
	other.number++
	got, err := f.m.linkByBranch(f.ctx, other)
	check(t, err)
	equal(t, got, 0)
	links, err := f.m.Links(f.ctx, store.LinkFilter{Branch: &branch})
	check(t, err)
	equal(t, len(links), 1)
	equal(t, links[0].Origin, proto.LinkOriginBranch)
	equal(t, links[0].Branch, &branch)
	equal(t, links[0].SessionID, id)
	check(t, f.m.Unlink(f.ctx, id, itemRef(api, proto.WorkKindPullRequest, 42)))
	f.shutdown()
	writeFile(t, core.NewHome(f.dir).SessionDir(id), "imported.json", "{}")
	gh := newWorkGH(t)
	f = f.restart(options{config: gh.config})
	got, err = f.m.linkByBranch(f.ctx, seen)
	check(t, err)
	equal(t, got, 0)
	_, err = f.m.Link(f.ctx, id, itemRef(api, proto.WorkKindPullRequest, 5))
	refused(t, err, core.Conflict, "")
	refused(t, f.m.Unlink(f.ctx, id, itemRef(api, proto.WorkKindIssue, 4)), core.Conflict, "")
	equal(t, len(f.get(id).Links), 1)
	equal(t, f.m.hasDriver(id), false)
	equal(t, len(gh.calls("")), 0)
}

func TestQueuedLinkOwnsItsArguments(t *testing.T) {
	f, repo, id := issueSession(t)
	before := f.log(id)
	agent, cause, branch := leadIn(t, before), before[len(before)-1].ID, "branch"
	link := proto.WorkLink{SessionID: id, RepoID: repo.ID, Kind: proto.WorkKindPullRequest, Number: 5, URL: listedPull(5, proto.PullRequestStateOpen).URL, Title: "title", Origin: proto.LinkOriginOpened, Branch: &branch, LinkedAt: nowMS()}
	release := make(chan struct{})
	check(t, f.m.notify(id, "hold driver", func(*driver) error { <-release; return nil }))
	ctx, cancel := context.WithCancel(f.ctx)
	cancel()
	_, err := f.m.recordLink(ctx, link, &agent, &cause)
	agent, cause, branch = "reused", "reused", "reused"
	close(release)
	equal(t, err, context.Canceled)
	events := f.untilLabel(id, uint64(len(before)), "work_linked")
	wantLabels(t, events, "work_linked")
	equal(t, *events[0].AgentID, leadIn(t, before))
	equal(t, *events[0].ParentID, before[len(before)-1].ID)
	equal(t, *events[0].Body.(*proto.EventWorkLinked).Link.Branch, "branch")
}

func TestImportedGitHubMethods(t *testing.T) {
	f, repo, id := issueSession(t)
	linked := itemRef(repo, proto.WorkKindPullRequest, 5)
	_, err := f.m.Link(f.ctx, id, linked)
	check(t, err)
	impact, err := f.m.StartImpactReport(f.ctx, repo.ID, 6, nil)
	check(t, err)
	reportID := impact.Session.ID
	f.until(reportID, 0, proto.SessionStatusReview)
	agent := core.AgentRef{SessionID: id, AgentID: leadIn(t, f.log(id))}
	head, reportHead := f.head(id), f.head(reportID)
	f.shutdown()
	for _, s := range []string{id, reportID} {
		writeFile(t, core.NewHome(f.dir).SessionDir(s), "imported.json", "{}")
	}
	gh := newWorkGH(t)
	f = f.restart(options{config: gh.config})
	const reason = "this task was imported from the Rust server: it can only be read here"
	_, err = f.m.AgentLinkPullRequest(f.ctx, agent, ReviewTarget{Repo: "api", Number: 6})
	refused(t, err, core.Conflict, reason)
	_, err = f.m.Link(f.ctx, id, itemRef(repo, proto.WorkKindPullRequest, 6))
	refused(t, err, core.Conflict, reason)
	refused(t, f.m.Unlink(f.ctx, id, linked), core.Conflict, reason)
	_, err = f.m.SendFailingCI(f.ctx, repo.ID, 5, &id)
	refused(t, err, core.Conflict, reason)
	links, err := f.m.Links(f.ctx, store.LinkFilter{SessionID: &id})
	check(t, err)
	equal(t, len(links), 2)
	equal(t, f.cards(id)[0].Number, uint32(5))
	report, err := f.m.ImpactReport(f.ctx, reportID)
	check(t, err)
	equal(t, report.Number, uint32(6))
	equal(t, f.head(id), head)
	equal(t, f.head(reportID), reportHead)
	equal(t, f.m.hasDriver(id) || f.m.hasDriver(reportID), false)
	equal(t, len(gh.calls("")), 0)
}
