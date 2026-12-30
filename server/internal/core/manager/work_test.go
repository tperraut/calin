package manager

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"calin/internal/core"
	"calin/internal/core/store"
	"calin/internal/git"
	"calin/internal/proto"
)

func (gh workGH) page(names ...string) *fixture {
	gh.rate(4000, 3600)
	gh.mine(false)
	f := gh.start()
	clones := f.t.TempDir()
	for _, name := range names {
		f.registerGitHub(clones, name)
	}
	return f
}

func (gh workGH) rate(n, seconds int) {
	reset := time.Now().Unix() + int64(seconds)
	gh.set("rate_limit.json", fmt.Sprintf(`{"resources":{"core":{"limit":5000,"remaining":5000,"reset":%d},"graphql":{"limit":5000,"remaining":%d,"reset":%d}}}`, reset, n, reset))
}

func (gh workGH) mine(more bool, names ...string) {
	var nodes []string
	for i, name := range names {
		nodes = append(nodes, fmt.Sprintf(`{"number":%d,"title":"Issue %d","state":"OPEN","url":"https://github.com/%s/issues/%d","updatedAt":"2026-11-20T08:30:00Z","repository":{"nameWithOwner":%q},"projectItems":{"nodes":[{"project":{"number":3,"owner":{"login":"acme"}},"sprint":{"title":"Sprint 25","startDate":"2026-12-07"}}]}}`, i+1, i+1, name, i+1, name))
	}
	gh.set("mine.json", fmt.Sprintf(`{"data":{"search":{"pageInfo":{"hasNextPage":%t},"nodes":[%s]}}}`, more, strings.Join(nodes, ",")))
}

func ghIssue(repo string, n int) string {
	return fmt.Sprintf(`{"number":%d,"title":"Issue %d","state":"OPEN","labels":[],"author":{"login":"octocat"},"updatedAt":"2026-11-20T08:30:00Z","url":"https://github.com/acme/%s/issues/%d","body":""}`, n, n, repo, n)
}

func ghPull(n int, state string) string {
	return fmt.Sprintf(`{"number":%d,"title":"Pull %d","state":%q,"isDraft":false,"author":{"login":"octocat"},"updatedAt":"2026-11-20T08:30:00Z","url":"https://github.com/acme/api/pull/%d","headRefName":"branch-%d","isCrossRepository":false}`, n, n, state, n, n)
}

func (gh workGH) fifty(first int) {
	var nodes []string
	for i := range 50 {
		nodes = append(nodes, ghPull(first+i, "OPEN"))
	}
	gh.set("prs.json", "["+strings.Join(nodes, ",")+"]")
}

func (f *fixture) openIssues(mine, fresh bool) proto.WorkIssues {
	f.t.Helper()
	issues, err := f.m.WorkIssues(f.ctx, nil, proto.IssueStateOpen, mine, fresh)
	check(f.t, err)
	return issues
}

func (f *fixture) pulls(states git.PullRequestStates, fresh bool) proto.WorkPullRequests {
	f.t.Helper()
	list, err := f.m.WorkPullRequests(f.ctx, nil, states, fresh)
	check(f.t, err)
	return list
}

func (f *fixture) ageWork(by time.Duration) {
	b := &f.m.budget
	b.mu.Lock()
	for _, limit := range []*ratePause{b.pause, b.stretch} {
		if limit != nil {
			limit.until = limit.until.Add(-by)
		}
	}
	if !b.checked.IsZero() {
		b.checked = b.checked.Add(-by)
	}
	b.mu.Unlock()
	for _, repo := range f.m.ListRepos() {
		r := f.m.board.repo(repo.ID)
		r.mu.Lock()
		for _, list := range []*fetched[[]uint32]{r.open, r.all} {
			if list != nil {
				list.at = list.at.Add(-by)
			}
		}
		for _, list := range r.issueLists {
			list.at = list.at.Add(-by)
		}
		if r.runs != nil {
			r.runs.at = r.runs.at.Add(-by)
		}
		r.mu.Unlock()
	}
}

func TestIssueCaching(t *testing.T) {
	gh := newWorkGH(t)
	f := gh.page("api", "web")
	gh.set("issues-api.json", "["+ghIssue("api", 1)+"]")
	first := f.openIssues(false, false)
	equal(t, len(first.Items), 1)
	equal(t, *first.Viewer, "octocat")
	equal(t, f.openIssues(false, false).Items, first.Items)
	equal(t, len(gh.calls("issue list")), 2)
	f.ageWork(4 * time.Minute)
	f.openIssues(false, false)
	equal(t, len(gh.calls("issue list")), 2)
	f.ageWork(2 * time.Minute)
	f.openIssues(false, false)
	equal(t, len(gh.calls("issue list")), 4)
	f.openIssues(false, true)
	equal(t, len(gh.calls("issue list")), 6)
	_, err := f.m.WorkIssues(f.ctx, nil, proto.IssueStateClosed, false, false)
	check(t, err)
	equal(t, len(gh.calls("issue list")), 8)
	equal(t, len(gh.calls("api user")), 1)
}

func TestKeepingFloor(t *testing.T) {
	gh := newWorkGH(t)
	f := gh.page("api", "web")
	f.configure(proto.Settings{GithubRefreshMinutes: new(uint32(0))})
	equal(t, f.m.keepFor(), 2*time.Minute)
	for range 3 {
		f.openIssues(false, false)
		f.pulls(git.OpenPullRequests, false)
	}
	equal(t, len(gh.calls("pr list")), 2)
	f.ageWork(time.Minute)
	f.openIssues(false, false)
	equal(t, len(gh.calls("issue list")), 2)
	f.ageWork(2 * time.Minute)
	f.openIssues(false, false)
	equal(t, len(gh.calls("issue list")), 4)
	f.m.watchWork(f.ctx)
	equal(t, len(gh.calls("pr list")), 2)
}

func TestMineSearch(t *testing.T) {
	gh := newWorkGH(t)
	f := gh.page("api", "web", "empty")
	f.configure(proto.Settings{GithubProject: new("acme/3")})
	gh.mine(false, "acme/api", "acme/web", "acme/elsewhere", "Acme/Api")
	list := f.openIssues(true, false)
	equal(t, len(list.Problems), 0)
	equal(t, *list.ProjectFields, true)
	equal(t, len(list.Items), 3)
	for _, v := range list.Items {
		equal(t, v.Issue.Number == 3, false)
		equal(t, v.Sprint.Title, "Sprint 25")
	}
	f.openIssues(true, false)
	equal(t, len(gh.calls("issue list")), 0)
	calls := gh.calls("api graphql")
	equal(t, len(calls), 1)
	equal(t, strings.Contains(calls[0], "assignee:@me") && strings.Contains(calls[0], "projectItems"), true)
	f.openIssues(false, false)
	equal(t, len(gh.calls("issue list")), 3)
}

func TestMoreThanOnePage(t *testing.T) {
	gh := newWorkGH(t)
	f := gh.page("api", "web")
	gh.mine(true, "acme/api")
	gh.set("mine-web.json", "["+ghIssue("web", 7)+"]")
	list := f.openIssues(true, false)
	equal(t, len(list.Items), 1)
	equal(t, list.Items[0].Issue.Number, uint32(7))
	calls := gh.calls("issue list")
	equal(t, len(calls), 2)
	for _, call := range calls {
		equal(t, strings.Contains(call, "--assignee=@me"), true)
	}
}

func TestMyIssuesAreFreshInEachCloneOfARepo(t *testing.T) {
	gh := newWorkGH(t)
	f := gh.page("api")
	copied := gitRepo(t, t.TempDir(), "copy")
	runGit(t, copied, "remote", "add", "origin", "git@github.com:acme/api.git")
	_, err := f.m.RegisterRepo(f.ctx, proto.RegisterRepoRequest{Path: copied})
	check(t, err)
	gh.mine(false, "acme/api")
	equal(t, len(f.openIssues(true, false).Items), 2)
	gh.mine(false)
	equal(t, len(f.openIssues(true, true).Items), 0)
	equal(t, len(gh.calls("issue list")), 0)
}

func TestThirtyFiveRepos(t *testing.T) {
	gh := newWorkGH(t)
	var names []string
	for i := range 35 {
		names = append(names, fmt.Sprintf("repo%d", i))
	}
	f := gh.page(names...)
	gh.mine(false, "acme/repo0", "acme/repo34")
	f.openIssues(true, false)
	for range 20 {
		f.ageWork(30 * time.Second)
		equal(t, len(f.openIssues(true, false).Items), 2)
	}
	equal(t, len(gh.calls("api graphql")), 3)
	equal(t, len(gh.calls("issue list")), 0)
	f.openIssues(false, false)
	equal(t, len(gh.calls("issue list")), 35)
	equal(t, len(gh.calls("api graphql")), 3)
}

func TestWorkRateLimit(t *testing.T) {
	gh := newWorkGH(t)
	f := gh.page("api", "web")
	gh.set("issues-api.json", "["+ghIssue("api", 1)+","+ghIssue("api", 2)+"]")
	kept := f.openIssues(false, false)
	equal(t, len(kept.Items), 2)
	equal(t, kept.GithubLimit == nil, true)
	gh.set("limit", "GraphQL: API rate limit already exceeded for user ID 1.")
	gh.rate(0, 3600)
	limited := f.openIssues(false, true)
	equal(t, limited.Items, kept.Items)
	limit := limited.GithubLimit
	equal(t, limit.Reached, true)
	equal(t, *limit.Remaining, uint32(0))
	equal(t, *limit.Limit, uint32(5000))
	wait := limit.ResumesAt - nowMS()
	equal(t, wait >= 3600000 && wait <= 3620000, true)
	equal(t, len(gh.calls("api rate_limit")), 2)
	gh.clear("limit")
	spent := len(gh.calls(""))
	equal(t, f.openIssues(false, true).Items, kept.Items)
	pulls := f.pulls(git.OpenPullRequests, true)
	equal(t, len(pulls.Items)+len(pulls.Problems), 0)
	equal(t, pulls.GithubLimit.Reached, true)
	runs, err := f.m.WorkRuns(f.ctx, nil, true)
	check(t, err)
	equal(t, len(runs.Problems), 0)
	equal(t, runs.GithubLimit.Reached, true)
	mine := f.openIssues(true, true)
	equal(t, len(mine.Problems), 0)
	equal(t, mine.GithubLimit.Reached, true)
	_, _, err = f.m.GitHubAttachment(f.ctx, attachmentUUID)
	refused(t, err, core.Missing, "")
	equal(t, len(gh.calls("")), spent)
	gh.rate(4900, 3600)
	f.ageWork(3700 * time.Second)
	equal(t, f.openIssues(false, false).GithubLimit == nil, true)
	equal(t, len(gh.calls("")) > spent, true)
}

func TestUnknownRateWindow(t *testing.T) {
	gh := newWorkGH(t)
	f := gh.page("api", "web")
	gh.set("limit", "You have exceeded a secondary rate limit.")
	gh.set("rate-fail", "")
	pulls := f.pulls(git.OpenPullRequests, false)
	limit := pulls.GithubLimit
	equal(t, limit.Reached && limit.Remaining == nil, true)
	equal(t, len(pulls.Problems), 0)
	wait := limit.ResumesAt - nowMS()
	equal(t, wait >= 840000 && wait <= 900000, true)
}

func TestWorkReserve(t *testing.T) {
	gh := newWorkGH(t)
	f := gh.page("api", "web")
	gh.rate(100, 1800)
	first := f.openIssues(false, false)
	equal(t, first.GithubLimit.Reached, false)
	equal(t, *first.GithubLimit.Remaining, uint32(100))
	equal(t, len(gh.calls("issue list")), 2)
	f.openIssues(false, true)
	equal(t, len(gh.calls("issue list")), 4)
	equal(t, len(gh.calls("api rate_limit")), 1)
	f.ageWork(8 * time.Minute)
	equal(t, f.openIssues(false, false).GithubLimit.Reached, false)
	equal(t, len(gh.calls("issue list")), 4)
	gh.rate(4900, 3600)
	f.ageWork(30 * time.Minute)
	equal(t, f.openIssues(false, false).GithubLimit == nil, true)
	equal(t, len(gh.calls("issue list")), 6)
	equal(t, len(gh.calls("api rate_limit")), 2)
}

func TestWorkFailures(t *testing.T) {
	gh := newWorkGH(t)
	f := gh.page("api", "web")
	gh.set("issues-api.json", "["+ghIssue("api", 1)+"]")
	gh.set("fail-web", "HTTP 502: Bad Gateway")
	list := f.openIssues(false, false)
	equal(t, len(list.Items), 1)
	equal(t, len(list.Problems), 1)
	problem := list.Problems[0]
	equal(t, problem.Name, "web")
	equal(t, !strings.HasPrefix(problem.Problem, "web: ") && strings.Contains(problem.Problem, "502"), true)
	equal(t, list.GithubLimit == nil, true)
	err := fromGitHub(&git.IOError{Context: "running git config", Err: syscall.EMFILE})
	equal(t, core.IsKind(err, core.Git), true)
	equal(t, strings.Contains(err.Error(), "Too many open files") && !strings.Contains(err.Error(), "GitHub could not be asked"), true)
}

func TestAFailedReadKeepsTheRows(t *testing.T) {
	gh := newWorkGH(t)
	f := gh.page("api", "web")
	gh.set("prs.json", "["+ghPull(7, "OPEN")+"]")
	gh.set("issues-web.json", "["+ghIssue("web", 1)+"]")
	issues, pulls := f.openIssues(false, false), f.pulls(git.OpenPullRequests, false)
	equal(t, len(pulls.Items), 2)
	equal(t, len(pulls.Problems), 0)
	f.ageWork(time.Hour)

	gh.set("fail-web", "HTTP 502: Bad Gateway")
	failed := f.openIssues(false, false)
	equal(t, failed.Items, issues.Items)
	equal(t, len(failed.Problems), 1)
	equal(t, *failed.Problems[0].KeptAt, failed.UpdatedAt)
	equal(t, nowMS()-failed.UpdatedAt >= time.Hour.Milliseconds(), true)
	equal(t, *failed.NextReadAt >= failed.UpdatedAt+time.Hour.Milliseconds(), true)

	gh.set("unsigned", "")
	f.m.githubStatus.mu.Lock()
	f.m.githubStatus.readAt = time.Time{}
	f.m.githubStatus.mu.Unlock()
	refusedPulls := f.pulls(git.OpenPullRequests, true)
	equal(t, len(refusedPulls.Items), 2)
	equal(t, len(refusedPulls.Problems), 2)
	contains(t, refusedPulls.Problems[0].Problem, "GitHub cannot be asked: ")
}

func TestAFailedViewerReadKeepsTheLogin(t *testing.T) {
	gh := newWorkGH(t)
	f := gh.page("api")
	equal(t, *f.openIssues(false, false).Viewer, "octocat")
	gh.set("user-fail", "HTTP 502: Bad Gateway")
	f.m.board.viewer.at = time.Now().Add(-time.Hour)
	equal(t, *f.openIssues(false, false).Viewer, "octocat")
}

func TestAFailedSearchKeepsMyIssuesAndTheirFields(t *testing.T) {
	gh := newWorkGH(t)
	f := gh.page("api")
	f.configure(proto.Settings{GithubProject: new("acme/3")})
	gh.mine(false, "acme/api")
	before := f.openIssues(true, false)
	equal(t, before.Items[0].Sprint.Title, "Sprint 25")
	gh.clear("mine.json")
	after := f.openIssues(true, true)
	equal(t, after.Items, before.Items)
	equal(t, *after.ProjectFields, true)
	equal(t, len(after.Problems), 1)
	equal(t, *after.Problems[0].KeptAt, after.UpdatedAt)
}

func TestEveryOpenItemIsAskedFor(t *testing.T) {
	gh := newWorkGH(t)
	f := gh.page("api")
	f.openIssues(false, false)
	f.pulls(git.OpenPullRequests, false)
	f.pulls(git.AllPullRequests, false)
	equal(t, strings.Contains(gh.calls("issue list")[0], "--limit=1000"), true)
	equal(t, strings.Contains(gh.calls("pr list")[0], "--limit=1000"), true)
	equal(t, strings.Contains(gh.calls("pr list")[1], "--limit=50"), true)
}

func TestNextRead(t *testing.T) {
	gh := newWorkGH(t)
	f := gh.page("api")
	now := nowMS()
	minute := time.Minute.Milliseconds()
	next := func(at int64, limit *proto.GithubLimit) int64 { return (*f.m.nextRead(at, limit, false) - now) / 1000 }
	equal(t, next(now, nil), int64(300))
	equal(t, next(now, &proto.GithubLimit{Reached: true, ResumesAt: now + 30*minute}), int64(1800))
	equal(t, next(now, &proto.GithubLimit{ResumesAt: now + 30*minute}), int64(900))
	equal(t, next(now, &proto.GithubLimit{ResumesAt: now + 4*minute}), int64(300))
	equal(t, next(now-60*minute, nil), int64(0))
}

func TestWorkParallel(t *testing.T) {
	gh := newWorkGH(t)
	var names []string
	for n := range 12 {
		names = append(names, fmt.Sprintf("repo%d", n))
	}
	f := gh.page(names...)
	gh.set("block-list", "")
	done := async(func() error { _, err := f.m.WorkPullRequests(f.ctx, nil, git.OpenPullRequests, false); return err })
	eventually(t, "four parallel reads", func() bool { return len(gh.calls("pr list")) >= 4 })
	equal(t, len(gh.calls("pr list")), 4)
	equal(t, cap(f.m.githubSlots), 4)
	gh.clear("block-list")
	check(t, finish(t, done))
	equal(t, len(gh.calls("pr list")), 12)
}

func TestSharePullRead(t *testing.T) {
	gh := newWorkGH(t)
	f := gh.page("api")
	gh.set("prs.json", "["+ghPull(7, "OPEN")+"]")
	gh.set("block-list", "")
	ctx, cancel := context.WithCancel(f.ctx)
	defer cancel()
	first := async(func() error { _, err := f.m.WorkPullRequests(ctx, nil, git.OpenPullRequests, false); return err })
	eventually(t, "first call", func() bool { return len(gh.calls("pr list")) > 0 })
	cancel()
	equal(t, finish(t, first), context.Canceled)
	gh.clear("block-list")
	var left proto.WorkPullRequests
	other := async(func() error {
		var err error
		left, err = f.m.WorkPullRequests(f.ctx, nil, git.OpenPullRequests, false)
		return err
	})
	right := f.pulls(git.OpenPullRequests, false)
	check(t, finish(t, other))
	equal(t, right.Items[0].Number, uint32(7))
	equal(t, right.Items, left.Items)
	equal(t, len(gh.calls("pr list")), 1)
}

func TestMissingPulls(t *testing.T) {
	gh := newWorkGH(t)
	f := gh.page("api")
	repo := f.m.ListRepos()[0]
	id := f.session("Review", "puppet")
	f.play()
	for _, n := range []int{1, 2} {
		gh.set(fmt.Sprintf("pr-%d.json", n), ghPull(n, "OPEN"))
		_, err := f.m.Link(f.ctx, id, itemRef(repo, proto.WorkKindPullRequest, uint32(n)))
		check(t, err)
	}
	gh.fifty(3)
	gh.clear("pr-1.json")
	gh.set("missing.json", `{"data":{"repository":{"p1":null,"p2":`+ghPull(2, "MERGED")+`}}}`)
	for _, fresh := range []bool{true, false} {
		equal(t, len(f.pulls(git.AllPullRequests, fresh).Items), 50)
		equal(t, len(gh.calls("api graphql")), 1)
		equal(t, len(gh.calls("pr view")), 2)
	}
	seen := f.m.seenPulls(repo.ID)
	equal(t, len(seen), 51)
	cards := f.cards(id)
	equal(t, len(cards), 2)
	equal(t, cards[0].Unread, new(true))
	equal(t, cards[1].State, proto.PullRequestStateMerged)
	equal(t, slices.ContainsFunc(seen, func(p proto.WorkPullRequest) bool { return p.Number == 2 && p.State == proto.PullRequestStateMerged }), true)
	f.pulls(git.AllPullRequests, true)
	equal(t, len(gh.calls("pr view")), 3)
	f.ageWork(6 * time.Minute)
	f.m.watchWork(f.ctx)
	equal(t, len(gh.calls("pr view")), 4)
	equal(t, len(gh.calls("pr list")), 3)
	gh.rate(100, 3600)
	f.ageWork(2 * time.Minute)
	f.openIssues(false, true)
	f.pulls(git.AllPullRequests, true)
	equal(t, len(gh.calls("pr view")), 4)
	f.ageWork(3700 * time.Second)
	gh.set("pr-1.json", ghPull(1, "CLOSED"))
	_, err := f.m.PullRequestDetail(f.ctx, repo.ID, 1)
	check(t, err)
	f.pulls(git.AllPullRequests, true)
	equal(t, len(gh.calls("pr view")), 5)
}

func TestDetailPreservesMerge(t *testing.T) {
	gh := newWorkGH(t)
	f := gh.page("api")
	repo := f.m.ListRepos()[0]
	gh.set("prs.json", "["+ghPull(5, "OPEN")+"]")
	f.pulls(git.OpenPullRequests, false)
	f.pulls(git.AllPullRequests, false)
	f.ageWork(4 * time.Minute)
	gh.set("pr-5.json", ghPull(5, "MERGED"))
	_, err := f.m.PullRequestDetail(f.ctx, repo.ID, 5)
	check(t, err)
	equal(t, len(f.pulls(git.OpenPullRequests, false).Items), 0)
	equal(t, f.pulls(git.AllPullRequests, false).Items[0].State, proto.PullRequestStateMerged)
	equal(t, len(gh.calls("pr list")), 2)
	f.ageWork(2 * time.Minute)
	equal(t, f.pulls(git.AllPullRequests, false).Items[0].State, proto.PullRequestStateMerged)
	equal(t, len(gh.calls("pr list")), 3)
}

func TestWorkFeed(t *testing.T) {
	gh := newWorkGH(t)
	f := gh.page("api")
	repo := f.m.ListRepos()[0]
	feed := f.upserts()
	for _, row := range []string{ghPull(5, "OPEN"), ghPull(5, "OPEN"), ghPull(5, "MERGED"), ghPull(6, "OPEN") + "," + ghPull(5, "MERGED")} {
		gh.set("prs.json", "["+row+"]")
		f.pulls(git.AllPullRequests, true)
	}
	f.m.store.WorkChanged("sentinel")
	for _, id := range []string{repo.ID, repo.ID, repo.ID, "sentinel"} {
		equal(t, nextUpdate(t, feed), store.Feed{WorkChanged: &id})
	}
}

func TestArchivedLink(t *testing.T) {
	f := newFixture(t).gitHubTree()
	p := f.root
	p.shell("gh pr create --fill", createdOutput)
	p.endTurn()
	check(t, f.m.SetArchived(f.ctx, p.id, true))
	gh := newWorkGH(t)
	gh.fifty(13)
	next := f.restart(options{config: func(c *Config) { gh.config(c); c.PullRequestPoll = 0 }})
	repo := next.m.ListRepos()[0]
	before := next.get(p.id)
	equal(t, before.Session.Archived, true)
	equal(t, next.cards(p.id)[0].Unread, new(true))
	next.m.watchWork(next.ctx)
	equal(t, len(gh.calls("pr view 12 ")), 1)
	feed := next.upserts()
	gh.set("pr-12.json", ghPull(12, "OPEN"))
	_, err := next.m.PullRequestPage(next.ctx, repo.ID, 12)
	check(t, err)
	equal(t, nextUpdate(t, feed), store.Feed{WorkChanged: &repo.ID})
	gh.set("pr-12.json", ghPull(12, "MERGED"))
	equal(t, next.cards(p.id)[0].Unread == nil, true)
	equal(t, next.cards(p.id)[0].State, proto.PullRequestStateOpen)
	next.m.watchRepo(next.ctx, repo.ID, git.AllPullRequests, nil)
	equal(t, next.cards(p.id)[0].State, proto.PullRequestStateMerged)
	equal(t, nextUpdate(t, feed), store.Feed{WorkChanged: &repo.ID})
	watched, err := next.m.linkedRepos(next.ctx)
	check(t, err)
	equal(t, watched[repo.ID], false)
	_, err = next.m.PullRequestPage(next.ctx, repo.ID, 12)
	check(t, err)
	next.m.store.WorkChanged("end")
	equal(t, *nextUpdate(t, feed).WorkChanged, "end")
	equal(t, next.head(p.id), before.Session.HeadSeq)
}

func TestWorkDryRun(t *testing.T) {
	f, repo, id := issueSession(t)
	f.linkOpened(id, 6)
	all := f.pulls(git.AllPullRequests, false)
	equal(t, len(all.Problems), 0)
	equal(t, *all.Viewer, "sample-user")
	equal(t, all.GithubLimit == nil, true)
	equal(t, len(all.Items), 4)
	for i, n := range []uint32{8, 7, 6, 5} {
		equal(t, all.Items[i].Number, n)
	}
	one := all.Items[2]
	equal(t, one.RepoID, repo.ID)
	equal(t, one.State, proto.PullRequestStateDraft)
	equal(t, one.Sessions[0].Origin, proto.LinkOriginOpened)
	equal(t, one.Sessions[0].SessionID, id)
	equal(t, all.Items[3].Checks, proto.CheckStateFailing)
	open, err := f.m.WorkPullRequests(f.ctx, &repo.ID, git.OpenPullRequests, false)
	check(t, err)
	equal(t, len(open.Items), 3)
	for i, n := range []uint32{8, 6, 5} {
		equal(t, open.Items[i].Number, n)
	}
	list := f.openIssues(true, false)
	equal(t, list.GithubLimit == nil, true)
	equal(t, *list.Viewer, "sample-user")
	equal(t, len(list.Items), 2)
	four := list.Items[0]
	equal(t, four.Sessions[0].Origin, proto.LinkOriginStartedFrom)
	equal(t, four.Sessions[0].Title, four.Issue.Title)
	equal(t, *four.Issue.CreatedAt < four.Issue.UpdatedAt && four.Issue.Assignees != nil, true)
	runs, err := f.m.WorkRuns(f.ctx, nil, false)
	check(t, err)
	equal(t, runs.GithubLimit == nil, true)
	equal(t, *runs.Items[3].PullRequest, uint32(5))
	equal(t, runs.Items[3].State, proto.RunStateFailure)
	equal(t, *runs.Items[4].Branch, "main")
	five, err := f.m.PullRequestDetail(f.ctx, repo.ID, 5)
	check(t, err)
	equal(t, five.Checks[0].State, proto.RunStateFailure)
	equal(t, len(five.Comments), 1)
	equal(t, len(five.ReviewThreads), 2)
	byName, err := f.m.PullRequestDetail(f.ctx, *five.PullRequest.Repository, 5)
	check(t, err)
	equal(t, byName, five)
	six, err := f.m.PullRequestDetail(f.ctx, repo.ID, 6)
	check(t, err)
	equal(t, six.PullRequest.Sessions[0].SessionID, id)
	_, err = f.m.PullRequestDetail(f.ctx, repo.ID, 99)
	refused(t, err, core.Missing, "")
	_, err = f.m.PullRequestDetail(f.ctx, "nope", 1)
	refused(t, err, core.Missing, "")
	issue, err := f.m.Issue(f.ctx, repo.ID, 4)
	check(t, err)
	equal(t, len(issue.Comments), 1)
}

func TestWorkMultiIssue(t *testing.T) {
	f := dryFixture(t)
	api, web := f.register(t.TempDir(), "api"), f.register(t.TempDir(), "web")
	r := request("Fix them", "")
	r.Issues = []proto.FromIssue{{RepoID: api.ID, Number: 4}, {RepoID: api.ID, Number: 2}, {RepoID: web.ID, Number: 3}}
	id := f.create(r).Session.ID
	f.until(id, 0, proto.SessionStatusReview)
	equal(t, f.get(id).Session.Issue.Number, uint32(4))
	equal(t, len(f.get(id).Session.LinkedIssues), 2)
	for iteration := range 2 {
		var got []proto.FromIssue
		for _, one := range f.openIssues(false, false).Items {
			if len(one.Sessions) > 0 {
				equal(t, one.Sessions[0].SessionID, id)
				got = append(got, proto.FromIssue{RepoID: one.RepoID, Number: one.Issue.Number})
			}
		}
		equal(t, got, []proto.FromIssue{r.Issues[0], r.Issues[2], r.Issues[1]})
		if iteration == 1 {
			break
		}
		f.shutdown()
		db := core.NewHome(f.dir).DBPath()
		check(t, os.Rename(db, db+".old"))
		f = f.restart(options{dryRun: true})
	}
}

func TestWorkUnknown(t *testing.T) {
	f := newFixture(t)
	repo := f.register(t.TempDir(), "api")
	list := f.pulls(git.OpenPullRequests, false)
	equal(t, len(list.Items)+len(list.Problems), 0)
	_, err := f.m.WorkPullRequests(f.ctx, &repo.ID, git.OpenPullRequests, false)
	refused(t, err, core.Conflict, "")
	_, err = f.m.WorkRuns(f.ctx, new("nope"), false)
	refused(t, err, core.Missing, "")
}

func TestWorkDiff(t *testing.T) {
	f, repo, _ := issueSession(t)
	diff, err := f.m.PullRequestDiff(f.ctx, repo.ID, 5)
	check(t, err)
	equal(t, diff.Truncated, false)
	equal(t, len(diff.Files), 3)
	for i, file := range diff.Files {
		equal(t, file.Path, []string{"src/greeting.rs", "docs/notes.md", "src/legacy.rs"}[i])
		equal(t, file.Status, []proto.ChangeStatus{proto.ChangeStatusModified, proto.ChangeStatusAdded, proto.ChangeStatusDeleted}[i])
		equal(t, file.Added, []uint32{3, 3, 0}[i])
		equal(t, file.Removed, []uint32{2, 0, 2}[i])
	}
	_, err = f.m.PullRequestDiff(f.ctx, repo.ID, 99)
	refused(t, err, core.Missing, "")
	_, err = f.m.PullRequestDiff(f.ctx, "nope", 5)
	refused(t, err, core.Missing, "")
}

func TestGitHubDiff(t *testing.T) {
	gh := newWorkGH(t)
	f := gh.page("api")
	gh.set("diff", "diff --git a/a.txt b/a.txt\n--- a/a.txt\n+++ b/a.txt\n@@ -1 +1 @@\n-x\n+y\n")
	diff, err := f.m.PullRequestDiff(f.ctx, f.m.ListRepos()[0].ID, 12)
	check(t, err)
	equal(t, len(diff.Files), 1)
	equal(t, diff.Files[0].Added, uint32(1))
	equal(t, diff.Files[0].Removed, uint32(1))
	equal(t, gh.calls("pr diff"), []string{"api|pr diff 12 --color=never"})
}

func TestRepoReadPanic(t *testing.T) {
	f := newFixture(t)
	repos := []askedRepo{{dir: "one"}, {dir: "two"}}
	answers, err := eachRepo(f.ctx, f.m, repos, func(_ context.Context, a askedRepo) (string, error) {
		if a.dir == "one" {
			panic("no result")
		}
		return a.dir, nil
	})
	check(t, err)
	refused(t, answers[0].err, core.Conflict, "GitHub could not be asked")
	check(t, answers[1].err)
	equal(t, answers[1].value, "two")
	equal(t, len(f.m.githubSlots), 0)
}

func TestPageReadPanic(t *testing.T) {
	f := newFixture(t)
	for _, read := range []func() ([]proto.ReviewThread, error){
		func() ([]proto.ReviewThread, error) { panic("missing review threads") },
		func() ([]proto.ReviewThread, error) { return nil, conflict("unavailable") },
	} {
		_, ok := <-pageRead(f.m.background, read)
		equal(t, ok, false)
	}
	threads, ok := <-pageRead(f.m.background, func() ([]proto.ReviewThread, error) { return nil, nil })
	equal(t, ok, true)
	equal(t, len(threads), 0)
}

func TestAnOpenPullLearnedFromTheOtherListStays(t *testing.T) {
	gh := newWorkGH(t)
	f := gh.page("api")
	gh.set("prs.json", "[]")
	f.pulls(git.OpenPullRequests, false)
	gh.fifty(1)
	f.pulls(git.AllPullRequests, true)
	equal(t, len(f.pulls(git.OpenPullRequests, false).Items), 50)
	gh.fifty(2)
	f.pulls(git.AllPullRequests, true)
	equal(t, len(f.pulls(git.OpenPullRequests, false).Items), 51)
}

func TestAWholeListIsKeptAsTheOpenOne(t *testing.T) {
	gh := newWorkGH(t)
	f := gh.page("api")
	gh.set("prs.json", "["+ghPull(1, "OPEN")+"]")
	f.pulls(git.AllPullRequests, true)
	gh.fifty(2)
	f.pulls(git.AllPullRequests, true)
	f.ageWork(time.Hour)
	gh.set("limit", "HTTP 502")
	after := f.pulls(git.OpenPullRequests, false)
	equal(t, slices.ContainsFunc(after.Items, func(p proto.WorkPullRequest) bool { return p.Number == 1 }), true)
	equal(t, len(after.Problems), 1)
}

func TestAnUnreadableCloneKeepsItsRows(t *testing.T) {
	gh := newWorkGH(t)
	f := gh.page("api")
	gh.mine(false, "acme/api")
	before := f.openIssues(true, false)
	writeFile(t, f.m.ListRepos()[0].Path+"/.git", "config", "[broken")
	after := f.openIssues(true, false)
	equal(t, after.Items, before.Items)
	equal(t, len(after.Problems), 1)
	equal(t, after.Problems[0].KeptAt != nil, true)
}

func TestTimesOfAListNeverRead(t *testing.T) {
	gh := newWorkGH(t)
	f := gh.page("api")
	gh.set("fail-api", "HTTP 502")
	list := f.openIssues(false, false)
	equal(t, list.UpdatedAt, int64(0))
	equal(t, nowMS()-*list.NextReadAt < 5000, true)
}

func TestAShortPauseLeavesTheKeepingTime(t *testing.T) {
	gh := newWorkGH(t)
	f := gh.page("api")
	f.openIssues(false, false)
	gh.set("limit", "API rate limit exceeded")
	gh.rate(0, 40)
	list := f.openIssues(false, true)
	equal(t, *list.NextReadAt-list.UpdatedAt, (5 * time.Minute).Milliseconds())
}

func TestRunsAreAsOldAsTheirPullRequests(t *testing.T) {
	gh := newWorkGH(t)
	f := gh.page("api")
	gh.set("prs.json", "["+ghPull(1, "OPEN")+"]")
	f.pulls(git.AllPullRequests, true)
	f.ageWork(time.Hour)
	r := f.m.board.repo(f.m.ListRepos()[0].ID)
	r.storeRuns([]proto.CiRun{{Branch: new("branch-1")}})
	gh.set("prs.json", "unreadable")
	list, err := f.m.WorkRuns(f.ctx, nil, false)
	check(t, err)
	equal(t, *list.Problems[0].KeptAt, r.all.at.UnixMilli())
}

func TestClosedIssuesAreCutPerRepo(t *testing.T) {
	gh := newWorkGH(t)
	f := gh.page("api")
	gh.mine(false, slices.Repeat([]string{"acme/api"}, 60)...)
	list, err := f.m.WorkIssues(f.ctx, nil, proto.IssueStateClosed, true, false)
	check(t, err)
	equal(t, len(list.Items), 50)
	equal(t, len(f.openIssues(true, false).Items), 60)
}
