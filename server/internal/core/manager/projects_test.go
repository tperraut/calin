package manager

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"calin/internal/core"
	"calin/internal/git"
	"calin/internal/proto"
)

func TestProjectViewFailures(t *testing.T) {
	gh := newWorkGH(t)
	f := gh.project()
	gh.set("view-fail", scopeFailure)
	view, err := f.m.ProjectView(f.ctx)
	check(t, err)
	equal(t, view.Configured && view.Board == nil, true)
	equal(t, *view.Problem, "the GitHub token cannot read projects")
	equal(t, *view.Command, "gh auth refresh -s read:project")
	gh.set("view-fail", projectMissing)
	view, err = f.m.ProjectView(f.ctx)
	check(t, err)
	equal(t, view.Command == nil && strings.Contains(*view.Problem, "`acme/3`"), true)
}

func TestMoveRefusedWhenStatusFieldDisappears(t *testing.T) {
	gh := newWorkGH(t)
	gh.set("items.json", `{"items":[{"id":"I"}]}`)
	script := deliveryText(t, "testdata/work-gh")
	gh.set("gh", strings.Replace(script, `"project field-list")`, `"project field-list")
  if [ -e "$root/read" ]; then echo '{"fields":[]}'; exit; fi
  touch "$root/read";`, 1))
	f := gh.project()
	refused(t, f.m.MoveProjectItem(f.ctx, "I", "d"), core.Conflict, "the project has no Status field")
	equal(t, len(gh.calls("project item-edit")), 0)
}

func TestProjectDryRun(t *testing.T) {
	f, api, id := issueSession(t)
	ctx, m := f.ctx, f.m
	view, err := m.ProjectView(ctx)
	check(t, err)
	equal(t, !view.Configured && view.Board == nil, true)
	refused(t, m.MoveProjectItem(ctx, "x", "y"), core.Conflict, "")
	_, err = m.UpdateSettings(ctx, proto.Settings{GithubProject: new("not a project")})
	refused(t, err, core.Invalid, "")
	issues := f.openIssues(false, false)
	equal(t, issues.ProjectFields == nil, true)
	for _, v := range issues.Items {
		equal(t, v.Sprint == nil, true)
	}
	f.configure(proto.Settings{GithubProject: new("acme/1")})
	issues = f.openIssues(false, false)
	equal(t, *issues.ProjectFields, true)
	four, three := issues.Items[0], issues.Items[1]
	equal(t, four.Sprint.Title, "Sprint 25")
	equal(t, *four.Priority.Color, proto.ChoiceColorRed)
	equal(t, *four.Status.Color, proto.ChoiceColorYellow)
	equal(t, three.Sprint == nil && three.Status == nil && three.Priority == nil, true)
	mine := f.openIssues(true, false)
	equal(t, len(mine.Items) > 0 && len(mine.Items) < len(issues.Items), true)
	for _, v := range mine.Items {
		equal(t, slices.Contains(*v.Issue.Assignees, "sample-user"), true)
	}
	view, err = m.ProjectView(ctx)
	check(t, err)
	equal(t, *view.Project, "acme/1")
	board := view.Board
	equal(t, len(board.Statuses), 4)
	equal(t, board.Items[0].Sessions[0].SessionID, id)
	five := board.Items[3]
	equal(t, *five.Number, uint32(5))
	equal(t, *five.RepoID, api.ID)
	done := board.Statuses[3].ID
	check(t, m.MoveProjectItem(ctx, five.ID, done))
	refused(t, m.MoveProjectItem(ctx, five.ID, "nope"), core.Missing, "")
	refused(t, m.MoveProjectItem(ctx, "nope", done), core.Missing, "")
	for range 2 {
		check(t, m.AddToProject(ctx, itemRef(api, proto.WorkKindIssue, 3)))
	}
	view, err = m.ProjectView(ctx)
	check(t, err)
	equal(t, *view.Board.Items[3].StatusID, done)
	equal(t, len(view.Board.Items), 6)
	equal(t, *view.Board.Items[5].Number, uint32(3))
}

func TestProjectStatus(t *testing.T) {
	var statuses []proto.ProjectStatus
	for i, name := range []string{"Todo", "In progress", "In review", "Done"} {
		statuses = append(statuses, proto.ProjectStatus{ID: fmt.Sprint(i), Name: name})
	}
	equal(t, autoStatus(statuses, new("0"), proto.PullRequestStateOpen), new("2"))
	equal(t, autoStatus(statuses, new("2"), proto.PullRequestStateDraft) == nil, true)
	equal(t, autoStatus(statuses, nil, proto.PullRequestStateMerged), new("3"))
	equal(t, autoStatus(statuses, new("3"), proto.PullRequestStateMerged) == nil, true)
	equal(t, autoStatus(statuses, new("0"), proto.PullRequestStateClosed) == nil, true)
	equal(t, autoStatus(statuses[:2], new("0"), proto.PullRequestStateOpen), new("1"))
}

func TestProjectAutoMove(t *testing.T) {
	gh := newWorkGH(t)
	f := gh.start().gitHubTree()
	gh.set("items.json", `{"items":[{"id":"I","content":{"type":"PullRequest","repository":"ACME/api","number":1}}]}`)
	f.linkOpened(f.root.id, 1)
	f.m.board.repo(f.m.ListRepos()[0].ID).storeList(git.AllPullRequests, []proto.WorkPullRequest{listedPull(1, proto.PullRequestStateOpen)}, nil)
	setting := proto.Settings{GithubProject: new("acme/1")}
	f.configure(setting)
	f.m.projectAutoMove(f.ctx)
	equal(t, len(gh.calls("project ")), 0)
	setting.ProjectAutoMove = new(true)
	f.configure(setting)
	f.m.projectAutoMove(f.ctx)
	equal(t, len(gh.calls("project item-edit")), 1)
	equal(t, strings.Contains(gh.calls("project item-edit")[0], "--single-select-option-id=r"), true)
	f.shutdown()
	writeFile(t, core.NewHome(f.dir).SessionDir(f.root.id), "imported.json", "{}")
	next := f.restart(options{config: gh.config})
	next.m.projectAutoMove(next.ctx)
	equal(t, len(gh.calls("project item-edit")), 1)
}

func TestImpactPrompt(t *testing.T) {
	detail := proto.PullRequestDetail{PullRequest: listedPull(7, proto.PullRequestStateOpen)}
	detail.PullRequest.Title = "Add the thing"
	for n := range 205 {
		detail.Files = append(detail.Files, proto.ChangedPath{Path: fmt.Sprintf("src/f%d.rs", n), Additions: 1})
	}
	prompt := impactPrompt(detail)
	wantParts(t, prompt, "pull request #7: Add the thing", "gh pr diff 7", "`src/f0.rs` (+1 −0)", "… and 5 more", "What changed", "Who is affected", "Risks", "What to test", "Evidence")
	equal(t, strings.Contains(prompt, "src/f204.rs"), false)
}

func TestImpactReport(t *testing.T) {
	f, api, plain := issueSession(t)
	started, err := f.m.StartImpactReport(f.ctx, api.ID, 6, nil)
	check(t, err)
	id := started.Session.ID
	equal(t, strings.HasPrefix(started.Session.Title, "Impact report #6"), true)
	wantParts(t, started.Session.Prompt, "gh pr diff 6")
	f.until(id, 0, proto.SessionStatusReview)
	equal(t, f.get(id).Repos[0].Mode, proto.RepoModeRead)
	report, err := f.m.ImpactReport(f.ctx, id)
	check(t, err)
	equal(t, report.RepoID, api.ID)
	equal(t, report.Number, uint32(6))
	wantParts(t, *report.Markdown, "**What to test.**")
	for _, message := range []struct{ agent, text string }{{leadIn(t, f.log(id)), "Final report"}, {"helper", "Subagent notes"}} {
		body := &proto.EventItemCompleted{Item: saidItem(message.agent, message.text)}
		_, err := f.m.store.Append(f.ctx, id, byAgent(&message.agent, body, nil))
		check(t, err)
	}
	report, err = f.m.ImpactReport(f.ctx, id)
	check(t, err)
	equal(t, report.Markdown, new("Final report"))
	link := f.prDetail(api.ID, 6).PullRequest.Sessions[0]
	equal(t, link.SessionID, id)
	equal(t, link.Origin, proto.LinkOriginImpact)
	_, err = f.m.ImpactReport(f.ctx, plain)
	refused(t, err, core.Missing, "")
	_, err = f.m.StartImpactReport(f.ctx, api.ID, 99, nil)
	refused(t, err, core.Missing, "")
}
