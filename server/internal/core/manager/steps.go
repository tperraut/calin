package manager

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"calin/internal/core"
	"calin/internal/core/settings"
	"calin/internal/proto"
	"calin/internal/text"
)

const (
	maxSteps      = 50
	maxStepTitle  = 200
	maxStepDetail = 2000
	maxTaskName   = 60
	maxTitle      = 200
)

// rootSession is the agent's session, refused for a child: action is what only the lead does.
func (m *Manager) rootSession(ctx context.Context, agent core.AgentRef, action string) (*proto.Session, error) {
	detail, err := m.Get(ctx, agent.SessionID)
	if err != nil {
		return nil, err
	}
	if detail.Session.ParentSessionID != nil {
		return nil, conflict("only the lead of the team %s: this is a child session", action)
	}
	return &detail.Session, nil
}

// AgentSetSteps records the task's steps as the agent declares them (`set_steps`): the full list,
// in order. Only the lead of a root session declares them (Conflict for a child). Invalid for more
// than 50 steps, a title that is blank, not one line or longer than 200 characters, a title twice,
// or a detail longer than 2000.
func (m *Manager) AgentSetSteps(ctx context.Context, agent core.AgentRef, steps []proto.Step) error {
	if _, err := m.rootSession(ctx, agent, "declares the steps"); err != nil {
		return err
	}
	steps, err := checkedSteps(steps)
	if err != nil {
		return err
	}
	allDone := !slices.ContainsFunc(steps, func(step proto.Step) bool { return step.State != proto.StepStateDone })
	if len(steps) > 0 && allDone {
		if err := m.nothingAtWorkBelow(ctx, agent.SessionID); err != nil {
			return err
		}
	}
	return m.tell(ctx, agent.SessionID, func(d *driver) error {
		_, err := d.append(byAgent(&agent.AgentID, &proto.EventStepsSet{Steps: steps}, nil))
		return err
	})
}

func (m *Manager) nothingAtWorkBelow(ctx context.Context, sessionID string) error {
	below, err := m.descendants(ctx, sessionID)
	if err != nil {
		return err
	}
	var busy []string
	for _, session := range below {
		if session.Status.IsSettled() {
			continue
		}
		line := atWorkLine(&session)
		if parent := sessionByID(below, orEmpty(session.ParentSessionID)); parent != nil {
			line += fmt.Sprintf(", dispatched by \"%s\" (%s). Ask that session with send_message to cancel this child", parent.Title, parent.ID)
		}
		busy = append(busy, line)
	}
	if len(busy) == 0 {
		return nil
	}
	return conflict("the steps cannot all be done while sessions of your team are still at work: %s. Wait for their reports, or use cancel_child on an active direct child, then mark the steps done", strings.Join(busy, "; "))
}

func checkedSteps(steps []proto.Step) ([]proto.Step, error) {
	if len(steps) > maxSteps {
		return nil, invalid("at most %d steps", maxSteps)
	}
	checked := make([]proto.Step, 0, len(steps))
	for _, step := range steps {
		step.Title = strings.TrimSpace(step.Title)
		if !isOneLine(step.Title) || isLongerThan(step.Title, maxStepTitle) {
			return nil, invalid("a step's title must be one line of at most %d characters", maxStepTitle)
		}
		if slices.ContainsFunc(checked, func(other proto.Step) bool { return other.Title == step.Title }) {
			return nil, invalid("the step \"%s\" is listed twice", step.Title)
		}
		step.Detail = settings.Filled(step.Detail)
		if step.Detail != nil && isLongerThan(*step.Detail, maxStepDetail) {
			return nil, invalid("a step's detail must be at most %d characters", maxStepDetail)
		}
		var err error
		if step.Todos, err = checkedTodos(step.Todos); err != nil {
			return nil, err
		}
		checked = append(checked, step)
	}
	return checked, nil
}

func checkedTodos(todos []proto.StepTodo) ([]proto.StepTodo, error) {
	seen := map[string]bool{}
	checked := slices.Clone(todos)
	for i, todo := range todos {
		var id, words string
		switch todo := todo.(type) {
		case *proto.StepTodoAgent:
			id, words, checked[i] = todo.ID, todo.Text, core.ClonePtr(todo)
		case *proto.StepTodoManual:
			id, words, checked[i] = todo.ID, todo.Text, core.ClonePtr(todo)
		}
		if isBlank(id) || isBlank(words) || seen[id] {
			return nil, invalid("each todo needs text and a unique, nonblank id within its step")
		}
		seen[id] = true
	}
	return checked, nil
}

// AgentNameTask names the task as its lead summarizes the request (`name_task`): a
// `session_renamed` event by the agent. Only while the title is still the first line of the prompt:
// a title the user gave or changed, an issue's title and an earlier name all stand, and the answer
// is then false. Conflict for a child session, Invalid for a title that is blank, not one line or
// longer than 60 characters.
func (m *Manager) AgentNameTask(ctx context.Context, agent core.AgentRef, title string) (bool, error) {
	title = strings.TrimSpace(title)
	if !isOneLine(title) || isLongerThan(title, maxTaskName) {
		return false, invalid("the title must be one line of at most %d characters", maxTaskName)
	}
	session, err := m.rootSession(ctx, agent, "names the task")
	if err != nil {
		return false, err
	}
	if session.Title != core.DefaultTitle(session.Prompt) {
		return false, nil
	}
	return true, m.appendDirectly(ctx, agent.SessionID, &agent.AgentID, &proto.EventSessionRenamed{Title: title})
}

// SetTodo ticks a manual to-do of a step, or unticks it. The last blocking one of a step that
// waits on the user lets the agent go on.
func (m *Manager) SetTodo(ctx context.Context, sessionID string, todo proto.SetTodoRequest) error {
	return m.tellExisting(ctx, sessionID, func(d *driver) error { return d.setTodo(todo) })
}

func (d *driver) setTodo(todo proto.SetTodoRequest) error {
	detail, err := d.m.store.Session(d.ctx, d.id)
	if err != nil {
		return err
	}
	if detail.Session.Archived || isClosed(d.status) {
		return conflict("the session is archived or closed")
	}
	change, err := todoChange(detail.Steps, &todo)
	if err != nil || change == todoUnchanged {
		return err
	}
	if change == todoResumes {
		if d.waitsOnUser() || d.status != proto.SessionStatusRunning && d.status != proto.SessionStatusReview {
			return conflict("the session cannot resume from a checklist right now")
		}
		if err := d.restoreMissing(); err != nil {
			return err
		}
	}
	event, err := d.append(byCalin(&proto.EventTodoChanged{Todo: todo, Resumed: change == todoResumes}, nil))
	if err != nil || change != todoResumes {
		return err
	}
	return d.handOn(input{
		"[Calin] The user checked the last blocking manual item for step " + text.Quote(todo.Step) +
			". Continue this step. This does not grant permission or answer a question.",
		event.ID,
	})
}

type todoEffect int

const (
	todoUnchanged todoEffect = iota
	todoRecorded
	todoResumes
)

func todoChange(steps []proto.TaskStep, todo *proto.SetTodoRequest) (todoEffect, error) {
	at := slices.IndexFunc(steps, func(step proto.TaskStep) bool { return step.Title == todo.Step })
	if at < 0 {
		return todoUnchanged, conflict("the step is no longer listed")
	}
	var wanted *proto.TaskTodoManual
	blocked := false
	for _, item := range steps[at].Todos {
		manual, ok := item.(*proto.TaskTodoManual)
		switch {
		case !ok:
		case manual.ID != todo.ID:
			blocked = blocked || manual.Blocking && !manual.Done
		case wanted == nil:
			wanted = manual
		}
	}
	switch {
	case wanted == nil:
		return todoUnchanged, conflict("the manual todo is no longer listed")
	case wanted.Done == todo.Done:
		return todoUnchanged, nil
	case todo.Done && wanted.Blocking && steps[at].State == proto.StepStateNeedsUser && !blocked:
		return todoResumes, nil
	default:
		return todoRecorded, nil
	}
}
