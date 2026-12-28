package server

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"calin/internal/agents"
	"calin/internal/core"
	"calin/internal/proto"
)

const unknownSession = "01ARZ3NDEKTSV4RRFFQ69G5FAV"

func TestChildLinksNothing(t *testing.T) {
	a := lead(t, managedOptions{})
	_, child := a.dispatches("Review")
	wantIn(t, child.refused("link_pull_request", `{"repo":"web","number":5}`), "only the lead")
	equal(t, len(a.detail().Links)+len(child.detail().Links), 0)
}

func TestCompactionSuggestions(t *testing.T) {
	a := lead(t, managedOptions{})
	_, child := a.dispatches("Write")
	for _, name := range toolNames(t, child.rpc("2", "tools/list", "null")) {
		equal(t, name != "decide_compaction", true)
	}
	compact := fmt.Sprintf(`{"session_id":%q,"decision":"compact"}`, child.id)
	wantIn(t, child.refused("decide_compaction", compact), "root planner")
	child.emit(agents.CompactionAvailable(true), agents.Event{Body: &proto.EventContextUsage{UsedTokens: 51, MaxTokens: 200}}, agents.TurnEnded{})
	a.reaches(child.id, proto.SessionStatusReview)

	text := a.does("team_options", "{}")
	wantIn(t, text, "51/200", "decide_compaction")
	note := text[strings.LastIndex(text, "\n\n"):]
	wantIn(t, note, "51/200")
	equal(t, strings.Contains(a.does("team_options", "{}"), "51/200"), false)

	equal(t, a.refused("decide_compaction", fmt.Sprintf(`{"session_id":%q,"decision":"force"}`, child.id)), "Choose compact, defer or decline.")
	equal(t, a.does("decide_compaction", fmt.Sprintf(`{"session_id":%q,"decision":"defer"}`, child.id)), "Deferred. You can decide again later.")
	equal(t, a.does("decide_compaction", compact), "Requested compaction at a safe turn boundary.")
	equal(t, child.input(), agents.Input(agents.Compact{}))
	child.emit(agents.TurnEnded{})
	events := a.until(child.id, 0, func(e *proto.Event) bool {
		compaction, ok := e.Body.(*proto.EventCompaction)
		return ok && compaction.Action == proto.CompactionActionFailed && compaction.Context == nil
	})
	a.reaches(child.id, proto.SessionStatusReview)
	sent := 0
	for _, e := range events {
		if _, ok := e.Body.(*proto.EventMessageSent); ok {
			sent++
		}
	}
	equal(t, sent, 1)
}

func TestDispatchAndReport(t *testing.T) {
	a := lead(t, managedOptions{})
	// Uncommitted work in the parent's worktree is said, not handed over.
	put(t, a.params.Cwd, "scratch.txt", "wip")
	text, child := a.dispatches("Write the docs")
	wantStart(t, text, fmt.Sprintf("Dispatched child session \"Write the docs\" (id %s) on capture.\nIt works on a branch of its own that starts at your current commit in: api (commit ", child.id))
	wantIn(t, text, "Note: your worktree of api has uncommitted changes.", "end your turn")

	listed := child.detail().Session
	equal(t, *listed.ParentSessionID, a.id)
	equal(t, listed.RootSessionID, a.id)
	equal(t, listed.Title, "Write the docs")

	// A child has `report`, and without the planner role cannot dispatch.
	wantIn(t, child.refused("dispatch", `{"title":"x","brief":"y"}`), "whose role may not dispatch")
	equal(t, child.refused("report", "{}"), "report needs `summary`: a string that is not blank.")
	equal(t, child.does("report", `{"summary":"Wrote the page.\nNothing left."}`),
		"Recorded. It is delivered to the agent that dispatched you, with your branch names, when this turn ends. End your turn now.")
	wantIn(t, a.refused("report", `{"summary":"done"}`), "nobody to report to")

	// The parent is busy: the report reaches it when its turn ends.
	child.emit(agents.TurnEnded{})
	a.reaches(child.id, proto.SessionStatusReview)
	a.emit(agents.TurnEnded{})
	handed := a.message()
	wantStart(t, handed, "[Calin] Report from child session \"Write the docs\" (review)\n\nWrote the page.\n")
	wantIn(t, handed, "- api: branch `calin/", "nothing to merge")

	for _, title := range []string{"two", "three", "four", "five"} {
		a.dispatches(title)
	}
	wantIn(t, a.refused("dispatch", `{"title":"six","brief":"too many"}`), "4 child sessions of this session are still running", "End your turn")
}

func TestDispatchWithoutRepo(t *testing.T) {
	a := lead(t, managedOptions{})
	text := a.does("dispatch", `{"title":"t","brief":"b","repos":[],"runner":"capture","model":"fast","effort":"low"}`)
	child := a.next()
	equal(t, text, fmt.Sprintf("Dispatched child session \"t\" (id %s) on capture · fast.\nIt was given no repository: it works in an empty folder of its own.\nIts report will be delivered to you as a message when it finishes. Do not wait or poll for it: finish what you can do yourself, then end your turn.", child.id))
	equal(t, *child.params.Effort, proto.EffortLow)
	equal(t, a.refused("dispatch", `{"title":"t","brief":"b","effort":"huge"}`), "`effort` must be \"low\", \"medium\", \"high\" or \"xhigh\", not \"huge\".")
	equal(t, a.refused("dispatch", `{"title":"t","brief":"b","effort":1}`), "`effort` must be \"low\", \"medium\", \"high\" or \"xhigh\", not 1.")
}

func TestPlannerChildDispatches(t *testing.T) {
	a := lead(t, managedOptions{})
	as := func(title, role string) string {
		return fmt.Sprintf(`{"title":%q,"brief":"Do the thing.","role":%q}`, title, role)
	}
	a.does("dispatch", as("Plan", "planner"))
	planner := a.next()
	a.does("dispatch", as("Code", "coder"))
	coder := a.next()
	wantIn(t, coder.refused("dispatch", as("No", "coder")), "whose role may not dispatch")
	planner.does("dispatch", as("Nested", "coder"))
	nested := a.next().detail().Session
	equal(t, *nested.ParentSessionID, planner.id)
	equal(t, nested.RootSessionID, a.id)
}

func TestToolRefusals(t *testing.T) {
	a := lead(t, managedOptions{})
	for _, args := range []string{"{}", `{"brief":"no title"}`, `{"title":"  ","brief":"blank title"}`, `{"title":7,"brief":"not a string"}`} {
		equal(t, a.refused("dispatch", args), "dispatch needs `title`: a string that is not blank.")
	}
	equal(t, a.refused("dispatch", `{"title":"t"}`), "dispatch needs `brief`: a string that is not blank.")
	for _, repos := range []string{`"api"`, `["api",3]`} {
		equal(t, a.refused("dispatch", `{"title":"t","brief":"b","repos":`+repos+`}`), "`repos` must be a list of strings.")
	}
	wantIn(t, a.refused("dispatch", `{"title":"t","brief":"b","repos":["nope"]}`), "no repository named nope is attached to this session", "Attached: api.")
	// `docs` joins read-only: not something a child can be given.
	a.does("attach_repo", `{"name":"docs","mode":"read"}`)
	wantIn(t, a.refused("dispatch", `{"title":"t","brief":"b","repos":["docs"]}`), "docs is attached to this session in read mode", "write mode")
	sessions, err := a.manager.List(t.Context())
	check(t, err)
	equal(t, len(sessions), 1)

	equal(t, a.refused("send_message", `{"text":"hi"}`), "send_message needs `to`: a string that is not blank.")
	equal(t, a.refused("send_message", `{"to":"user"}`), "send_message needs `text`: a string that is not blank.")
	equal(t, a.refused("send_message", `{"to":"user","text":"hi","question":"yes"}`), "`question` must be true or false.")
	wantIn(t, a.refused("send_message", `{"to":"user","text":"hi","question":true}`), "ask_user")
	const toParent = `{"to":"parent","text":"hi"}`
	wantIn(t, a.refused("send_message", toParent), "has no parent")
	_, child := a.dispatches("Helper")
	wantIn(t, a.refused("send_message", `{"to":"`+unknownSession+`","text":"hi"}`),
		"is not `parent`, `user` or the id of a session of your team", child.id+" (\"Helper\")")
	equal(t, a.does("send_message", `{"to":"user","text":"FYI","question":false}`), "Noted for the user. It shows in the transcript; the user is not asked to answer. Use ask_user when you need an answer.")
	const sent = "Sent. It is delivered to that agent as its next input."
	equal(t, a.does("send_message", fmt.Sprintf(`{"to":%q,"text":"Use tabs."}`, child.id)), sent)
	equal(t, child.does("send_message", toParent), sent)

	equal(t, a.refused("ask_user", `{"question":""}`), "ask_user needs `question`: a string that is not blank.")
	equal(t, a.refused("ask_user", `{"question":"Which?","options":"a or b"}`), "`options` must be a list of strings.")
	wantIn(t, a.does("ask_user", `{"question":"Which?","options":["a","b"]}`), "End your turn now")
	wantIn(t, a.refused("ask_user", `{"question":"And?"}`), "a question to the user is already open")

	// A tool this server does not have is a protocol error, not a tool error.
	equal(t, a.rpc("9", "tools/call", `{"name":"merge","arguments":{}}`).Error.Code, -32602)
}

func TestInternalFailureIsNotTold(t *testing.T) {
	const said = "Calin could not do this because of an internal error. Tell the user."
	equal(t, failureText("t", errors.New("disk /secret broke")), said)
	equal(t, failureText("t", core.Errorf(core.IO, "disk /secret broke")), said)
	equal(t, failureText("t", fmt.Errorf("wrapped: %w", core.Errorf(core.Invalid, "no"))), "no")
}

func TestCancelChild(t *testing.T) {
	a := lead(t, managedOptions{})
	_, child := a.dispatches("Too slow")
	a.reaches(child.id, proto.SessionStatusRunning)
	const allDone = `{"steps":[{"title":"Build","state":"done"}]}`
	wantIn(t, a.refused("set_steps", allDone), child.id+" (\"Too slow\", running)", "cancel_child")
	equal(t, a.refused("cancel_child", "{}"), "cancel_child needs `session_id`: a string that is not blank.")
	wantIn(t, a.refused("cancel_child", `{"session_id":"`+unknownSession+`"}`), "is not a child session you dispatched")
	wantIn(t, child.refused("cancel_child", fmt.Sprintf(`{"session_id":%q}`, a.id)), "is the session that dispatched you")

	target := fmt.Sprintf(`{"session_id":%q}`, child.id)
	obeyed := make(chan struct{})
	go func() {
		defer close(obeyed)
		<-child.io.Ready()
		if _, told := child.io.Receive().(agents.Stop); told {
			child.io.Emit(agents.Exited{})
		}
	}()
	equal(t, a.does("cancel_child", target), "Cancelled. The child and the sessions it still had at work have stopped. Its report (cancelled) is delivered to you as a message, with its branch names.")
	<-obeyed
	a.reaches(child.id, proto.SessionStatusCancelled)
	wantIn(t, a.refused("cancel_child", target), "cancelled")
	equal(t, a.does("send_message", fmt.Sprintf(`{"to":%q,"text":"hi"}`, child.id)), "Recorded, but that session is cancelled: nobody will act on the note.")

	a.does("set_steps", allDone)
	a.emit(agents.TurnEnded{})
	wantStart(t, a.message(), "[Calin] Report from child session \"Too slow\" (cancelled)")
}

func TestQuestion(t *testing.T) {
	a := lead(t, managedOptions{})
	text := a.does("ask_user", `{"question":"Which color?","options":["blue","red"]}`)
	var question proto.Question
	a.until(a.id, 0, func(e *proto.Event) bool {
		asked, ok := e.Body.(*proto.EventQuestionAsked)
		if ok {
			question = asked.Question
		}
		return ok
	})
	equal(t, question.Text, "Which color?")
	same(t, question.Options, []string{"blue", "red"})
	equal(t, text, "The question was put to the user (question "+question.ID+"). End your turn now: the answer arrives as your next message.")
	a.emit(agents.TurnEnded{})
	a.reaches(a.id, proto.SessionStatusWaiting)

	a.needs("POST", "/sessions/{id}/questions/{question_id}")
	path := "/sessions/" + a.id + "/questions/" + question.ID
	for _, refusal := range []struct {
		path, body string
		code       int
	}{
		{path, `{"answer":"  "}`, 400},
		{path, `{"text":"blue"}`, 400},
		{"/sessions/" + a.id + "/questions/nope", `{"answer":"blue"}`, 404},
		{"/sessions/" + unknownSession + "/questions/" + question.ID, `{"answer":"blue"}`, 404},
	} {
		status(t, a.call("POST", refusal.path, refusal.body), refusal.code)
	}
	status(t, a.call("GET", path, ""), 405)
	w := a.call("POST", path, `{"answer":"blue"}`)
	status(t, w, 202)
	equal(t, w.Body.Len(), 0)
	equal(t, a.message(), "[Calin] The user answered: blue")
	a.reaches(a.id, proto.SessionStatusRunning)
	equal(t, a.detail().Agents[0].ID, a.params.AgentID)
	status(t, a.call("POST", path, `{"answer":"red"}`), 409)
	answers := 0
	for _, e := range a.log(a.id) {
		if answered, ok := e.Body.(*proto.EventQuestionAnswered); ok {
			answers++
			equal(t, answered.Answer, "blue")
			equal(t, answered.By, proto.DecisionSourceUser)
		}
	}
	equal(t, answers, 1)
}

func TestGraphAndTimeline(t *testing.T) {
	a := lead(t, managedOptions{})
	a.needs("GET", "/sessions/{id}/graph")
	a.needs("GET", "/sessions/{id}/timeline")
	_, child := a.dispatches("Helper")
	a.reaches(child.id, proto.SessionStatusRunning)
	graphOf := func(id, query string) proto.Graph {
		t.Helper()
		return read[proto.Graph](t, a.call("GET", "/sessions/"+id+"/graph"+query, ""), 200)
	}
	graph := graphOf(a.id, "")
	equal(t, graph.RootSessionID, a.id)
	equal(t, graph.At, graph.ToTS)
	var kinds []proto.NodeKind
	for _, node := range graph.Nodes {
		kinds = append(kinds, node.Kind)
	}
	same(t, kinds, []proto.NodeKind{proto.NodeKindUser, proto.NodeKindAgent, proto.NodeKindAgent, proto.NodeKindRepo})
	equal(t, graph.Nodes[1].ID, "agent:"+a.params.AgentID)
	dispatched := 0
	for _, edge := range graph.Edges {
		if edge.Kind == proto.EdgeKindDispatched {
			dispatched++
			equal(t, *edge.Label, "Do the thing.")
		}
	}
	equal(t, dispatched, 1)
	// The same tree from any of its sessions.
	same(t, graphOf(child.id, ""), graph)
	// `at` asks for the past, and clamps to the tree's time range.
	first := graphOf(a.id, "?at=0")
	equal(t, first.At, graph.FromTS)
	equal(t, len(first.Nodes) < len(graph.Nodes), true)
	equal(t, len(first.Edges), 0)
	same(t, graphOf(a.id, "?at=9223372036854775807"), graph)
	same(t, graphOf(a.id, fmt.Sprintf("?at=%d", graph.ToTS)), graph)
	for _, at := range []string{"yesterday", "1.5", ""} {
		status(t, a.call("GET", "/sessions/"+a.id+"/graph?at="+at, ""), 400)
	}

	timeline := read[proto.Timeline](t, a.call("GET", "/sessions/"+child.id+"/timeline", ""), 200)
	equal(t, timeline.RootSessionID, a.id)
	equal(t, timeline.FromTS, graph.FromTS)
	equal(t, timeline.ToTS, graph.ToTS)
	equal(t, len(timeline.Lanes), 2)
	equal(t, timeline.Lanes[0].SessionID, a.id)
	equal(t, timeline.Lanes[1].SessionID, child.id)
	equal(t, *timeline.Lanes[1].ParentID, "agent:"+a.params.AgentID)
	for _, lane := range timeline.Lanes {
		equal(t, lane.Spans[0].End == nil, true)
	}
	equal(t, len(timeline.Arrows), 1)
	equal(t, timeline.Arrows[0].Kind, proto.EdgeKindDispatched)
	for _, view := range []string{"graph", "timeline"} {
		status(t, a.call("GET", "/sessions/"+unknownSession+"/"+view, ""), 404)
		status(t, a.call("POST", "/sessions/"+a.id+"/"+view, ""), 405)
	}
}

func TestTeamOptions(t *testing.T) {
	a := lead(t, managedOptions{})
	_, child := a.dispatches("Write the docs")
	wantIn(t, a.does("team_options", "{}"), "## Your team", "Roles:\n- `planner`", "Runners:\n", "Spent so far:\n", child.id)
}
