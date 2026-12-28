package manager

import (
	"fmt"
	"testing"

	"calin/internal/core"
	"calin/internal/proto"
)

const createdPullURL = "https://github.com/acme/api/pull/12"
const createdOutput = "\nCreating pull request for tp-fix into main in acme/api\n\n" + createdPullURL + "\n"

func (f *fixture) gitHubTree() *tree {
	f.m.SetToolEndpoint(toolsURL)
	clones := f.t.TempDir()
	repo := f.registerGitHub(clones, "api")
	wanted := requestIn(proto.PermissionModeAutonomous, "start", "puppet")
	wanted.Repos = []proto.AttachRepoRequest{attach(repo)}
	f.create(wanted)
	return &tree{f, clones, f.play()}
}

func (f *fixture) registerGitHub(clones, name string) proto.Repo {
	path := gitRepo(f.t, clones, name)
	runGit(f.t, path, "remote", "add", "origin", "git@github.com:acme/"+name+".git")
	repo, err := f.m.RegisterRepo(f.ctx, proto.RegisterRepoRequest{Path: path})
	check(f.t, err)
	return repo
}

func shellItem(id, script, output string, status proto.ItemStatus) proto.Item {
	return proto.Item{ID: id, Status: status, Content: &proto.ContentTool{Name: "Bash", ToolKind: proto.ToolKindExecute, Title: script, Input: fmt.Appendf(nil, `{"command":%q}`, script), Output: &output}}
}

func (p *played) shell(script, output string) {
	id := fmt.Sprintf("call-%d", len(script))
	p.event(p.f.t, &proto.EventItemStarted{Item: shellItem(id, script, "", proto.ItemStatusRunning)}, &proto.EventItemCompleted{Item: shellItem(id, script, output, proto.ItemStatusCompleted)})
}

func TestCreatedPull(t *testing.T) {
	f := newFixture(t).gitHubTree()
	id := f.root.id
	head := f.head(id)
	f.root.shell("cd api && git push -u origin tp-fix && gh pr create --draft --title 'Fix it' --fill", createdOutput)
	events := f.untilLabel(id, head, "work_linked")
	wantLabels(t, events, "item_started", "item_completed", "work_linked")
	equal(t, events[2].ParentID, &events[1].ID)
	equal(t, events[2].AgentID, &f.root.ref.AgentID)
	repo := f.m.ListRepos()[0]
	d := f.get(id)
	equal(t, len(d.Links), 1)
	equal(t, d.Links[0], proto.WorkLink{SessionID: id, RepoID: repo.ID, Number: 12, Kind: proto.WorkKindPullRequest, Title: "Fix it", URL: createdPullURL, Origin: proto.LinkOriginOpened, LinkedAt: d.Links[0].LinkedAt})
	equal(t, d.Session.LinkedPullRequests, []proto.WorkRef{itemRef(repo, proto.WorkKindPullRequest, 12)})
	card := f.cards(id)[0]
	equal(t, card.Unread, new(true))
	equal(t, card.Title, "Fix it")
	equal(t, card.Sessions[0].Origin, proto.LinkOriginOpened)
	refused(t, f.m.Unlink(f.ctx, id, itemRef(repo, proto.WorkKindPullRequest, 12)), core.Conflict, "")
}

func TestCreatedIssueAndReindex(t *testing.T) {
	f := newFixture(t).gitHubTree()
	id := f.root.id
	head := f.head(id)
	f.root.shell("gh pr create --title 'Fix it' --fill", createdOutput)
	f.root.shell("gh issue create --title 'Flaky test' --body 'seen twice'", "https://github.com/acme/api/issues/7\n")
	events := f.events(id, head, func(e *proto.Event) bool {
		l, ok := e.Body.(*proto.EventWorkLinked)
		return ok && l.Link.Kind == proto.WorkKindIssue
	})
	wantLabels(t, events, "item_started", "item_completed", "work_linked", "item_started", "item_completed", "work_linked")
	d := f.get(id)
	equal(t, len(d.Links), 2)
	equal(t, d.Links[1].Origin, proto.LinkOriginOpened)
	equal(t, d.Session.LinkedIssues, []proto.LinkedIssue{{RepoID: f.m.ListRepos()[0].ID, Number: 7, Title: "Flaky test"}})
	sessions, err := f.m.sessionsByItem(f.ctx, f.m.ListRepos()[0].ID)
	check(t, err)
	equal(t, sessions[workItem{proto.WorkKindIssue, 7}][0].SessionID, id)
	f.shutdown()
	rebuilt, err := reindexed(t, f.dir).Session(f.ctx, id)
	check(t, err)
	equal(t, rebuilt.Links, d.Links)
	equal(t, rebuilt.Session.LinkedIssues, d.Session.LinkedIssues)
	equal(t, rebuilt.Session.LinkedPullRequests, d.Session.LinkedPullRequests)
}

func TestNotCreated(t *testing.T) {
	f := newFixture(t).gitHubTree()
	p := f.root
	p.shell("gh pr create --fill", "https://github.com/evil/repo/pull/1\n")
	p.shell("gh pr view 12", createdOutput)
	p.shell("gh pr list --json url -q '.[].url'", "https://github.com/acme/api/pull/13\n")
	p.shell("echo gh pr create && echo https://github.com/acme/api/pull/14", "gh pr create\nhttps://github.com/acme/api/pull/14\n")
	p.shell("gh pr create --web", "Opening github.com/acme/api/pull/new/x in your browser.\n")
	search := shellItem("search", "gh pr create", createdOutput, proto.ItemStatusCompleted)
	search.Content.(*proto.ContentTool).ToolKind = proto.ToolKindFetch
	noCommand := shellItem("missing", "gh pr create", createdOutput, proto.ItemStatusCompleted)
	noCommand.Content.(*proto.ContentTool).Input = []byte("{}")
	p.event(t, &proto.EventItemCompleted{Item: noCommand})
	p.event(t, &proto.EventItemCompleted{Item: shellItem("failed", "gh pr create --fill", createdOutput, proto.ItemStatusFailed)}, &proto.EventItemCompleted{Item: search})
	p.endTurn()
	equal(t, len(f.get(p.id).Links), 0)
	equal(t, len(bodiesOf[*proto.EventWorkLinked](f.log(p.id))), 0)
}

func TestCreatedOnce(t *testing.T) {
	f := newFixture(t).gitHubTree()
	p := f.root
	repo := f.m.ListRepos()[0]
	seen := seenPullRequest{repo.ID, 12, createdPullURL, "Fix it", "elsewhere"}
	n, err := f.m.linkByBranch(f.ctx, seen)
	check(t, err)
	equal(t, n, 0)
	equal(t, len(f.get(p.id).Links), 0)
	p.shell("git push origin HEAD:elsewhere && gh pr create --head elsewhere --fill", createdOutput)
	p.shell("gh pr create --fill --draft", createdOutput)
	p.endTurn()
	equal(t, len(f.get(p.id).Links), 1)
	seen.branch = *f.get(p.id).Repos[0].Branch
	n, err = f.m.linkByBranch(f.ctx, seen)
	check(t, err)
	equal(t, n, 0)
	link, err := f.m.AgentLinkPullRequest(f.ctx, p.ref, ReviewTarget{URL: createdPullURL})
	check(t, err)
	equal(t, link, f.get(p.id).Links[0])
	equal(t, link.Origin, proto.LinkOriginOpened)
	equal(t, link.Title, "#12")
	equal(t, len(bodiesOf[*proto.EventWorkLinked](f.log(p.id))), 1)
}

func TestCreatedBySubagent(t *testing.T) {
	f := newFixture(t).gitHubTree()
	p := f.root
	head := f.head(p.id)
	p.event(t, &proto.EventItemStarted{Item: shellItem("task-1", "explore", "", proto.ItemStatusRunning)})
	p.emit(t, subagentStart("k1", nil, "coder", "task-1"), bySubagent("k1", &proto.EventItemCompleted{Item: shellItem("sub-1", "gh pr create --fill", createdOutput, proto.ItemStatusCompleted)}))
	events := f.untilLabel(p.id, head, "work_linked")
	linked := events[len(events)-1]
	equal(t, linked.AgentID, events[len(events)-2].AgentID)
	equal(t, *linked.AgentID == p.ref.AgentID, false)
	equal(t, len(f.get(p.id).Links), 1)
}

func TestCreatedByChild(t *testing.T) {
	f := newFixture(t).gitHubTree()
	child := f.dispatch("Write the docs")
	_, err := f.m.AgentLinkPullRequest(f.ctx, child.ref, ReviewTarget{URL: createdPullURL})
	refused(t, err, core.Conflict, "only the lead of the team links pull requests for review: this is a child session")
	head := f.head(child.id)
	child.shell("gh pr create --title 'Docs' --fill", createdOutput)
	f.untilLabel(child.id, head, "work_linked")
	equal(t, len(f.get(child.id).Links), 1)
	equal(t, len(f.get(f.root.id).Links), 0)
	equal(t, f.cards(f.root.id)[0].Sessions[0].SessionID, child.id)
}
