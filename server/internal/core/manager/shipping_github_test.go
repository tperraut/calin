package manager

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"calin/internal/core"
	"calin/internal/git"
	"calin/internal/proto"
)

func (f *shipFixture) githubRepo(name string) proto.Repo {
	f.t.Helper()
	repo := f.repo(name)
	origin := "https://github.com/acme/" + name + ".git"
	runGit(f.t, repo.Path, "config", "url."+f.remotes[name]+".insteadOf", origin)
	runGit(f.t, repo.Path, "remote", "set-url", "origin", origin)
	runGit(f.t, repo.Path, "remote", "set-url", "--push", "origin", f.remotes[name])
	return repo
}

func (f *shipFixture) fromIssue(repo proto.Repo, number uint32, title, body string) proto.FromIssue {
	f.t.Helper()
	data := fmt.Sprintf(`{"number":%d,"title":%q,"state":"OPEN","labels":[{"name":"bug"}],"author":{"login":"octocat"},"updatedAt":"2026-11-20T08:30:00Z","url":"https://github.com/acme/%s/issues/%d","body":%q}`, number, title, repo.Name, number, body)
	writeFile(f.t, f.gh, filepath.Join("issues", repo.Name, fmt.Sprint(number)), data)
	return proto.FromIssue{RepoID: repo.ID, Number: number}
}

func TestShipFromIssue(t *testing.T) {
	t.Skip("needs the port of issues.rs")
	f := shipping(t)
	api := f.githubRepo("api")
	wanted := request("Fix it, tests first.", "puppet")
	wanted.Issue = new(f.fromIssue(api, 12, "Login fails", "Steps:\n1. open the app"))
	s := f.create(wanted).Session
	equal(t, s.Issue, &proto.IssueRef{RepoID: api.ID, Number: 12, Title: "Login fails", URL: "https://github.com/acme/api/issues/12"})
	equal(t, s.Prompt, wanted.Prompt)
	equal(t, s.Title, "Login fails")
	params := f.agent().params
	equal(t, params.Prompt, "Fix it, tests first.\n\n[Calin] This session works on GitHub issue #12: https://github.com/acme/api/issues/12\n\n<github-issue>\n# Login fails\n\nSteps:\n1. open the app\n</github-issue>")
	repo := f.get(s.ID).Repos[0]
	equal(t, repo.RepoID, api.ID)
	equal(t, repo.Primary, true)
	equal(t, params.Cwd, repo.Path)
	events := f.events(s.ID, 0, func(e *proto.Event) bool { _, ok := e.Body.(*proto.EventAgentSpawned); return ok })
	equal(t, slices.Contains(labels(events), "user_message:Fix it, tests first."), true)
	equal(t, f.calls("api\tissue view 12"), 1)
	unknown := request("Fix it", "puppet")
	unknown.Issue = &proto.FromIssue{RepoID: api.ID, Number: 99}
	_, err := f.m.CreateSession(f.ctx, unknown)
	refusedSaying(t, err, core.Invalid, "#99")
	unknown.Issue = &proto.FromIssue{RepoID: "nope", Number: 12}
	_, err = f.m.CreateSession(f.ctx, unknown)
	refusedSaying(t, err, core.Invalid, "nope")
	unknown.Prompt = "  "
	unknown.Issue = wanted.Issue
	blank := f.create(unknown).Session
	equal(t, blank.Prompt, "Work on issue #12: Login fails")
	equal(t, blank.Title, "Login fails")
	unknown.Issue = nil
	_, err = f.m.CreateSession(f.ctx, unknown)
	refused(t, err, core.Invalid, "")
	wanted.Issue = &proto.FromIssue{RepoID: f.repo("local").ID, Number: 1}
	_, err = f.m.CreateSession(f.ctx, wanted)
	refusedSaying(t, err, core.Conflict, "not on GitHub")
}

func TestShipFromSeveralIssues(t *testing.T) {
	t.Skip("needs the port of issues.rs and links.rs")
	f := shipping(t)
	api, web := f.githubRepo("api"), f.githubRepo("web")
	wanted := request("Fix them.", "puppet")
	wanted.Issue = new(f.fromIssue(api, 12, "Login fails", "First body."))
	wanted.Issues = []proto.FromIssue{f.fromIssue(web, 7, "Button is off", "Second body."), *wanted.Issue, f.fromIssue(api, 13, "Logout fails", "Third body.")}
	s := f.create(wanted).Session
	section := func(repo string, n int, title, body string) string {
		return fmt.Sprintf("[Calin] This session works on GitHub issue #%d: https://github.com/acme/%s/issues/%d\n\n<github-issue>\n# %s\n\n%s\n</github-issue>", n, repo, n, title, body)
	}
	equal(t, f.agent().params.Prompt, strings.Join([]string{"Fix them.", "[Calin] This session works on 3 GitHub issues, given below in order.", section("api", 12, "Login fails", "First body."), section("web", 7, "Button is off", "Second body."), section("api", 13, "Logout fails", "Third body.")}, "\n\n"))
	equal(t, s.Issue.Number, uint32(12))
	equal(t, s.Title, "Login fails")
	equal(t, s.Prompt, "Fix them.")
	detail := f.get(s.ID)
	var links []proto.FromIssue
	for _, link := range detail.Links {
		equal(t, link.Origin, proto.LinkOriginStartedFrom)
		links = append(links, proto.FromIssue{RepoID: link.RepoID, Number: link.Number})
	}
	equal(t, links, []proto.FromIssue{*wanted.Issue, wanted.Issues[0], wanted.Issues[2]})
	m := any(f.m).(interface {
		Link(context.Context, string, proto.WorkRef) (proto.WorkLink, error)
		Unlink(context.Context, string, proto.WorkRef) error
	})
	other := proto.WorkRef{RepoID: web.ID, Kind: proto.WorkKindIssue, Number: 7}
	refused(t, m.Unlink(f.ctx, s.ID, other), core.Conflict, "")
	_, err := m.Link(f.ctx, s.ID, other)
	refused(t, err, core.Conflict, "")
	sessions, err := f.m.List(f.ctx)
	check(t, err)
	var numbers []uint32
	for _, i := range sessions[0].LinkedIssues {
		numbers = append(numbers, i.Number)
	}
	equal(t, numbers, []uint32{7, 13})
	equal(t, len(detail.Repos), 2)
	equal(t, detail.Repos[0].Name, "api")
	equal(t, detail.Repos[0].Primary, true)
	equal(t, detail.Repos[1].Name, "web")
	for _, call := range []string{"api\tissue view 12", "web\tissue view 7", "api\tissue view 13"} {
		equal(t, f.calls(call), 1)
	}
}

func TestShipFromIssueListAlone(t *testing.T) {
	t.Skip("needs the port of issues.rs")
	f := shipping(t)
	api := f.githubRepo("api")
	wanted := request("  ", "puppet")
	wanted.Issues = []proto.FromIssue{f.fromIssue(api, 12, "Login fails", "A."), f.fromIssue(api, 13, "Logout fails", "B.")}
	s := f.create(wanted).Session
	equal(t, s.Prompt, "Work on issues #12: Login fails, #13: Logout fails")
	equal(t, s.Issue.Number, uint32(12))
	equal(t, s.Title, "Login fails")
}

func TestShipUnreadableIssue(t *testing.T) {
	t.Skip("needs the port of issues.rs")
	f := shipping(t)
	api := f.githubRepo("api")
	wanted := request("Fix them.", "puppet")
	wanted.Issues = []proto.FromIssue{f.fromIssue(api, 12, "Login fails", "A."), {RepoID: api.ID, Number: 99}}
	_, err := f.m.CreateSession(f.ctx, wanted)
	refusedSaying(t, err, core.Invalid, "#99")
	sessions, err := f.m.List(f.ctx)
	check(t, err)
	equal(t, len(sessions), 0)
}

func TestShipIssueCap(t *testing.T) {
	f := shipping(t)
	api := f.githubRepo("api")
	wanted := request("Too many.", "puppet")
	for i := 1; i <= proto.MaxFromIssues+1; i++ {
		wanted.Issues = append(wanted.Issues, proto.FromIssue{RepoID: api.ID, Number: uint32(i)})
	}
	_, err := f.m.CreateSession(f.ctx, wanted)
	refusedSaying(t, err, core.Invalid, "at most 10")
	equal(t, f.calls("api\tissue"), 0)
	sessions, err := f.m.List(f.ctx)
	check(t, err)
	equal(t, len(sessions), 0)
}

func TestShipRepeatedIssueLinks(t *testing.T) {
	t.Skip("needs the port of issues.rs")
	f := shipping(t)
	api, web := f.githubRepo("api"), f.githubRepo("web")
	wanted := request("Fix it", "mock")
	wanted.Issue = new(f.fromIssue(api, 12, "Login fails", "Broken."))
	wanted.Repos = []proto.AttachRepoRequest{attach(web)}
	id := f.create(wanted).Session.ID
	f.until(id, 0, proto.SessionStatusReview)
	repos := f.get(id).Repos
	equal(t, len(repos), 2)
	equal(t, repos[0].Name, "api")
	equal(t, repos[1].Name, "web")
	writeFile(t, repos[1].Path, "page.txt", "page\n")
	for i, ship := range []proto.ShipRequest{titled("Fix login", "What it does."), {}} {
		if i == 1 {
			f.turn(id, "one more thing")
		}
		f.ship(id, ship)
		f.wantStatus(id, proto.SessionStatusShipping)
		for repo, line := range map[string]string{"api": "Closes #12", "web": "Issue: https://github.com/acme/api/issues/12"} {
			body := f.field(repo, 1, "body")
			contains(t, body, "What it does.\n\n<!-- calin:issue -->\n"+line+"\n\n<!-- calin:related -->")
			equal(t, strings.Count(body, "<!-- calin:issue -->"), 1)
			equal(t, strings.Count(body, "#12")+strings.Count(body, "issues/12"), 1)
		}
	}
}

func TestShipIssueNeedsGitHub(t *testing.T) {
	t.Skip("needs the port of issues.rs")
	f := shipping(t)
	api := f.githubRepo("api")
	wanted := request("Fix it", "puppet")
	wanted.Issue = new(f.fromIssue(api, 12, "Login fails", "Broken."))
	f.flag("signed-out", true)
	_, err := f.m.CreateSession(f.ctx, wanted)
	refusedSaying(t, err, core.Conflict, "not signed in")
	m := any(f.m).(interface {
		ListIssues(context.Context, string, proto.IssueState, *string) ([]proto.Issue, error)
	})
	_, err = m.ListIssues(f.ctx, api.ID, proto.IssueStateOpen, nil)
	refused(t, err, core.Conflict, "")
	sessions, err := f.m.List(f.ctx)
	check(t, err)
	equal(t, len(sessions), 0)
	equal(t, f.calls("api\tissue"), 0)
}

type shippingPages interface {
	PullRequestPage(context.Context, string, uint32) (*proto.PullRequestDetail, error)
	PullRequestDetail(context.Context, string, uint32) (*proto.PullRequestDetail, error)
}

func TestShipPageMergeMethods(t *testing.T) {
	t.Skip("needs the port of work.rs")
	f := shipping(t)
	api := f.githubRepo("api")
	f.byHand("api", 7, "topic", "OPEN")
	m := any(f.m).(shippingPages)
	for range 2 {
		page, err := m.PullRequestPage(f.ctx, api.ID, 7)
		check(t, err)
		equal(t, page.PullRequest.Number, uint32(7))
		equal(t, page.AllowedMergeMethods, []proto.MergeMethod{proto.MergeMethodMerge, proto.MergeMethodSquash})
	}
	equal(t, f.calls("api\tpr view"), 2)
	equal(t, f.calls("api\trepo view"), 1)
}

func TestShipPageReviewThreads(t *testing.T) {
	t.Skip("needs the port of work.rs")
	f := shipping(t)
	api := f.githubRepo("api")
	f.byHand("api", 7, "topic", "OPEN")
	m := any(f.m).(shippingPages)
	page, err := m.PullRequestPage(f.ctx, api.ID, 7)
	check(t, err)
	equal(t, page.PullRequest.Number, uint32(7))
	equal(t, len(page.ReviewThreads), 0)
	equal(t, page.ReviewThreadsProblem != nil, true)
	writeFile(t, f.gh, "threads/api", `{"data":{"repository":{"pullRequest":{"reviewThreads":{"nodes":[
 {"isResolved":false,"isOutdated":false,"path":"src/a.rs","line":3,
 "comments":{"nodes":[{"author":{"login":"copilot-pull-request-reviewer"},"body":"Why?",
 "createdAt":"2026-12-15T14:43:25Z","url":null,"pullRequestReview":{"id":"PRR_1"}}]}}
 ]}}}}}`)
	page, err = m.PullRequestPage(f.ctx, api.ID, 7)
	check(t, err)
	equal(t, page.ReviewThreadsProblem == nil, true)
	equal(t, len(page.ReviewThreads), 1)
	equal(t, page.ReviewThreads[0].Path, "src/a.rs")
	equal(t, *page.ReviewThreads[0].ReviewID, "PRR_1")
	equal(t, f.calls("api\tapi graphql"), 2)
	_, err = m.PullRequestDetail(f.ctx, api.ID, 7)
	check(t, err)
	equal(t, f.calls("api\tapi graphql"), 2)
}

func (f *shipFixture) workPulls(repo proto.Repo, states git.PullRequestStates, refresh bool) *proto.WorkPullRequests {
	f.t.Helper()
	m := any(f.m).(interface {
		WorkPullRequests(context.Context, *string, git.PullRequestStates, bool) (*proto.WorkPullRequests, error)
	})
	list, err := m.WorkPullRequests(f.ctx, &repo.ID, states, refresh)
	check(f.t, err)
	return list
}

func (f *shipFixture) shippedAPI() (proto.Repo, string) {
	f.t.Helper()
	api := f.githubRepo("api")
	wanted := request("Add the thing", "mock")
	wanted.Repos = []proto.AttachRepoRequest{attach(api)}
	id := f.create(wanted).Session.ID
	f.until(id, 0, proto.SessionStatusReview)
	wantLabels(f.t, f.ship(id, proto.ShipRequest{}), "pull_request_opened", "session_status:shipping")
	f.set("api", 1, "head", "")
	return api, id
}

func TestShipMergeUpdatesWarmList(t *testing.T) {
	t.Skip("needs the port of work.rs and watch.rs")
	f := shipping(t)
	api, id := f.shippedAPI()
	equal(t, f.workPulls(api, git.AllPullRequests, false).Items[0].State.IsOpen(), true)
	f.set("api", 1, "state", "MERGED")
	f.look(id)
	equal(t, f.workPulls(api, git.AllPullRequests, false).Items[0].State, proto.PullRequestStateMerged)
	equal(t, f.calls("api\tpr list --state=all"), 1)
}

func TestShipRefreshArchivedMerge(t *testing.T) {
	t.Skip("needs the port of work.rs, watch.rs and session_pulls.rs")
	f := shipping(t)
	api, id := f.shippedAPI()
	check(t, f.m.Stop(f.ctx, id))
	check(t, f.m.SetArchived(f.ctx, id, true))
	head := f.head(id)
	f.set("api", 1, "draft", "false")
	updated := func(e *proto.Event) bool { _, ok := e.Body.(*proto.EventPullRequestUpdated); return ok }
	equal(t, f.workPulls(api, git.AllPullRequests, true).Items[0].State, proto.PullRequestStateOpen)
	f.events(id, head, updated)
	equal(t, f.get(id).PullRequests[0].State, proto.PullRequestStateOpen)
	head = f.head(id)
	f.set("api", 1, "state", "MERGED")
	before := f.calls("api\tpr view")
	list := f.workPulls(api, git.AllPullRequests, true)
	equal(t, len(list.Problems), 0)
	equal(t, len(list.Items), 0)
	equal(t, f.calls("api\tpr view"), before+1)
	f.events(id, head, updated)
	sessions, err := f.m.List(f.ctx)
	check(t, err)
	equal(t, sessions[0].Archived, true)
	equal(t, sessions[0].Status, proto.SessionStatusCancelled)
	equal(t, sessions[0].PullRequests[0].State, proto.PullRequestStateMerged)
	m := any(f.m).(interface {
		SessionPullRequests(context.Context, string) ([]proto.WorkPullRequest, error)
	})
	pulls, err := m.SessionPullRequests(f.ctx, id)
	check(t, err)
	equal(t, pulls[0].State, proto.PullRequestStateMerged)
	f.workPulls(api, git.AllPullRequests, true)
	equal(t, f.calls("api\tpr view"), before+1)
}

func TestShipWorkListStates(t *testing.T) {
	t.Skip("needs the port of work.rs")
	f := shipping(t)
	api := f.githubRepo("api")
	lists := func() []string {
		var states []string
		for line := range strings.Lines(f.ghLog()) {
			if strings.HasPrefix(line, "api\tpr list") {
				states = append(states, strings.Fields(line)[3])
			}
		}
		return states
	}
	f.workPulls(api, git.OpenPullRequests, false)
	f.workPulls(api, git.OpenPullRequests, false)
	equal(t, lists(), []string{"--state=open"})
	f.workPulls(api, git.AllPullRequests, false)
	equal(t, lists(), []string{"--state=open", "--state=all"})
	f.workPulls(api, git.OpenPullRequests, false)
	f.workPulls(api, git.OpenPullRequests, true)
	equal(t, lists(), []string{"--state=open", "--state=all", "--state=open"})
}
