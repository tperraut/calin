package manager

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"calin/internal/proto"
)

const commitFlow = `
version: 1
name: Commit twice
nodes:
  - { id: start, type: start }
  - { id: work, type: agent, prompt: "{{task}}" }
  - { id: save, type: commit, message: "Save: {{task}}" }
  - { id: again, type: commit, message: "Nothing is left" }
  - { id: ok, type: end }
  - { id: odd, type: end, status: failed }
edges:
  - { from: start, to: work }
  - { from: work.done, to: save }
  - { from: save.done, to: again }
  - { from: save.nothing, to: odd }
  - { from: again.nothing, to: ok }
  - { from: again.done, to: odd }
`

// hook makes every commit of a clone and of its worktrees run script first.
func (f *flow) hook(repo proto.Repo, script string) {
	f.t.Helper()
	hooks := f.t.TempDir()
	runGit(f.t, repo.Path, "config", "core.hooksPath", hooks)
	check(f.t, os.WriteFile(filepath.Join(hooks, "pre-commit"), []byte("#!/bin/sh\n"+script+"\n"), 0o755))
}

func TestACommitNodeCommitsWhatThereIsAndSaysWhenThereIsNothing(t *testing.T) {
	f := newFlow(t, map[string]string{"commit": commitFlow})
	api, docs := f.repo("api"), f.repo("docs")
	wanted := onWorkflow("commit", "Add the file")
	// Attached for reading: never committed to.
	wanted.Repos = []proto.AttachRepoRequest{attach(api), attachIn(docs, proto.RepoModeRead)}
	id := f.create(wanted).Session.ID
	lead := f.lead()
	lead.prompt()
	worktree := lead.params.Cwd
	writeFile(t, worktree, "added.txt", "new\n")
	writeFile(t, docs.Path, "scratch.txt", "the user's own\n")
	lead.answer("Added it.")

	events := f.reviewed(id)
	wantFinish(t, events, proto.WorkflowStatusSuccess, "")
	wantLeft(t, events, "save", [2]string{"done", "committed in api"})
	wantLeft(t, events, "again", [2]string{"nothing", "nothing to commit"})
	equal(t, runGit(t, worktree, "log", "-1", "--format=%s"), "Save: Add the file")
	equal(t, runGit(t, worktree, "status", "--porcelain"), "")
	equal(t, runGit(t, worktree, "rev-list", "--count", "HEAD"), "2")
	// The repo attached for reading was left as the user had it.
	equal(t, runGit(t, docs.Path, "status", "--porcelain"), "?? scratch.txt")
	equal(t, runGit(t, docs.Path, "rev-list", "--count", "HEAD"), "1")
}

func TestACommitThatGitRefusesFailsTheNodeWithTheReason(t *testing.T) {
	f := newFlow(t, map[string]string{"commit": commitFlow})
	api := f.repo("api")
	f.hook(api, "echo refused by the hook >&2\nexit 1")
	id := f.follow("commit", "Add the file", api)
	lead := f.lead()
	lead.prompt()
	worktree := lead.params.Cwd
	writeFile(t, worktree, "added.txt", "new\n")
	lead.answer("Added it.")

	events := f.reviewed(id)
	took := left(events, "save")
	equal(t, len(took), 1)
	equal(t, took[0][0], "failed")
	wantPrefix(t, took[0][1], "api: ")
	equal(t, strings.HasSuffix(took[0][1], "commit --quiet --message=<message>` failed…"), true)
	wantFinish(t, events, proto.WorkflowStatusFailed, "node `save` left through `failed`, which has no outgoing edge")
	// Nothing was committed.
	equal(t, runGit(t, worktree, "rev-list", "--count", "HEAD"), "1")
}

func TestACommitUnderWayWhenTheSessionStopsIsMadeAndSaysNothing(t *testing.T) {
	f := newFlow(t, map[string]string{"commit": commitFlow})
	api, gate := f.repo("api"), t.TempDir()
	f.hook(api, "touch "+gate+"/begun; while [ ! -e "+gate+"/go ]; do sleep 0.01; done")
	id := f.follow("commit", "Add the file", api)
	lead := f.lead()
	lead.prompt()
	worktree := lead.params.Cwd
	writeFile(t, worktree, "added.txt", "new\n")
	lead.answer("Added it.")
	eventually(t, "the commit runs", func() bool { return exists(gate + "/begun") })
	stopping := async(func() error { return f.m.Stop(f.ctx, id) })
	lead.obeyStop(t)
	check(t, finish(t, stopping))
	events := f.log(id)
	wantSteps(t, lastOf(events, 5),
		"workflow_node:save:started",
		"workflow_node:save:finished",
		"workflow_finished:failed",
		"agent_status:stopped",
		"session_status:cancelled",
	)
	writeFile(t, gate, "go", "")
	eventually(t, "the commit is made", func() bool { return runGit(t, worktree, "rev-list", "--count", "HEAD") == "2" })
	f.stepOver(id)
	equal(t, f.head(id), lastSeq(events))
}

const shipFlow = `
version: 1
name: Ship it
nodes:
  - { id: start, type: start }
  - { id: work, type: agent, prompt: "{{task}}" }
  - { id: ship, type: ship, title: "Ship: {{task}}" }
  - { id: after, type: agent, prompt: "Announce {{nodes.ship.urls}}" }
  - { id: ok, type: end }
edges:
  - { from: start, to: work }
  - { from: work.done, to: ship }
  - { from: ship.done, to: after }
  - { from: after.done, to: ok }
`

func TestAShipNodeInDryRunRecordsPullRequestsAndTheSessionEndsInShipping(t *testing.T) {
	f := newFlowWith(t, options{dryRun: true}, "", map[string]string{"ship": shipFlow})
	wanted := request("Add the thing", "")
	wanted.Workflow = new("ship")
	wanted.Repos = []proto.AttachRepoRequest{attach(f.repo("api"))}
	id := f.create(wanted).Session.ID
	events := f.until(id, 0, proto.SessionStatusShipping)

	wantFinish(t, events, proto.WorkflowStatusSuccess, "")
	const url = "https://example.invalid/api/pull/1"
	wantLeft(t, events, "ship", [2]string{"done", "1 pull request"})
	opened := bodiesOf[*proto.EventPullRequestOpened](events)
	equal(t, len(opened), 1)
	equal(t, opened[0].PullRequest.URL, url)
	// No `review` on the way: the run ends where the pull requests are.
	equal(t, anyLabel(events, func(label string) bool { return label == "session_status:review" }), false)
	wantSteps(t, lastOf(events, 4),
		"workflow_node:ok:started",
		"workflow_node:ok:finished",
		"workflow_finished:success",
		"session_status:shipping",
	)
	// The node after it was told where the pull requests are.
	equal(t, linesOfCalin(events), []string{"Add the thing", "Announce " + url})
	detail := f.get(id)
	equal(t, detail.Session.Status, proto.SessionStatusShipping)
	equal(t, len(detail.PullRequests), 1)
	equal(t, detail.PullRequests[0].Title, "Ship: Add the thing")
	run := f.run(id)
	equal(t, run.Status, proto.WorkflowStatusSuccess)
	// The mock agent took two turns.
	if run.CostUSD < 0.0249 || run.CostUSD > 0.0251 {
		t.Fatalf("the run cost %v", run.CostUSD)
	}
	f.wantReindexed(id)
}

func TestAShipNodeFailsWhenNoPullRequestCanBeOpened(t *testing.T) {
	// Outside dry run, with a GitHub CLI that does not exist.
	f := newFlow(t, map[string]string{"ship": shipFlow})
	id := f.follow("ship", "Add the thing", f.repo("api"))
	lead := f.lead()
	lead.prompt()
	lead.answer("Added.")
	events := f.reviewed(id)
	wantFinish(t, events, proto.WorkflowStatusFailed, "node `ship` left through `failed`, which has no outgoing edge")
	took := left(events, "ship")
	equal(t, len(took), 1)
	equal(t, took[0][0], "failed")
	wantPrefix(t, took[0][1], "pull requests cannot be opened: ")
	equal(t, len(f.get(id).PullRequests), 0)
}

func TestAPullRequestIsNamedAfterTheFirstLineThatSaysSomething(t *testing.T) {
	for title, want := range map[string]string{
		"Ship it": "Ship it", "\n  \n  Ship it  \nand more": "Ship it", " \n ": "Calin session", "": "Calin session",
	} {
		equal(t, firstLine(title), want)
	}
}

func TestACheckHasATimeLimitACappedOutputAndARepoToRunIn(t *testing.T) {
	f := newFlow(t, map[string]string{"checks": `
version: 1
name: Checks
nodes:
  - { id: start, type: start }
  - { id: slow, type: check, command: "echo begun; sleep 30; echo never", timeout_seconds: 1 }
  - { id: loud, type: check, command: "i=0; while [ $i -lt 9000 ]; do echo line-$i; i=$((i+1)); done; exit 4" }
  - { id: where, type: check, command: "basename $(dirname $(dirname $(pwd))); cat marker.txt", repo: web }
  - { id: nowhere, type: check, command: "true", repo: gone }
  - id: tell
    type: agent
    prompt: "slow=[{{nodes.slow.exit_code}}] {{nodes.slow.output}}loud=[{{nodes.loud.exit_code}}] where=[{{nodes.where.exit_code}}] {{nodes.where.output}}nowhere={{nodes.nowhere.output}}"
  - { id: end, type: end }
edges:
  - { from: start, to: slow }
  - { from: slow.fail, to: loud }
  - { from: loud.fail, to: where }
  - { from: where.pass, to: nowhere }
  - { from: nowhere.fail, to: tell }
  - { from: tell.done, to: end }
`})
	api, web := f.repo("api"), f.repo("web")
	writeFile(t, web.Path, "marker.txt", "in web\n")
	runGit(t, web.Path, "add", "-A")
	runGit(t, web.Path, "commit", "-q", "-m", "marker")
	id := f.follow("checks", "check", api, web)
	lead := f.lead()
	equal(t, lead.prompt(), "slow=[] begun\n[stopped: the check ran longer than 1 s]\nloud=[4] where=[0] web\nin web\n"+
		"nowhere=no repository named gone is attached to this session")
	lead.answer("Told.")
	events := f.reviewed(id)

	ran := checksIn(t, events)
	// A check without a place to run runs nothing.
	equal(t, len(ran), 3)
	equal(t, ran[0].status, proto.ItemStatusFailed)
	equal(t, ran[0].output, "begun\n[stopped: the check ran longer than 1 s]\n")
	// The last 16 KiB, which is where a failing command says why.
	equal(t, ran[1].status, proto.ItemStatusFailed)
	equal(t, len(ran[1].output), 16*1024)
	equal(t, strings.HasSuffix(ran[1].output, "line-8998\nline-8999\n"), true)
	equal(t, ran[2], ranCheck{"basename $(dirname $(dirname $(pwd))); cat marker.txt", proto.ItemStatusCompleted, "web\nin web\n"})
	wantLeft(t, events, "slow", [2]string{"fail", "timed out in api after 1 s: `echo begun; sleep 30; echo never`"})
	// Without `repo`, the primary repo's worktree.
	first := bodiesOf[*proto.EventItemStarted](events)[0].Item.Content.(*proto.ContentTool)
	equal(t, first.Name, "check")
	equal(t, strings.Contains(string(first.Input), `"repo":"api"`), true)
}

const defaultChecks = `
version: 1
name: Each repo's own checks
nodes:
  - { id: start, type: start }
  - { id: work, type: agent, prompt: "{{task}}" }
  - { id: tests, type: check }
  - { id: retry, type: loop, max: 3 }
  - { id: fix, type: agent, prompt: "exit {{nodes.tests.exit_code}}: {{nodes.tests.output}}" }
  - { id: end, type: end }
edges:
  - { from: start, to: work }
  - { from: work.done, to: tests }
  - { from: tests.fail, to: retry }
  - { from: retry.repeat, to: fix }
  - { from: fix.done, to: tests }
  - { from: tests.pass, to: end }
`

const declaredChecks = `
repos:
  api: { checks: ["echo api-one", "test -f ok.txt || { echo api-two is broken; exit 3; }"] }
  web: { checks: "echo web-one >> ../web-ran.txt; echo web-one" }
  docs: { checks: "echo docs-one" }
  plain: {}
`

func TestWithoutACommandACheckRunsTheChecksOfEachChangedRepoInOrder(t *testing.T) {
	f := newFlowWith(t, options{}, declaredChecks, map[string]string{"defaults": defaultChecks})
	repos := []proto.Repo{f.repo("api"), f.repo("web"), f.repo("docs"), f.repo("plain")}
	_, err := f.m.RefreshRepos(f.ctx)
	check(t, err)
	id := f.follow("defaults", "change two repos", repos...)
	lead := f.lead()
	lead.prompt()
	tree := func(name string) string { return f.repoNamed(id, name).Path }
	// `api`, `web` and `plain` change; `docs` does not.
	for _, name := range []string{"api", "web", "plain"} {
		writeFile(t, tree(name), "change.txt", "x\n")
	}
	lead.answer("Changed.")

	// The first repo's second check fails: nothing after it runs.
	equal(t, lead.prompt(), "exit 3: api-two is broken\n")
	marker := filepath.Join(filepath.Dir(tree("web")), "web-ran.txt")
	equal(t, exists(marker), false)
	writeFile(t, tree("api"), "ok.txt", "x\n")
	lead.answer("Mended.")
	events := f.reviewed(id)
	wantFinish(t, events, proto.WorkflowStatusSuccess, "")

	const apiTwo = "test -f ok.txt || { echo api-two is broken; exit 3; }"
	equal(t, checksIn(t, events), []ranCheck{
		{"echo api-one", proto.ItemStatusCompleted, "api-one\n"},
		{apiTwo, proto.ItemStatusFailed, "api-two is broken\n"},
		{"echo api-one", proto.ItemStatusCompleted, "api-one\n"},
		{apiTwo, proto.ItemStatusCompleted, ""},
		// `docs` did not change and `plain` declares none.
		{"echo web-one >> ../web-ran.txt; echo web-one", proto.ItemStatusCompleted, "web-one\n"},
	})
	written, err := os.ReadFile(marker)
	check(t, err)
	equal(t, string(written), "web-one\n")
	took := left(events, "tests")
	equal(t, len(took), 2)
	equal(t, took[0][0], "fail")
	wantPrefix(t, took[0][1], "failed in api (exit status 3)")
	equal(t, took[1], [2]string{"pass", "3 commands passed"})
}

func TestASessionWithNoChangedRepoPassesItsChecks(t *testing.T) {
	f := newFlowWith(t, options{}, declaredChecks, map[string]string{"defaults": defaultChecks})
	api := f.repo("api")
	_, err := f.m.RefreshRepos(f.ctx)
	check(t, err)
	id := f.follow("defaults", "change nothing", api)
	lead := f.lead()
	lead.prompt()
	lead.answer("Left it alone.")
	events := f.reviewed(id)
	wantFinish(t, events, proto.WorkflowStatusSuccess, "")
	equal(t, len(checksIn(t, events)), 0)
	wantLeft(t, events, "tests", [2]string{"pass", "nothing to check"})
}

func TestTheChecksOfARepoWhoseWorkIsCommittedStillRun(t *testing.T) {
	f := newFlowWith(t, options{}, declaredChecks, map[string]string{"defaults": defaultChecks})
	docs := f.repo("docs")
	_, err := f.m.RefreshRepos(f.ctx)
	check(t, err)
	id := f.follow("defaults", "change and commit", docs)
	lead := f.lead()
	lead.prompt()
	runGit(t, lead.params.Cwd, "commit", "-q", "--allow-empty", "-m", "work")
	lead.answer("Committed.")
	events := f.reviewed(id)
	equal(t, checksIn(t, events), []ranCheck{{"echo docs-one", proto.ItemStatusCompleted, "docs-one\n"}})
	wantLeft(t, events, "tests", [2]string{"pass", "passed"})
}

func TestAShipNodeAsksAgainWhetherGitHubCanBeUsed(t *testing.T) {
	gh := newWorkGH(t)
	f := newFlowWith(t, options{config: gh.config}, "", map[string]string{"ship": shipFlow})
	id := f.follow("ship", "a task")
	lead := f.lead()
	lead.prompt()
	gh.set("unsigned", "")
	contains(t, f.m.GitHubProblem(f.ctx), "not signed in")
	gh.clear("unsigned")
	lead.answer("added")
	wantLeft(t, f.reviewed(id), "ship", [2]string{"failed", "no pull request was opened"})
}

func TestARunTakesTheEndOfAShipItStarted(t *testing.T) {
	d := &driver{}
	equal(t, d.runShipped(), false)
	for _, pulls := range [][]proto.PullRequest{nil, {{URL: "one"}, {URL: "two"}}} {
		d.pullRequests = pulls
		d.workflow.run = &run{waits: shipWait{"ship"}}
		equal(t, d.runShipped(), true)
	}
}

func TestAGateTakesNoAnswerToAnotherQuestion(t *testing.T) {
	w := workflowState{run: &run{waits: answerWait{node: "gate", questionID: "own", gate: true}}}
	equal(t, w.answered("other", gateApprove, nil), false)
	equal(t, w.answered("own", gateApprove, nil), true)
}

func TestALeadThatRestsLeavesItsNodeWithWhatItSaid(t *testing.T) {
	d := &driver{}
	d.workflow.run = &run{waits: &leadWait{node: "work", said: "done"}}
	d.leadRested()
	equal(t, d.workflow.run.done, agentResult("work", nil, "done"))
}
