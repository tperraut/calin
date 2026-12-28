package store

import (
	"calin/internal/core"
	"calin/internal/proto"
)

// indexStepsSet replaces the session's steps. A step is known by its title: it keeps the time it
// started at while it stays, starts when it first runs, and finishes when it turns done or failed.
func indexStepsSet(db *database, event *proto.Event, declared []proto.Step) error {
	previous, err := readSteps(db, event.SessionID)
	if err != nil {
		return err
	}
	before := make(map[string]*proto.TaskStep, len(previous))
	for i := range previous {
		before[previous[i].Title] = &previous[i]
	}
	if err := db.exec("DELETE FROM steps WHERE session_id = ?1", text(event.SessionID)); err != nil {
		return err
	}
	for position := range declared {
		step := &declared[position]
		was := before[step.Title]
		startedAt, finishedAt := stepTimes(was, step.State, event.TS)
		todos, err := proto.MarshalList(projectTodos(step.Todos, was))
		if err != nil {
			return core.EncodingFailure(err)
		}
		err = db.exec(`INSERT OR REPLACE INTO steps (session_id, position, title, state, detail, 
             started_at, finished_at, todos) VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8)`,
			text(event.SessionID), integer(position), text(step.Title), text(step.State),
			optionalText(step.Detail), optional(startedAt, integer[int64]),
			optional(finishedAt, integer[int64]), text(todos))
		if err != nil {
			return err
		}
	}
	return nil
}

func stepEnded(state proto.StepState) bool {
	return state == proto.StepStateDone || state == proto.StepStateFailed
}

func stepTimes(was *proto.TaskStep, state proto.StepState, ts int64) (started, finished *int64) {
	if state == proto.StepStatePending {
		return nil, nil
	}
	if was != nil {
		started, finished = was.StartedAt, was.FinishedAt
	}
	if stepEnded(state) && was != nil && stepEnded(was.State) {
		return started, finished
	}
	if started == nil {
		started = &ts
	}
	if !stepEnded(state) {
		return started, nil
	}
	return started, &ts
}

func projectTodos(declared []proto.StepTodo, was *proto.TaskStep) []proto.TaskTodo {
	checked := make(map[string]bool)
	if was != nil {
		for _, todo := range was.Todos {
			if manual, ok := todo.(*proto.TaskTodoManual); ok && manual.Done {
				checked[manual.ID] = true
			}
		}
	}
	todos := make([]proto.TaskTodo, len(declared))
	for i, todo := range declared {
		switch todo := todo.(type) {
		case *proto.StepTodoAgent:
			todos[i] = &proto.TaskTodoAgent{ID: todo.ID, Text: todo.Text, Done: todo.Done}
		case *proto.StepTodoManual:
			todos[i] = &proto.TaskTodoManual{
				ID: todo.ID, Text: todo.Text, Blocking: todo.Blocking, Done: checked[todo.ID],
			}
		}
	}
	return todos
}

func indexTodoChanged(db *database, event *proto.Event, changed *proto.EventTodoChanged) error {
	var todos []proto.TaskTodo
	found, err := db.queryOne("SELECT todos FROM steps WHERE session_id = ?1 AND title = ?2",
		func(r *row) { todos = todosFromRow(r, 0) }, text(event.SessionID), text(changed.Todo.Step))
	if err != nil {
		return err
	}
	if !found {
		return core.IndexFailure(errNoRow)
	}
	for _, todo := range todos {
		if manual, ok := todo.(*proto.TaskTodoManual); ok && manual.ID == changed.Todo.ID {
			manual.Done = changed.Todo.Done
		}
	}
	json, err := proto.MarshalList(todos)
	if err != nil {
		return core.EncodingFailure(err)
	}
	return db.exec(`UPDATE steps SET todos = ?3, state = CASE WHEN ?4 THEN 'running' ELSE state END 
         WHERE session_id = ?1 AND title = ?2`,
		text(event.SessionID), text(changed.Todo.Step), text(json), boolean(changed.Resumed))
}

func readSteps(db *database, sessionID string) ([]proto.TaskStep, error) {
	return queryAll(db, `SELECT title, state, detail, started_at, finished_at, todos FROM steps 
         WHERE session_id = ?1 ORDER BY position`, func(r *row) proto.TaskStep {
		step := proto.TaskStep{
			Title:      r.text(0),
			State:      proto.StepState(r.text(1)),
			Detail:     r.optionalText(2),
			StartedAt:  r.optionalInteger(3),
			FinishedAt: r.optionalInteger(4),
			Todos:      todosFromRow(r, 5),
		}
		if step.StartedAt != nil && step.FinishedAt != nil {
			spent := max(*step.FinishedAt-*step.StartedAt, 0)
			step.SpentMS = &spent
		}
		return step
	}, text(sessionID))
}

func todosFromRow(r *row, column int) []proto.TaskTodo {
	todos, err := proto.UnmarshalList[proto.TaskTodo]([]byte(r.text(column)))
	if err != nil {
		r.fail(column, err)
	}
	return todos
}
