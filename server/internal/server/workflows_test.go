package server

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"calin/internal/proto"
)

const gatedWorkflow = `version: 1
name: Gated
description: One turn, a check and a gate.
budget_usd: 3
nodes:
 - { id: start, type: start }
 - { id: work, type: agent, prompt: "{{task}}" }
 - { id: tests, type: check, command: "true" }
 - { id: retry, type: loop, max: 2 }
 - { id: gate, type: gate, message: "Good enough?" }
 - { id: end, type: end }
edges:
 - { from: start, to: work }
 - { from: work.done, to: tests }
 - { from: tests.pass, to: gate }
 - { from: tests.fail, to: retry }
 - { from: retry.repeat, to: work }
 - { from: gate.approve, to: end }
`

func (m *managed) workflowHome() string {
	home := m.clone(m.t.TempDir(), "home")
	dir := home + "/.calin/workflows/"
	m.write(dir+"gated.yaml", gatedWorkflow)
	m.write(dir+"broken.yml", "version: 3\nname: Broken\nnodes:\n - { id: a, type: agent }\nedges: []\n")
	m.configure(fmt.Sprintf(`{"home_repo":%q}`, home))
	return dir
}

func TestWorkflowCatalog(t *testing.T) {
	m := manage(t, managedOptions{})
	const path = "/workflows"
	bare := getList[proto.WorkflowInfo](m, path)
	equal(t, len(bare), 1)
	equal(t, bare[0].ID == "quick" && bare[0].Builtin, true)
	equal(t, len(bare[0].Graph.Nodes), 3)
	dir := m.workflowHome()
	list := getList[proto.WorkflowInfo](m, path)
	equal(t, len(list), 3)
	equal(t, list[0].ID+","+list[1].ID+","+list[2].ID, "quick,broken,gated")
	broken, g := list[1], list[2]
	equal(t, g.Name, "Gated")
	equal(t, *g.Description, "One turn, a check and a gate.")
	equal(t, *g.BudgetUSD, 3)
	equal(t, !g.Builtin && g.Problem == nil, true)
	equal(t, len(g.Graph.Nodes), 6)
	equal(t, len(g.Graph.Edges), 6)
	equal(t, g.Graph.Nodes[1].Kind, "agent")
	reject := g.Graph.Nodes[4].Ports[1]
	equal(t, reject.Failure && reject.Name == "reject", true)
	equal(t, broken.Graph == nil && strings.Contains(*broken.Problem, "\n"), true)
	m.write(dir+"gated.yaml", strings.Replace(gatedWorkflow, "name: Gated", "name: Gated twice", 1))
	equal(t, getList[proto.WorkflowInfo](m, path)[2].Name, "Gated twice")
	check(t, os.Remove(dir+"broken.yml"))
	m.expect(200, "POST", "/repos/refresh", "")
	equal(t, len(getList[proto.WorkflowInfo](m, path)), 2)
	m.expect(405, "POST", path, "")
}

func TestWorkflowChoice(t *testing.T) {
	m := manage(t, managedOptions{})
	m.workflowHome()
	for workflow, why := range map[string]string{"nope": "unknown workflow nope", "broken": "version"} {
		w := m.expect(400, "POST", "/sessions", fmt.Sprintf(`{"prompt":"do it","workflow":%q}`, workflow))
		equal(t, strings.Contains(w.Body.String(), why), true)
	}
	m.expect(400, "POST", "/sessions", `{"prompt":"p","workflow":7}`)
	equal(t, len(getList[proto.Session](m, "/sessions")), 0)
	for _, body := range []string{`{"prompt":"plain"}`, `{"prompt":"plain","workflow":"quick"}`} {
		s := m.create(body)
		equal(t, s.Workflow == nil, true)
		m.review(s.ID)
		path := "/sessions/" + s.ID
		m.expect(404, "GET", path+"/workflow", "")
		for _, e := range getOne[proto.ConversationSnapshot](m, path+"/conversation?full=true").Events {
			_, started := e.Body.(*proto.EventWorkflowStarted)
			_, node := e.Body.(*proto.EventWorkflowNode)
			_, finished := e.Body.(*proto.EventWorkflowFinished)
			if started || node || finished {
				t.Fatal("quick workflow ran")
			}
		}
	}
	m.expect(404, "GET", "/sessions/"+unknownSession+"/workflow", "")
}

func TestWorkflowGate(t *testing.T) {
	m := manage(t, managedOptions{})
	m.workflowHome()
	s := m.create(`{"prompt":"Add it","workflow":"gated"}`)
	equal(t, *s.Workflow, "gated")
	equal(t, *m.waitStatus(s.ID, "waiting").Session.Workflow, "gated")
	equal(t, *getList[proto.Session](m, "/sessions")[0].Workflow, "gated")
	base := "/sessions/" + s.ID
	run := getOne[proto.WorkflowRun](m, base+"/workflow")
	equal(t, run.WorkflowID, "gated")
	equal(t, run.Name, "Gated")
	equal(t, run.Status, "running")
	equal(t, *run.BudgetUSD, 3)
	equal(t, run.CostUSD, 0.0125)
	equal(t, len(run.Nodes), len(run.Graph.Nodes))
	for i, want := range []proto.NodeRunState{"finished", "finished", "finished", "idle", "active", "idle"} {
		equal(t, run.Nodes[i].State, want)
	}
	equal(t, *run.Nodes[3].Iteration, 0)
	equal(t, *run.Nodes[3].Max, 2)
	equal(t, len(run.Taken), 3)
	event := m.eventAfter(s.ID, 0, func(body proto.EventBody) bool { _, ok := body.(*proto.EventQuestionAsked); return ok })
	q := event.Body.(*proto.EventQuestionAsked).Question
	equal(t, q.Gate, true)
	equal(t, q.Text, "Good enough?")
	equal(t, strings.Join(q.Options, ","), "approve,reject")
	answer := base + "/questions/" + q.ID
	for _, bad := range []string{`{"answer":"maybe"}`, `{"answer":"yes","comment":"approve"}`, `{"answer":" "}`, `{"comment":"no answer"}`} {
		m.expect(400, "POST", answer, bad)
	}
	equal(t, m.detail(s.ID).Session.Status, "waiting")
	m.expect(404, "POST", base+"/questions/nope", `{"answer":"approve"}`)
	m.expect(202, "POST", answer, `{"answer":"approve","comment":"ship it"}`)
	m.review(s.ID)
	m.expect(409, "POST", answer, `{"answer":"reject"}`)
	done := getOne[proto.WorkflowRun](m, base+"/workflow")
	equal(t, done.Status, "success")
	equal(t, done.Reason == nil, true)
	equal(t, *done.Nodes[4].LastPort, "approve")
	equal(t, *done.Nodes[4].Outcome, "approve: ship it")
	equal(t, len(done.Taken), 4)
}

func TestParallelLimit(t *testing.T) {
	m := manage(t, managedOptions{})
	equal(t, *getOne[proto.Settings](m, "/settings").MaxParallel, 4)
	for _, bad := range []string{"0", "65", "-1", `"many"`} {
		m.expect(400, "PUT", "/settings", `{"max_parallel":`+bad+"}")
	}
	equal(t, *m.configure(`{"max_parallel":1}`).MaxParallel, 1)
}

func TestCountOfTheTasksARestartStops(t *testing.T) {
	m := manage(t, managedOptions{})
	m.configure(`{"max_parallel":1}`)
	m.review(m.start("done already"))
	for _, one := range []struct {
		prompt string
		mode   proto.PermissionMode
		status proto.SessionStatus
	}{
		{"ask me", proto.PermissionModeAsk, proto.SessionStatusWaiting},
		{"demo: ponder", proto.PermissionModeAutonomous, proto.SessionStatusRunning},
		{"next", proto.PermissionModeAutonomous, proto.SessionStatusQueued},
	} {
		m.reaches(m.startAs(one.prompt, one.mode), one.status)
	}
	equal(t, getOne[proto.UpdateStatus](m, "/update").RunningTasks, 3)
}

func TestQueueBehindWorkflow(t *testing.T) {
	m := manage(t, managedOptions{})
	home := m.clone(t.TempDir(), "home")
	m.write(home+"/.calin/workflows/hold.yaml", `version: 1
name: Hold a slot
nodes:
 - { id: start, type: start }
 - { id: hold, type: agent, prompt: "{{task}}" }
 - { id: end, type: end }
edges:
 - { from: start, to: hold }
 - { from: hold.done, to: end }
`)
	m.configure(fmt.Sprintf(`{"home_repo":%q,"max_parallel":1}`, home))
	id := m.create(`{"prompt":"hold demo: ponder","workflow":"hold"}`).ID
	m.eventAfter(id, 0, func(body proto.EventBody) bool { _, ok := body.(*proto.EventItemDelta); return ok })
	var ids []string
	for _, prompt := range []string{"second", "third"} {
		s := m.create(fmt.Sprintf(`{"prompt":%q}`, prompt))
		equal(t, s.Status, "queued")
		m.eventAfter(s.ID, 0, func(b proto.EventBody) bool { _, ok := b.(*proto.EventUserMessage); return ok })
		first := getOne[proto.ConversationSnapshot](m, "/sessions/"+s.ID+"/conversation?full=true").Events[0].Body.(*proto.EventSessionStatus)
		equal(t, first.Status, "queued")
		equal(t, strings.HasPrefix(*first.Reason, "waiting for a slot"), true)
		ids = append(ids, s.ID)
	}
	m.expect(202, "POST", "/sessions/"+ids[0]+"/stop", "")
	equal(t, len(m.waitStatus(ids[0], "cancelled").Agents), 0)
	equal(t, m.detail(ids[1]).Session.Status, "queued")
	m.expect(202, "POST", "/sessions/"+id+"/stop", "")
	m.review(ids[1])
	run := getOne[proto.WorkflowRun](m, "/sessions/"+id+"/workflow")
	equal(t, run.Status, "failed")
	equal(t, *run.Reason, "the session was stopped")
}

func TestSaveWorkflow(t *testing.T) {
	m := manage(t, managedOptions{})
	action := func(id string, commit bool) string {
		return fmt.Sprintf(`{"action":"save_workflow","workflow_id":%q,"commit":%t}`, id, commit)
	}
	body := func(commit bool, yaml string) string { return fmt.Sprintf(`{"yaml":%q,"commit":%t}`, yaml, commit) }
	save := func(status int, id string, commit bool, yaml string) proto.SavedWorkflow {
		w := m.confirmed(status, "PUT", "/workflows/"+id, action(id, commit), body(commit, yaml))
		if status == 200 {
			return read[proto.SavedWorkflow](t, w, 200)
		}
		return proto.SavedWorkflow{}
	}
	m.expect(403, "PUT", "/workflows/try", body(true, gatedWorkflow))
	m.confirmed(403, "PUT", "/workflows/try", action("try", false), body(true, gatedWorkflow))
	checked := postOK[proto.WorkflowCheck](m, "/workflows/check", fmt.Sprintf(`{"yaml":%q}`, gatedWorkflow))
	equal(t, len(checked.Problems), 0)
	equal(t, len(checked.Draft) > 0, true)
	rendered := postOK[proto.WorkflowCheck](m, "/workflows/check", fmt.Sprintf(`{"draft":%s}`, checked.Draft))
	equal(t, len(rendered.Problems), 0)
	save(409, "try", false, gatedWorkflow)
	home := m.clone(t.TempDir(), "home")
	m.write(home+"/other.txt", "staged\n")
	m.git(home, "add", "other.txt")
	m.configure(fmt.Sprintf(`{"home_repo":%q}`, home))
	save(400, "quick", false, gatedWorkflow)
	save(400, "try", false, "version: 1\n")
	m.expect(404, "GET", "/workflows/try/source", "")
	saved := save(200, "try", true, gatedWorkflow)
	equal(t, saved.Created && saved.Commit != nil, true)
	equal(t, saved.Path, ".calin/workflows/try.yaml")
	equal(t, m.git(home, "show", "--name-only", "--format=%s", "HEAD"), "feat(workflows): add try\n\n.calin/workflows/try.yaml")
	equal(t, m.git(home, "diff", "--cached", "--name-only"), "other.txt")
	equal(t, getOne[proto.WorkflowSource](m, "/workflows/try/source").YAML, gatedWorkflow)
	equal(t, getList[proto.WorkflowInfo](m, "/workflows")[1].ID, "try")
	again := save(200, "try", false, strings.Replace(gatedWorkflow, "Gated", "Tried", 1))
	equal(t, !again.Created && again.Commit == nil, true)
	equal(t, m.git(home, "status", "--porcelain", "--", ".calin"), "M .calin/workflows/try.yaml")
	outside := t.TempDir() + "/outside.txt"
	m.write(outside, "secret\n")
	check(t, os.Symlink(outside, home+"/.calin/workflows/linked.yaml"))
	code := m.call("GET", "/workflows/linked/source", "").Code
	equal(t, code >= 400 && code < 500, true)
	save(400, "linked", false, gatedWorkflow)
	equal(t, contents(t, outside), "secret\n")
}
