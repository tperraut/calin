package manager

import (
	"slices"
	"strings"
	"testing"
	"time"

	"calin/internal/agents"
	"calin/internal/core"
	"calin/internal/proto"
)

func (f *fixture) setSteps(by *played, steps ...proto.Step) error {
	return f.m.AgentSetSteps(f.ctx, by.ref, steps)
}

func stepIn(title string, state proto.StepState) proto.Step {
	return proto.Step{Title: title, State: state}
}

// checklist is a step that waits on the user, with two manual to-dos that block it and one that
// does not.
func checklist(state proto.StepState) proto.Step {
	step := stepIn("Verify", state)
	step.Todos = []proto.StepTodo{
		&proto.StepTodoManual{ID: "a", Text: "First", Blocking: true},
		&proto.StepTodoManual{ID: "b", Text: "Second", Blocking: true},
		&proto.StepTodoManual{ID: "optional", Text: "Optional"},
	}
	return step
}

func (f *fixture) tick(id, todo string) error {
	return f.m.SetTodo(f.ctx, id, proto.SetTodoRequest{Step: "Verify", ID: todo, Done: true})
}

func (f *fixture) archive(id string, archived bool) error {
	return f.m.SetArchived(f.ctx, id, archived)
}

func TestManualTodosResumeTheLeadOnceForTheLastBlocker(t *testing.T) {
	f := newTree(t)
	root := f.root
	check(t, f.setSteps(root, checklist(proto.StepStateNeedsUser)))
	root.endLastTurn()
	check(t, f.tick(root.id, "optional"))
	check(t, f.tick(root.id, "a"))
	equal(t, f.get(root.id).Steps[0].State, proto.StepStateNeedsUser)
	root.wantNoInput(t)

	one := async(func() error { return f.tick(root.id, "b") })
	other := async(func() error { return f.tick(root.id, "b") })
	check(t, finish(t, one))
	check(t, finish(t, other))
	contains(t, root.message(), "Verify")
	step := f.get(root.id).Steps[0]
	equal(t, step.State, proto.StepStateRunning)
	equal(t, step.FinishedAt, (*int64)(nil))
	root.endLastTurn()
	root.wantNoInput(t)
	ticked := slices.DeleteFunc(labels(f.log(root.id)), func(label string) bool { return !strings.HasPrefix(label, "todo_changed:") })
	equal(t, ticked, []string{"todo_changed:optional", "todo_changed:a", "todo_changed:b"})
}

func TestManualTodosCheckedConcurrentlyOnARunningStepDoNotStartATurn(t *testing.T) {
	f := newTree(t)
	root := f.root
	check(t, f.setSteps(root, checklist(proto.StepStateRunning)))
	root.endLastTurn()
	one := async(func() error { return f.tick(root.id, "a") })
	other := async(func() error { return f.tick(root.id, "b") })
	check(t, finish(t, one))
	check(t, finish(t, other))
	detail := f.get(root.id)
	equal(t, detail.Session.Status, proto.SessionStatusReview)
	equal(t, detail.Steps[0].Todos, []proto.TaskTodo{
		&proto.TaskTodoManual{ID: "a", Text: "First", Blocking: true, Done: true},
		&proto.TaskTodoManual{ID: "b", Text: "Second", Blocking: true, Done: true},
		&proto.TaskTodoManual{ID: "optional", Text: "Optional"},
	})
	root.wantNoInput(t)
}

func TestManualTodosAndArchivingCannotBothWakeAndHideTheLead(t *testing.T) {
	f := newTree(t)
	root := f.root
	check(t, f.setSteps(root, checklist(proto.StepStateNeedsUser)))
	check(t, f.tick(root.id, "a"))
	root.endLastTurn()
	ticking := async(func() error { return f.tick(root.id, "b") })
	archiving := async(func() error { return f.archive(root.id, true) })
	ticked, archived := finish(t, ticking), finish(t, archiving)
	detail := f.get(root.id)
	switch {
	case ticked == nil:
		refused(t, archived, core.Conflict, "")
		equal(t, detail.Session.Archived, false)
		equal(t, detail.Session.Status, proto.SessionStatusRunning)
		contains(t, root.message(), "Verify")
	case archived == nil:
		refused(t, ticked, core.Conflict, "")
		equal(t, detail.Session.Archived, true)
		equal(t, detail.Steps[0].State, proto.StepStateNeedsUser)
		root.wantInput(t, agents.Stop{})
	default:
		t.Fatalf("both were refused: %v, %v", ticked, archived)
	}
}

func TestManualTodosCannotBypassAnOpenQuestionOrPermission(t *testing.T) {
	t.Parallel()
	for name, block := range map[string]func(*tree){
		"a permission": func(f *tree) {
			f.root.emit(f.t, askFor("ask", ""))
			f.waitingRequest(f.root.id, 0)
		},
		"a question": func(f *tree) { f.question(f.root, "Which?") },
	} {
		t.Run(name, func(t *testing.T) {
			f := newTreeIn(t, proto.PermissionModeAsk)
			root := f.root
			check(t, f.setSteps(root, checklist(proto.StepStateNeedsUser)))
			check(t, f.tick(root.id, "a"))
			block(f)
			before := f.head(root.id)
			refused(t, f.tick(root.id, "b"), core.Conflict, "")
			equal(t, f.head(root.id), before)
			root.wantNoInput(t)
		})
	}
}

func TestManualTodosCannotRestartAStoppedOrArchivedSession(t *testing.T) {
	f := newTree(t)
	root := f.root
	check(t, f.setSteps(root, checklist(proto.StepStateNeedsUser)))
	check(t, f.tick(root.id, "a"))
	root.endLastTurn()
	check(t, f.archive(root.id, true))
	root.obeyStop(t)
	refused(t, f.tick(root.id, "b"), core.Conflict, "")
	check(t, f.archive(root.id, false))
	check(t, f.m.Stop(f.ctx, root.id))
	refused(t, f.tick(root.id, "b"), core.Conflict, "")
	f.wantStatus(root.id, proto.SessionStatusCancelled)
}

func TestTheLeadDeclaresStepsAndTheRootServesThemWithTheirTimes(t *testing.T) {
	f := newTree(t)
	root := f.root
	check(t, f.setSteps(root, stepIn(" Plan ", proto.StepStateRunning), stepIn("Build", proto.StepStatePending)))
	started := *f.get(root.id).Steps[0].StartedAt
	eventually(t, "the step has run for 5 ms", func() bool { return time.Now().UnixMilli() >= started+5 })
	check(t, f.setSteps(root, stepIn("Plan", proto.StepStateDone), stepIn("Build", proto.StepStateNeedsUser)))
	steps := f.get(root.id).Steps
	equal(t, len(steps), 2)
	equal(t, []string{steps[0].Title, steps[1].Title}, []string{"Plan", "Build"})
	equal(t, []proto.StepState{steps[0].State, steps[1].State}, []proto.StepState{proto.StepStateDone, proto.StepStateNeedsUser})
	equal(t, *steps[0].SpentMS >= 5, true)
	equal(t, *steps[0].SpentMS, *steps[0].FinishedAt-started)
	equal(t, steps[1].StartedAt != nil, true)
	equal(t, steps[1].SpentMS, (*int64)(nil))

	// Both lists are on record in the log, which the index is rebuilt from.
	declared := slices.DeleteFunc(labels(f.log(root.id)), func(label string) bool { return !strings.HasPrefix(label, "steps_set:") })
	equal(t, declared, []string{"steps_set:2", "steps_set:2"})

	// Refused: a title twice, a blank one, and a child's lead.
	refused(t, f.setSteps(root, stepIn("A", proto.StepStatePending), stepIn("A", proto.StepStateDone)), core.Invalid, "")
	refused(t, f.setSteps(root, stepIn(" ", proto.StepStatePending)), core.Invalid, "")
	child := f.dispatch("Helper")
	refused(t, f.setSteps(child, stepIn("X", proto.StepStatePending)), core.Conflict, "")
}

func TestTheLeadNamesTheTaskOnceAndNeverOverATitleSomeoneChose(t *testing.T) {
	f := newTree(t)
	root := f.root
	name := func(by *played, title string) (bool, error) { return f.m.AgentNameTask(f.ctx, by.ref, title) }
	wantTitle := func(want string) {
		t.Helper()
		equal(t, f.get(root.id).Session.Title, want)
	}

	// Refused: blank, two lines, more than 60 characters, and a child's lead.
	for _, bad := range []string{" ", "Two\nlines", strings.Repeat("é", 61)} {
		_, err := name(root, bad)
		refused(t, err, core.Invalid, "")
	}
	child := f.dispatch("Helper")
	_, err := name(child, "Mine")
	refused(t, err, core.Conflict, "")
	wantTitle("start")

	// The first line of the request gives way to the lead's summary.
	named, err := name(root, " Export invoices as CSV ")
	check(t, err)
	equal(t, named, true)
	wantTitle("Export invoices as CSV")
	equal(t, slices.Contains(labels(f.log(root.id)), "session_renamed:Export invoices as CSV"), true)

	// Once: a second name changes nothing, and neither does one after the user's own.
	named, err = name(root, "Another name")
	check(t, err)
	equal(t, named, false)
	check(t, f.m.Rename(f.ctx, root.id, "My own title"))
	named, err = name(root, "Another name")
	check(t, err)
	equal(t, named, false)
	wantTitle("My own title")
}
