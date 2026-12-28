package agents

import (
	"slices"
	"strings"

	"calin/internal/proto"
)

type task struct {
	id    string
	entry proto.PlanEntry
}

type taskList []task

func planStatus(status string) proto.PlanStatus {
	switch status {
	case "completed":
		return proto.PlanStatusCompleted
	case "in_progress":
		return proto.PlanStatusInProgress
	}
	return proto.PlanStatusPending
}

func todoPlan(rows []any) Event {
	var entries []proto.PlanEntry
	for _, row := range rows {
		m := object(row)
		if text := textPtr(m["content"]); text != nil {
			entries = append(entries, proto.PlanEntry{Content: *text, Status: planStatus(m.str("status"))})
		}
	}
	return Event{&proto.EventPlanUpdated{Entries: entries}}
}

func (t taskList) plan() Event {
	entries := make([]proto.PlanEntry, len(t))
	for i, v := range t {
		entries[i] = v.entry
	}
	return Event{&proto.EventPlanUpdated{Entries: entries}}
}

func (t taskList) index(id string) int {
	return slices.IndexFunc(t, func(v task) bool { return v.id == id })
}

func (t taskList) setStatuses(rows []any) bool {
	changed := false
	for _, row := range rows {
		m := object(row)
		i := t.index(m.str("id"))
		state := planStatus(m.str("status"))
		if i >= 0 && t[i].entry.Status != state {
			t[i].entry.Status = state
			changed = true
		}
	}
	return changed
}

func (t *taskList) apply(name string, input, result obj, output string) bool {
	subject := firstText(input, "subject")
	switch name {
	case "TaskCreate":
		row := result.child("task")
		id := firstText(row, "id")
		if tail, ok := strings.CutPrefix(output, "Task #"); id == "" && ok {
			if parts := strings.Fields(tail); len(parts) > 0 {
				id = parts[0]
			}
		}
		if subject == "" {
			subject = firstText(row, "subject")
		}
		if id == "" || subject == "" || t.index(id) >= 0 {
			return false
		}
		*t = append(*t, task{id, proto.PlanEntry{Content: subject, Status: proto.PlanStatusPending}})
	case "TaskUpdate":
		i := t.index(firstText(input, "taskId"))
		if i < 0 || result["success"] == false {
			return false
		}
		if input["status"] == "deleted" {
			*t = slices.Delete(*t, i, i+1)
			return true
		}
		e := &(*t)[i].entry
		if s, ok := input["status"].(string); ok {
			e.Status = planStatus(s)
		}
		if subject != "" {
			e.Content = subject
		}
	default:
		return false
	}
	return true
}
