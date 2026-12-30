package manager

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"calin/internal/core"
	"calin/internal/git"
	"calin/internal/proto"
)

type scriptFixture struct {
	*fixture
	gh      string
	remotes map[string]string
}

func githubScript(t *testing.T, dry bool) *scriptFixture {
	t.Helper()
	dir := t.TempDir()
	bin := filepath.Join(dir, "gh")
	check(t, os.WriteFile(bin, []byte(deliveryText(t, "testdata/gh.sh")), 0755))
	f := start(t, t.TempDir(), options{dryRun: dry, config: func(c *Config) {
		c.GHBin, c.PullRequestPoll = bin, time.Hour
	}})
	return &scriptFixture{fixture: f, gh: dir, remotes: map[string]string{}}
}

func (f *scriptFixture) repo(name string) proto.Repo {
	f.t.Helper()
	clone := gitRepo(f.t, f.t.TempDir(), name)
	f.remotes[name] = bareOrigin(f.t, clone)
	runGit(f.t, clone, "remote", "set-head", "origin", "main")
	runGit(f.t, clone, "config", "commit.gpgsign", "false")
	runGit(f.t, clone, "config", "core.hooksPath", "/dev/null")
	repo, err := f.m.RegisterRepo(f.ctx, proto.RegisterRepoRequest{Path: clone})
	check(f.t, err)
	return repo
}

func (f *scriptFixture) reviewed(names ...string) *proto.SessionDetail {
	f.t.Helper()
	wanted := request("Add the thing", "mock")
	for _, name := range names {
		wanted.Repos = append(wanted.Repos, attach(f.repo(name)))
	}
	id := f.create(wanted).Session.ID
	f.until(id, 0, proto.SessionStatusReview)
	return f.get(id)
}

func (f *scriptFixture) tip(name, branch string) string {
	f.t.Helper()
	return runGit(f.t, f.remotes[name], "for-each-ref", "--format=%(objectname)", "refs/heads/"+branch)
}

func (f *scriptFixture) ghLog() string {
	path := filepath.Join(f.gh, "log")
	if !exists(path) {
		return ""
	}
	return deliveryText(f.t, path)
}

func (f *scriptFixture) calls(prefix string) int {
	count := 0
	for line := range strings.Lines(f.ghLog()) {
		if strings.HasPrefix(line, prefix) {
			count++
		}
	}
	return count
}

func (f *scriptFixture) set(repo string, n int, key, value string) {
	f.t.Helper()
	writeFile(f.t, f.gh, filepath.Join("prs", repo, fmt.Sprint(n), key), value)
}

func (f *scriptFixture) byHand(repo string, n int, branch, state string) {
	f.t.Helper()
	for key, value := range map[string]string{"number": fmt.Sprint(n), "url": fmt.Sprintf("https://github.invalid/acme/%s/pull/%d", repo, n), "title": "Opened by hand", "body": "Opened by hand.\n", "head": branch, "base": "main", "draft": "false", "checks": "[]", "review": "", "state": state} {
		f.set(repo, n, key, value)
	}
}

func (f *scriptFixture) githubRepo(name string) proto.Repo {
	f.t.Helper()
	repo := f.repo(name)
	origin := "https://github.com/acme/" + name + ".git"
	runGit(f.t, repo.Path, "config", "url."+f.remotes[name]+".insteadOf", origin)
	runGit(f.t, repo.Path, "remote", "set-url", "origin", origin)
	runGit(f.t, repo.Path, "remote", "set-url", "--push", "origin", f.remotes[name])
	return repo
}

func (f *scriptFixture) fromIssue(repo proto.Repo, number uint32, title, body string) proto.FromIssue {
	f.t.Helper()
	data := fmt.Sprintf(`{"number":%d,"title":%q,"state":"OPEN","labels":[{"name":"bug"}],"author":{"login":"octocat"},"updatedAt":"2026-11-20T08:30:00Z","url":"https://github.com/acme/%s/issues/%d","body":%q}`, number, title, repo.Name, number, body)
	writeFile(f.t, f.gh, filepath.Join("issues", repo.Name, fmt.Sprint(number)), data)
	return proto.FromIssue{RepoID: repo.ID, Number: number}
}

func TestFromIssue(t *testing.T) {
	f := githubScript(t, false)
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

func TestFromSeveralIssues(t *testing.T) {
	f := githubScript(t, false)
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
	other := proto.WorkRef{RepoID: web.ID, Kind: proto.WorkKindIssue, Number: 7}
	refused(t, f.m.Unlink(f.ctx, s.ID, other), core.Conflict, "")
	_, err := f.m.Link(f.ctx, s.ID, other)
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

func TestFromIssueListAlone(t *testing.T) {
	f := githubScript(t, false)
	api := f.githubRepo("api")
	wanted := request("  ", "puppet")
	wanted.Issues = []proto.FromIssue{f.fromIssue(api, 12, "Login fails", "A."), f.fromIssue(api, 13, "Logout fails", "B.")}
	s := f.create(wanted).Session
	equal(t, s.Prompt, "Work on issues #12: Login fails, #13: Logout fails")
	equal(t, s.Issue.Number, uint32(12))
	equal(t, s.Title, "Login fails")
}

func TestUnreadableIssue(t *testing.T) {
	f := githubScript(t, false)
	api := f.githubRepo("api")
	wanted := request("Fix them.", "puppet")
	wanted.Issues = []proto.FromIssue{f.fromIssue(api, 12, "Login fails", "A."), {RepoID: api.ID, Number: 99}}
	_, err := f.m.CreateSession(f.ctx, wanted)
	refusedSaying(t, err, core.Invalid, "#99")
	sessions, err := f.m.List(f.ctx)
	check(t, err)
	equal(t, len(sessions), 0)
}

func TestIssueCap(t *testing.T) {
	f := githubScript(t, false)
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

func TestIssueNeedsGitHub(t *testing.T) {
	f := githubScript(t, false)
	api := f.githubRepo("api")
	wanted := request("Fix it", "puppet")
	wanted.Issue = new(f.fromIssue(api, 12, "Login fails", "Broken."))
	writeFile(t, f.gh, "signed-out", "")
	_, err := f.m.CreateSession(f.ctx, wanted)
	refusedSaying(t, err, core.Conflict, "not signed in")
	_, err = f.m.ListIssues(f.ctx, api.ID, proto.IssueStateOpen, nil)
	refused(t, err, core.Conflict, "")
	sessions, err := f.m.List(f.ctx)
	check(t, err)
	equal(t, len(sessions), 0)
	equal(t, f.calls("api\tissue"), 0)
}

func TestPageMergeMethods(t *testing.T) {
	f := githubScript(t, false)
	api := f.githubRepo("api")
	f.byHand("api", 7, "topic", "OPEN")
	for range 2 {
		page, err := f.m.PullRequestPage(f.ctx, api.ID, 7)
		check(t, err)
		equal(t, page.PullRequest.Number, uint32(7))
		equal(t, page.AllowedMergeMethods, []proto.MergeMethod{proto.MergeMethodMerge, proto.MergeMethodSquash})
	}
	equal(t, f.calls("api\tpr view"), 2)
	equal(t, f.calls("api\trepo view"), 1)
}

func TestPageReviewThreads(t *testing.T) {
	f := githubScript(t, false)
	api := f.githubRepo("api")
	f.byHand("api", 7, "topic", "OPEN")
	page, err := f.m.PullRequestPage(f.ctx, api.ID, 7)
	check(t, err)
	equal(t, page.PullRequest.Number, uint32(7))
	equal(t, len(page.ReviewThreads), 0)
	equal(t, page.ReviewThreadsProblem != nil, true)
	writeFile(t, f.gh, "threads/api", `{"data":{"repository":{"pullRequest":{"reviewThreads":{"nodes":[
 {"isResolved":false,"isOutdated":false,"path":"src/a.rs","line":3,
 "comments":{"nodes":[{"author":{"login":"copilot-pull-request-reviewer"},"body":"Why?",
 "createdAt":"2026-12-15T14:43:25Z","url":null,"pullRequestReview":{"id":"PRR_1"}}]}}
 ]},"reviewRequests":{"nodes":[]}}}}}`)
	page, err = f.m.PullRequestPage(f.ctx, api.ID, 7)
	check(t, err)
	equal(t, page.ReviewThreadsProblem == nil, true)
	equal(t, len(page.ReviewThreads), 1)
	equal(t, page.ReviewThreads[0].Path, "src/a.rs")
	equal(t, *page.ReviewThreads[0].ReviewID, "PRR_1")
	equal(t, f.calls("api\tapi graphql"), 2)
	_, err = f.m.PullRequestDetail(f.ctx, api.ID, 7)
	check(t, err)
	equal(t, f.calls("api\tapi graphql"), 2)
}

func TestPageNamesTheBotsAskedToReview(t *testing.T) {
	f := githubScript(t, false)
	api := f.githubRepo("api")
	f.byHand("api", 7, "topic", "OPEN")
	asked := func() []string {
		t.Helper()
		page, err := f.m.PullRequestPage(f.ctx, api.ID, 7)
		check(t, err)
		return page.ReviewRequests
	}
	equal(t, asked(), []string{})
	const bot = `{"requestedReviewer":{"__typename":"Bot","login":"copilot-pull-request-reviewer"}}`
	writeFile(t, f.gh, "threads/api", `{"data":{"repository":{"pullRequest":{"reviewThreads":{"nodes":[]},
 "reviewRequests":{"nodes":[`+bot+`,`+bot+`]}}}}}`)
	equal(t, asked(), []string{"copilot-pull-request-reviewer"})
	equal(t, f.calls("api\tapi graphql"), 2)
}

func (f *scriptFixture) workPulls(repo proto.Repo, states git.PullRequestStates, refresh bool) proto.WorkPullRequests {
	f.t.Helper()
	list, err := f.m.WorkPullRequests(f.ctx, &repo.ID, states, refresh)
	check(f.t, err)
	return list
}

func TestAnArchivedSessionsLinkedPullRequestIsReadUntilItsMergeIsSeen(t *testing.T) {
	f := githubScript(t, false)
	api := f.githubRepo("api")
	id := f.createIn("Work", attach(api))
	f.settleTurn(f.agent())
	f.byHand("api", 1, "topic", "OPEN")
	_, err := f.m.Link(f.ctx, id, itemRef(api, proto.WorkKindPullRequest, 1))
	check(t, err)
	check(t, f.archive(id, true))
	equal(t, f.workPulls(api, git.AllPullRequests, true).Items[0].State, proto.PullRequestStateOpen)
	f.set("api", 1, "state", "MERGED")
	before := f.calls("api\tpr view")
	list := f.workPulls(api, git.AllPullRequests, true)
	equal(t, len(list.Problems)+len(list.Items), 0)
	equal(t, f.calls("api\tpr view"), before+1)
	pulls, err := f.m.SessionPullRequests(f.ctx, id)
	check(t, err)
	equal(t, pulls[0].State, proto.PullRequestStateMerged)
	f.workPulls(api, git.AllPullRequests, true)
	equal(t, f.calls("api\tpr view"), before+1)
}

func TestWhyGitHubCannotBeUsed(t *testing.T) {
	f := githubScript(t, false)
	writeFile(t, f.gh, "signed-out", "")
	contains(t, f.m.GitHubProblem(f.ctx), "not signed in")
	missing := newFixture(t)
	contains(t, missing.m.GitHubProblem(missing.ctx), "was not found")
}

func TestWorkListStates(t *testing.T) {
	f := githubScript(t, false)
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
