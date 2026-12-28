package manager

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"calin/internal/core"
	"calin/internal/proto"
)

type shipFixture struct {
	*fixture
	gh      string
	remotes map[string]string
}

func shipping(t *testing.T) *shipFixture {
	return shippingWith(t, false, time.Hour, nil)
}

func shippingWith(t *testing.T, dry bool, poll time.Duration, configure func(*Config)) *shipFixture {
	t.Helper()
	dir := t.TempDir()
	bin := filepath.Join(dir, "gh")
	check(t, os.WriteFile(bin, []byte(deliveryText(t, "testdata/shipping-gh.sh")), 0755))
	f := start(t, t.TempDir(), options{dryRun: dry, config: func(c *Config) {
		c.GHBin = bin
		c.PullRequestPoll = poll
		if configure != nil {
			configure(c)
		}
	}})
	return &shipFixture{fixture: f, gh: dir, remotes: map[string]string{}}
}

func (f *shipFixture) repo(name string) proto.Repo {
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

func (f *shipFixture) reviewed(names ...string) *proto.SessionDetail {
	f.t.Helper()
	wanted := request("Add the thing", "mock")
	for _, name := range names {
		repo := f.repo(name)
		a := attach(repo)
		if name == "tools" {
			a = attachIn(repo, proto.RepoModeLive)
		}
		wanted.Repos = append(wanted.Repos, a)
	}
	id := f.create(wanted).Session.ID
	f.until(id, 0, proto.SessionStatusReview)
	return f.get(id)
}

func (f *shipFixture) tip(name, branch string) string {
	f.t.Helper()
	return runGit(f.t, f.remotes[name], "for-each-ref", "--format=%(objectname)", "refs/heads/"+branch)
}

func (f *shipFixture) ghLog() string {
	path := filepath.Join(f.gh, "log")
	if !exists(path) {
		return ""
	}
	return deliveryText(f.t, path)
}

func (f *shipFixture) calls(prefix string) int {
	count := 0
	for line := range strings.Lines(f.ghLog()) {
		if strings.HasPrefix(line, prefix) {
			count++
		}
	}
	return count
}

func (f *shipFixture) flag(name string, set bool) {
	f.t.Helper()
	if set {
		writeFile(f.t, f.gh, name, "")
	} else {
		check(f.t, os.Remove(filepath.Join(f.gh, name)))
	}
}

func (f *shipFixture) field(repo string, n int, key string) string {
	f.t.Helper()
	return strings.TrimSpace(deliveryText(f.t, filepath.Join(f.gh, "prs", repo, fmt.Sprint(n), key)))
}

func (f *shipFixture) set(repo string, n int, key, value string) {
	f.t.Helper()
	writeFile(f.t, f.gh, filepath.Join("prs", repo, fmt.Sprint(n), key), value)
}

func (f *shipFixture) byHand(repo string, n int, branch, state string) {
	f.t.Helper()
	for key, value := range map[string]string{"number": fmt.Sprint(n), "url": shipURL(repo, n), "title": "Opened by hand", "body": "Opened by hand.\n", "head": branch, "base": "main", "draft": "false", "checks": "[]", "review": "", "state": state} {
		f.set(repo, n, key, value)
	}
}

func shipURL(repo string, n int) string {
	return fmt.Sprintf("https://github.invalid/acme/%s/pull/%d", repo, n)
}
func titled(title, body string) proto.ShipRequest {
	return proto.ShipRequest{Title: &title, Body: &body}
}

func (f *shipFixture) ship(id string, wanted proto.ShipRequest) []*proto.Event {
	f.t.Helper()
	before := f.head(id)
	check(f.t, f.m.Ship(f.ctx, id, wanted))
	eventually(f.t, "ship finished", func() bool {
		idle, err := ask(f.ctx, f.m, id, func(d *driver) (bool, error) { return !d.shipping.isShipping(), nil })
		check(f.t, err)
		return idle
	})
	return f.log(id)[before:]
}

func (f *shipFixture) look(id string) []*proto.Event {
	f.t.Helper()
	before := f.head(id)
	check(f.t, f.m.pollPullRequests(f.ctx, id))
	return f.log(id)[before:]
}

func (f *shipFixture) turn(id, text string) []*proto.Event {
	f.t.Helper()
	before := f.head(id)
	f.send(id, text)
	return f.until(id, before, proto.SessionStatusReview)
}

func TestShipChangedReposAndLinkSiblings(t *testing.T) {
	f := shipping(t)
	detail := f.reviewed("api", "web", "docs", "tools")
	id, branch := detail.Session.ID, *detail.Session.Branch
	api, web, docs, tools := detail.Repos[0], detail.Repos[1], detail.Repos[2], detail.Repos[3]
	commitFile(t, web.Path, "src/page.txt", "By hand")
	writeFile(t, tools.Path, "scratch.txt", "mine")
	toolsHead := runGit(t, tools.Path, "rev-parse", "HEAD")
	body := "What it does.\n\nWith \"quotes\" and a \\."
	events := f.ship(id, titled("Add the thing", body))
	wantLabels(t, events, "pull_request_opened", "pull_request_opened", "pull_request_updated", "pull_request_updated", "session_status:shipping")
	for _, event := range events {
		equal(t, event.AgentID == nil && event.ParentID == nil, true)
	}
	shipped := f.get(id)
	equal(t, len(shipped.PullRequests), 2)
	for i, at := range []proto.SessionRepo{api, web} {
		pull := shipped.PullRequests[i]
		equal(t, pull, proto.PullRequest{SessionRepoID: at.ID, Number: 1, URL: shipURL(at.Name, 1), Title: "Add the thing", State: proto.PullRequestStateDraft, Checks: proto.CheckStateNone, Review: proto.ReviewStateNone, UpdatedAt: pull.UpdatedAt})
		first := events[i].Body.(*proto.EventPullRequestOpened).PullRequest
		equal(t, first.SessionRepoID, at.ID)
		equal(t, events[i+2].Body.(*proto.EventPullRequestUpdated).PullRequest, pull)
		equal(t, pull.UpdatedAt >= first.UpdatedAt, true)
		other := detail.Repos[1-i].Name
		equal(t, f.field(at.Name, 1, "body"), begin+body+"\n\n"+linksHeading+"- "+other+": "+shipURL(other, 1)+"\n"+end)
		for key, want := range map[string]string{"base": "main", "head": branch, "title": "Add the thing", "draft": "true"} {
			equal(t, f.field(at.Name, 1, key), want)
		}
		equal(t, f.tip(at.Name, branch), runGit(t, at.Path, "rev-parse", "HEAD"))
	}
	equal(t, runGit(t, api.Path, "log", "-1", "--format=%B"), "Add the thing\n\nCalin-Session: "+id)
	equal(t, runGit(t, api.Path, "show", "--name-only", "--format=", "HEAD"), "calin-mock-notes.md")
	equal(t, runGit(t, api.Path, "status", "--porcelain"), "")
	equal(t, runGit(t, api.Path, "log", "--format=%s"), "Add the thing\ninitial")
	equal(t, runGit(t, web.Path, "log", "--format=%s"), "By hand\ninitial")
	equal(t, f.tip("docs", branch)+f.tip("tools", branch), "")
	equal(t, runGit(t, docs.Path, "rev-parse", "HEAD"), *docs.BaseRef)
	equal(t, runGit(t, tools.Path, "rev-parse", "HEAD"), toolsHead)
	equal(t, runGit(t, tools.Path, "status", "--porcelain"), "?? scratch.txt")
	for _, at := range detail.Repos {
		equal(t, f.tip(at.Name, "main"), *at.BaseRef)
	}
	var calls []string
	for line := range strings.Lines(f.ghLog()) {
		repo, args, _ := strings.Cut(line, "\t")
		words := strings.Fields(args)
		if words[0] != "api" {
			calls = append(calls, repo+"\t"+strings.Join(words[:2], " "))
		}
	}
	equal(t, calls, []string{"\tauth status", "api\tpr list", "api\tpr create", "api\tpr view", "web\tpr list", "web\tpr create", "web\tpr view", "api\tpr edit", "web\tpr edit"})
	contains(t, f.ghLog(), "api\tpr create --base=main --head="+branch+" --title=Add the thing --body-file=- --draft\n")
}

func TestShipReportsFailedStepAndContinues(t *testing.T) {
	f := shipping(t)
	detail := f.reviewed("api", "web", "docs", "cli")
	id := detail.Session.ID
	web, docs, cli := detail.Repos[1], detail.Repos[2], detail.Repos[3]
	for _, r := range detail.Repos[1:] {
		writeFile(t, r.Path, "change.txt", "changed")
	}
	runGit(t, web.Path, "remote", "set-url", "origin", filepath.Join(f.gh, "gone.git"))
	runGit(t, docs.Path, "remote", "remove", "origin")
	runGit(t, cli.Path, "switch", "-qc", "elsewhere")
	events := f.ship(id, titled("Add the thing", "Body."))
	equal(t, len(events), 5)
	wantLabels(t, events[:1], "pull_request_opened")
	contains(t, label(events[1]), "error:could not ship web: push failed: ")
	contains(t, label(events[2]), "error:could not ship docs: push failed: ", "no `origin` remote")
	contains(t, label(events[3]), "error:could not ship cli: commit failed: ", "elsewhere")
	wantLabels(t, events[4:], "session_status:shipping")
	equal(t, len(f.get(id).PullRequests), 1)
	equal(t, f.get(id).Agents[0].Status, proto.AgentStatusIdle)
	equal(t, f.calls("web\t")+f.calls("docs\t")+f.calls("cli\t")+f.calls("api\tpr edit"), 0)
	equal(t, strings.Contains(f.field("api", 1, "body"), "Related"), false)
	equal(t, runGit(t, web.Path, "log", "--format=%s"), "Add the thing\ninitial")
	equal(t, runGit(t, cli.Path, "status", "--porcelain"), "?? change.txt")
	runGit(t, web.Path, "remote", "set-url", "origin", f.remotes["web"])
	events = f.ship(id, titled("Add the thing", "Body."))
	equal(t, len(events), 5)
	wantLabels(t, events[:1], "pull_request_opened")
	equal(t, events[0].Body.(*proto.EventPullRequestOpened).PullRequest.URL, shipURL("web", 1))
	contains(t, label(events[1]), "could not ship docs")
	contains(t, label(events[2]), "could not ship cli")
	wantLabels(t, events[3:], "pull_request_updated", "pull_request_updated")
	equal(t, f.tip("web", *web.Branch) != "", true)
	contains(t, f.field("api", 1, "body"), "- web: "+shipURL("web", 1))
	equal(t, len(f.get(id).PullRequests), 2)
}

func TestShipCommitAndPushTimeout(t *testing.T) {
	f := shippingWith(t, false, time.Hour, func(c *Config) { c.CommitTimeout = 1500 * time.Millisecond; c.PushTimeout = 1500 * time.Millisecond })
	detail := f.reviewed("api", "web", "docs")
	web, docs := detail.Repos[1], detail.Repos[2]
	hooks := t.TempDir()
	deliveryScript(t, hooks, "pre-commit", "exec sleep 30")
	runGit(t, web.Path, "config", "core.hooksPath", hooks)
	runGit(t, docs.Path, "config", "remote.origin.receivepack", deliveryScript(t, hooks, "silent", "exec sleep 30"))
	for _, r := range detail.Repos[1:] {
		writeFile(t, r.Path, "change.txt", "change")
	}
	started := time.Now()
	events := f.ship(detail.Session.ID, titled("Add the thing", "Body."))
	equal(t, time.Since(started) < 20*time.Second, true)
	equal(t, len(events), 4)
	wantLabels(t, events[:1], "pull_request_opened")
	contains(t, label(events[1]), "could not ship web: commit failed: ", "timed out after 1500 ms")
	contains(t, label(events[2]), "could not ship docs: push failed: `git push", "timed out after 1500 ms")
	wantLabels(t, events[3:], "session_status:shipping")
	equal(t, f.tip("api", *web.Branch) != "", true)
	equal(t, f.tip("docs", *docs.Branch), "")
	equal(t, runGit(t, docs.Path, "log", "--format=%s"), "Add the thing\ninitial")
	equal(t, runGit(t, web.Path, "log", "--format=%s"), "initial")
}

func TestShipDescriptionFailureAndRetry(t *testing.T) {
	f := shipping(t)
	detail := f.reviewed("api", "web")
	id := detail.Session.ID
	writeFile(t, detail.Repos[1].Path, "change.txt", "change")
	f.flag("fail-edit-web", true)
	wanted := titled("Add the thing", "Body.")
	events := f.ship(id, wanted)
	wantLabels(t, events[:3], "pull_request_opened", "pull_request_opened", "pull_request_updated")
	contains(t, label(events[3]), "error:could not ship web: description failed: ")
	wantLabels(t, events[4:], "session_status:shipping")
	equal(t, strings.Contains(f.field("web", 1, "body"), "Related"), false)
	events = f.ship(id, wanted)
	equal(t, len(events), 1)
	contains(t, label(events[0]), "error:could not ship web: description failed: ")
	f.flag("fail-edit-web", false)
	wantLabels(t, f.ship(id, wanted), "pull_request_updated")
	contains(t, f.field("web", 1, "body"), "- api: "+shipURL("api", 1))
}

func TestShipSkipsABranchWithNoCommitAheadAfterCommit(t *testing.T) {
	f := shipping(t)
	detail := f.reviewed("api")
	repo := detail.Repos[0]
	hooks := t.TempDir()
	deliveryScript(t, hooks, "post-commit", "git update-ref HEAD HEAD^")
	runGit(t, repo.Path, "config", "core.hooksPath", hooks)
	events := f.ship(detail.Session.ID, proto.ShipRequest{})
	wantLabels(t, events, "error:nothing to ship: no repository attached for writing differs from its base")
	equal(t, f.tip("api", *repo.Branch), "")
}

func TestShipNothingStaysInReview(t *testing.T) {
	f := shipping(t)
	tools := f.repo("tools")
	id := f.createIn("Look around", attach(f.repo("api")), attachIn(tools, proto.RepoModeLive))
	f.settleTurn(f.agent())
	writeFile(t, tools.Path, "scratch.txt", "mine")
	wantLabels(t, f.ship(id, proto.ShipRequest{}), "error:nothing to ship: no repository attached for writing differs from its base")
	f.wantStatus(id, proto.SessionStatusReview)
	before := f.head(id)
	f.send(id, "go on")
	wantLabels(t, f.until(id, before, proto.SessionStatusRunning), "user_message:go on", "session_status:running")
	equal(t, len(f.get(id).PullRequests), 0)
	equal(t, f.ghLog(), "\tauth status --active\n")
	equal(t, runGit(t, tools.Path, "status", "--porcelain"), "?? scratch.txt")
}

func TestShipRefusalsAndGitHubStatus(t *testing.T) {
	f := shipping(t)
	const unknown = "01ARZ3NDEKTSV4RRFFQ69G5FAV"
	ship := func(id string) error { return f.m.Ship(f.ctx, id, proto.ShipRequest{}) }
	refused(t, ship(unknown), core.NotFound, "")
	refused(t, f.m.RefreshPullRequests(f.ctx, unknown), core.NotFound, "")
	id := f.createIn("Work", attach(f.repo("api")))
	agent := f.agent()
	f.until(id, 0, proto.SessionStatusRunning)
	refusedSaying(t, ship(id), core.Conflict, "it is running")
	refused(t, f.m.RefreshPullRequests(f.ctx, id), core.Conflict, "")
	f.settleTurn(agent)
	head := f.head(id)
	refused(t, f.m.Ship(f.ctx, id, titled("One\nTwo", "")), core.Invalid, "the title must be a single line")
	refused(t, f.m.RefreshPullRequests(f.ctx, id), core.Conflict, "pull requests are only watched while the session is shipping; it is review")
	f.flag("signed-out", true)
	refusedSaying(t, ship(id), core.Conflict, "not signed in")
	contains(t, f.m.GitHubProblem(f.ctx), "not signed in")
	equal(t, f.head(id), head)
	equal(t, f.calls("api\t"), 0)
	f.flag("signed-out", false)
	events := f.ship(id, proto.ShipRequest{})
	contains(t, label(events[0]), "nothing to ship")
	equal(t, f.m.GitHubProblem(f.ctx), "")
	equal(t, f.calls("\tauth status"), 2)
	done := async(func() error { return f.m.Stop(f.ctx, id) })
	agent.obeyStop(t)
	check(t, finish(t, done))
	refusedSaying(t, ship(id), core.Conflict, "it is cancelled")
	missing := newFixture(t)
	id = missing.session("no gh here", "mock")
	missing.until(id, 0, proto.SessionStatusReview)
	refusedSaying(t, missing.m.Ship(missing.ctx, id, proto.ShipRequest{}), core.Conflict, "was not found")
	contains(t, missing.m.GitHubProblem(missing.ctx), "was not found")
}

func TestShipSerializesMessages(t *testing.T) {
	f := shipping(t)
	detail := f.reviewed("api")
	id := detail.Session.ID
	f.flag("hold", true)
	wanted := titled("Add the thing", "Body.")
	wanted.Draft = new(false)
	check(t, f.m.Ship(f.ctx, id, wanted))
	refusedSaying(t, f.m.Ship(f.ctx, id, titled("Again", "")), core.Conflict, "already being shipped")
	reason := f.removeWorktree(id, detail.Repos[0].ID, true, false)
	check(t, f.m.pollPullRequests(f.ctx, id))
	f.send(id, "meanwhile")
	f.flag("hold", false)
	equal(t, reason, "the session is working in its worktrees: wait until it is done")
	events := f.until(id, detail.Session.HeadSeq, proto.SessionStatusReview)
	wantLabels(t, events[:6], "user_message:meanwhile", "input_queued:shipping", "pull_request_opened", "session_status:shipping", "session_status:running", "agent_status:running")
	equal(t, f.calls("api\tpr create"), 1)
	equal(t, f.field("api", 1, "title"), "Add the thing")
	equal(t, f.field("api", 1, "draft"), "false")
	equal(t, runGit(t, detail.Repos[0].Path, "status", "--porcelain"), "M calin-mock-notes.md")
}

func TestShipStopRecordsOpenedPull(t *testing.T) {
	f := shipping(t)
	detail := f.reviewed("api", "web")
	id := detail.Session.ID
	writeFile(t, detail.Repos[1].Path, "page.txt", "page")
	f.flag("hold", true)
	check(t, f.m.Ship(f.ctx, id, titled("Add the thing", "Body.")))
	eventually(t, "first pull in flight", func() bool { return f.calls("api\tpr list") == 1 })
	stopping := make(chan struct{})
	check(t, f.m.tell(f.ctx, id, func(d *driver) error {
		job := d.shipping.ship
		cancel := job.cancel
		job.cancel = func() { cancel(); close(stopping) }
		return nil
	}))
	done := async(func() error { return f.m.Stop(f.ctx, id) })
	select {
	case <-stopping:
	case <-time.After(patience):
		t.Fatal("stop did not reach ship")
	}
	f.flag("hold", false)
	check(t, finish(t, done))
	events := f.until(id, detail.Session.HeadSeq, proto.SessionStatusCancelled)
	equal(t, len(bodiesOf[*proto.EventPullRequestOpened](events)), 1)
	equal(t, f.calls("api\tpr create"), 1)
	equal(t, f.calls("web\t"), 0)
	equal(t, f.tip("web", *detail.Session.Branch), "")
	equal(t, f.get(id).PullRequests[0].URL, shipURL("api", 1))
}

func TestShipAgainReusesPullsAndNeverForces(t *testing.T) {
	f := shipping(t)
	detail := f.reviewed("api", "web")
	id, branch := detail.Session.ID, *detail.Session.Branch
	api := detail.Repos[0].Path
	writeFile(t, detail.Repos[1].Path, "page.txt", "page")
	f.ship(id, titled("Add the thing", "What it does."))
	tip := f.tip("api", branch)
	turn := f.turn(id, "one more thing")
	wantLabels(t, turn[:3], "user_message:one more thing", "session_status:running", "agent_status:running")
	wantLabels(t, turn[len(turn)-2:], "agent_status:idle", "session_status:review")
	equal(t, len(f.get(id).PullRequests), 2)
	refused(t, f.m.RefreshPullRequests(f.ctx, id), core.Conflict, "")
	viewed := f.calls("api\tpr view")
	equal(t, len(f.look(id)), 0)
	equal(t, f.calls("api\tpr view"), viewed)
	f.set("api", 1, "body", f.field("api", 1, "body")+"\n\nReviewer note.\n")
	events := f.ship(id, titled("Second pass", "Now with more."))
	wantLabels(t, events, "pull_request_updated", "pull_request_updated", "session_status:shipping")
	equal(t, f.calls("api\tpr create")+f.calls("web\tpr create"), 2)
	equal(t, runGit(t, api, "log", "--format=%s"), "Second pass\nAdd the thing\ninitial")
	second := runGit(t, api, "rev-parse", "HEAD")
	equal(t, tip != second, true)
	equal(t, f.tip("api", branch), second)
	body := f.field("api", 1, "body")
	equal(t, body, begin+"Now with more.\n\n"+linksHeading+"- web: "+shipURL("web", 1)+"\n"+end+"\n\nReviewer note.")
	contains(t, f.field("web", 1, "body"), "\nNow with more.\n")
	equal(t, events[0].Body.(*proto.EventPullRequestUpdated).PullRequest.Title, "Add the thing")
	before := f.head(id)
	f.flag("hold", true)
	check(t, f.m.Ship(f.ctx, id, proto.ShipRequest{}))
	f.send(id, "and another")
	f.flag("hold", false)
	wantLabels(t, f.until(id, before, proto.SessionStatusRunning), "user_message:and another", "input_queued:shipping", "session_status:running")
	f.until(id, before, proto.SessionStatusReview)
	equal(t, f.field("api", 1, "body"), body)
	equal(t, f.tip("api", branch), second)
	other := t.TempDir()
	runGit(t, other, "clone", "-q", f.remotes["api"], ".")
	runGit(t, other, "switch", "-q", branch)
	runGit(t, other, "config", "user.name", "Test")
	runGit(t, other, "config", "user.email", "test@calin.invalid")
	theirs := commitFile(t, other, "theirs.txt", "Theirs")
	runGit(t, other, "push", "-q", "origin", branch)
	events = f.ship(id, proto.ShipRequest{})
	contains(t, label(events[0]), "error:could not ship api: push failed: ", "rejected")
	wantLabels(t, events[1:], "session_status:shipping")
	equal(t, f.tip("api", branch), theirs)
	equal(t, runGit(t, api, "log", "-1", "--format=%s"), "Add the thing")
}

func TestShipReusesOpenPull(t *testing.T) {
	f := shipping(t)
	detail := f.reviewed("api")
	branch := *detail.Session.Branch
	f.byHand("api", 1, "calin/something-else", "OPEN")
	f.byHand("api", 2, branch, "CLOSED")
	f.byHand("api", 3, branch, "OPEN")
	events := f.ship(detail.Session.ID, titled("Add the thing", "From Calin."))
	wantLabels(t, events, "pull_request_opened", "pull_request_updated", "session_status:shipping")
	found := events[0].Body.(*proto.EventPullRequestOpened).PullRequest
	equal(t, found.Number, uint32(3))
	equal(t, found.Title, "Opened by hand")
	equal(t, found.State, proto.PullRequestStateOpen)
	equal(t, f.calls("api\tpr create"), 0)
	equal(t, f.field("api", 3, "body"), begin+"From Calin.\n"+end+"\n\nOpened by hand.")
	equal(t, f.field("api", 2, "body"), "Opened by hand.")
	equal(t, f.tip("api", branch), runGit(t, detail.Repos[0].Path, "rev-parse", "HEAD"))
}

func TestPollCannotFinishAShipInProgress(t *testing.T) {
	f := shipping(t)
	id := f.reviewed("api").Session.ID
	f.ship(id, titled("Add the thing", "Body."))
	merged := f.get(id).PullRequests[0]
	merged.State = proto.PullRequestStateMerged
	f.flag("hold", true)
	defer f.flag("hold", false)
	check(t, f.m.Ship(f.ctx, id, titled("Again", "")))
	check(t, f.m.tell(f.ctx, id, func(d *driver) error {
		return d.onPolled([]proto.PullRequest{merged})
	}))
	f.wantStatus(id, proto.SessionStatusShipping)
}

func TestShipPollRecordsChangesAndEndsSession(t *testing.T) {
	f := shipping(t)
	detail := f.reviewed("api", "web")
	id := detail.Session.ID
	writeFile(t, detail.Repos[1].Path, "page.txt", "page")
	f.ship(id, titled("Add the thing", "Body."))
	views := f.calls("api\tpr view") + f.calls("web\tpr view")
	equal(t, len(f.look(id)), 0)
	equal(t, f.calls("api\tpr view")+f.calls("web\tpr view"), views+2)
	f.set("api", 1, "draft", "false")
	f.set("api", 1, "review", "APPROVED")
	f.set("api", 1, "checks", `[{"__typename":"CheckRun","status":"COMPLETED","conclusion":"SUCCESS"}]`)
	expected := f.get(id).PullRequests[0]
	events := f.look(id)
	wantLabels(t, events, "pull_request_updated")
	now := events[0].Body.(*proto.EventPullRequestUpdated).PullRequest
	equal(t, now.UpdatedAt >= expected.UpdatedAt, true)
	expected.State, expected.Checks, expected.Review, expected.UpdatedAt = proto.PullRequestStateOpen, proto.CheckStatePassing, proto.ReviewStateApproved, now.UpdatedAt
	equal(t, now, expected)
	equal(t, events[0].AgentID == nil && events[0].ParentID == nil, true)
	equal(t, f.get(id).PullRequests[0], now)
	equal(t, len(f.look(id)), 0)
	f.set("web", 1, "checks", `[{"__typename":"CheckRun","status":"IN_PROGRESS","conclusion":""}]`)
	before := f.head(id)
	check(t, f.m.RefreshPullRequests(f.ctx, id))
	events = f.untilLabel(id, before, "pull_request_updated")
	pending := events[0].Body.(*proto.EventPullRequestUpdated).PullRequest
	equal(t, pending.Checks, proto.CheckStatePending)
	equal(t, pending.SessionRepoID, detail.Repos[1].ID)
	f.set("api", 1, "state", "MERGED")
	f.flag("fail-view-web", true)
	events = f.look(id)
	wantLabels(t, events, "pull_request_updated")
	merged := events[0].Body.(*proto.EventPullRequestUpdated).PullRequest
	equal(t, merged.State, proto.PullRequestStateMerged)
	equal(t, merged.SessionRepoID, detail.Repos[0].ID)
	before = f.head(id)
	other := pending
	other.Number++
	check(t, f.m.tell(f.ctx, id, func(d *driver) error {
		return d.recordObserved([]proto.PullRequest{now, other})
	}))
	equal(t, f.head(id), before)
	equal(t, len(f.look(id)), 0)
	f.wantStatus(id, proto.SessionStatusShipping)
	views = f.calls("api\tpr view")
	f.flag("fail-view-web", false)
	equal(t, len(f.look(id)), 0)
	equal(t, f.calls("api\tpr view"), views)
	f.set("web", 1, "state", "CLOSED")
	events = f.look(id)
	wantLabels(t, events, "pull_request_updated", "agent_status:done", "session_status:done")
	equal(t, events[0].Body.(*proto.EventPullRequestUpdated).PullRequest.State, proto.PullRequestStateClosed)
	done := f.get(id)
	equal(t, done.Session.Status, proto.SessionStatusDone)
	equal(t, done.Agents[0].Status, proto.AgentStatusDone)
	equal(t, done.PullRequests[0].State, proto.PullRequestStateMerged)
	equal(t, done.PullRequests[1].State, proto.PullRequestStateClosed)
	check(t, f.archive(id, false))
	old := f.ghLog()
	equal(t, len(f.look(id)), 0)
	equal(t, f.ghLog(), old)
	refused(t, f.m.Ship(f.ctx, id, proto.ShipRequest{}), core.Conflict, "")
	refused(t, f.m.RefreshPullRequests(f.ctx, id), core.Conflict, "")
	refused(t, f.message(id, "too late"), core.Conflict, "")
	check(t, f.archive(id, true))
	check(t, f.archive(id, false))
	contains(t, strings.Join(labels(f.turn(id, "one more thing")), ","), "session_status:running")
}

func TestShipPollTimerAndRestart(t *testing.T) {
	f := shippingWith(t, false, 50*time.Millisecond, nil)
	id := f.reviewed("api").Session.ID
	f.ship(id, titled("Add the thing", "Body."))
	head := f.head(id)
	f.set("api", 1, "draft", "false")
	events := f.untilLabel(id, head, "pull_request_updated")
	equal(t, events[0].Body.(*proto.EventPullRequestUpdated).PullRequest.State, proto.PullRequestStateOpen)
	f.shutdown()
	f.set("api", 1, "state", "MERGED")
	f.fixture = f.restart(options{config: func(c *Config) { c.GHBin = filepath.Join(f.gh, "gh"); c.PullRequestPoll = time.Hour }})
	events = f.until(id, head+1, proto.SessionStatusDone)
	equal(t, events[0].Body.(*proto.EventPullRequestUpdated).PullRequest.State, proto.PullRequestStateMerged)
	equal(t, f.get(id).PullRequests[0].State, proto.PullRequestStateMerged)
	before, log := f.head(id), f.ghLog()
	check(t, f.m.pollShipping(f.ctx))
	f.stepOver(id)
	equal(t, f.ghLog(), log)
	equal(t, f.head(id), before)
}

func TestShipDryRun(t *testing.T) {
	f := shippingWith(t, true, 20*time.Millisecond, nil)
	detail := f.reviewed("api", "web")
	id := detail.Session.ID
	equal(t, detail.Session.Runner, "mock")
	writeFile(t, detail.Repos[1].Path, "page.txt", "page")
	equal(t, f.m.GitHubProblem(f.ctx), "")
	events := f.ship(id, proto.ShipRequest{Title: new("Add the thing"), Body: new("Body."), Draft: new(false)})
	wantLabels(t, events, "pull_request_opened", "pull_request_opened", "pull_request_updated", "pull_request_updated", "session_status:shipping")
	shipped := f.get(id)
	equal(t, len(shipped.PullRequests), 2)
	for i, p := range shipped.PullRequests {
		at := detail.Repos[i]
		equal(t, p, proto.PullRequest{SessionRepoID: at.ID, Number: 1, URL: "https://example.invalid/" + at.Name + "/pull/1", Title: "Add the thing", State: proto.PullRequestStateDraft, Checks: proto.CheckStateNone, Review: proto.ReviewStateNone, UpdatedAt: p.UpdatedAt})
		equal(t, runGit(t, at.Path, "log", "--format=%s"), "Add the thing\ninitial")
		equal(t, f.tip(at.Name, *at.Branch), "")
	}
	check(t, f.m.RefreshPullRequests(f.ctx, id))
	equal(t, len(f.look(id)), 0)
	equal(t, f.head(id), shipped.Session.HeadSeq)
	f.turn(id, "one more thing")
	events = f.ship(id, proto.ShipRequest{})
	wantLabels(t, events, "pull_request_updated", "session_status:shipping")
	equal(t, events[0].Body.(*proto.EventPullRequestUpdated).PullRequest.URL, "https://example.invalid/api/pull/1")
	equal(t, len(strings.Split(runGit(t, detail.Repos[0].Path, "log", "--format=%s"), "\n")), 3)
	wanted := request("Next", "mock")
	wanted.Repos = []proto.AttachRepoRequest{{RepoID: detail.Repos[0].RepoID}}
	next := f.create(wanted).Session
	f.until(next.ID, 0, proto.SessionStatusReview)
	events = f.ship(next.ID, proto.ShipRequest{})
	wantLabels(t, events, "pull_request_opened", "session_status:shipping")
	opened := events[0].Body.(*proto.EventPullRequestOpened).PullRequest
	equal(t, opened.Title, next.Title)
	equal(t, opened.URL, "https://example.invalid/api/pull/2")
	equal(t, f.ghLog(), "")
}

func TestShipSkipsImportedBeforeGitHub(t *testing.T) {
	f := shipping(t)
	detail := f.reviewed("api")
	id := detail.Session.ID
	f.ship(id, proto.ShipRequest{})
	f.shutdown()
	writeFile(t, f.m.store.Home().SessionDir(id), "imported.json", "{}")
	before := f.ghLog()
	f.fixture = f.restart(options{config: func(c *Config) { c.GHBin = filepath.Join(f.gh, "gh") }})
	check(t, f.m.pollShipping(f.ctx))
	refused(t, f.m.Ship(f.ctx, id, proto.ShipRequest{}), core.Conflict, refusedImported)
	refused(t, f.m.RefreshPullRequests(f.ctx, id), core.Conflict, refusedImported)
	refused(t, f.m.pollPullRequests(f.ctx, id), core.Conflict, refusedImported)
	equal(t, f.ghLog(), before)
	equal(t, f.m.hasDriver(id), false)
}

func TestShipGitHubTimeoutReleasesWorktree(t *testing.T) {
	f := shippingWith(t, false, time.Hour, func(c *Config) { c.GHTimeout = time.Second })
	id := f.reviewed("api").Session.ID
	f.flag("hold", true)
	events := f.ship(id, proto.ShipRequest{})
	equal(t, len(events), 1)
	contains(t, label(events[0]), "could not ship api: pull request failed: ", "no answer within 1 seconds")
	f.wantStatus(id, proto.SessionStatusReview)
	f.flag("hold", false)
	wantLabels(t, f.ship(id, proto.ShipRequest{}), "pull_request_opened", "session_status:shipping")
}
