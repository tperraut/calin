package agents

import (
	"slices"
	"strings"
)

type codexTask struct {
	caller              *string
	description, itemID string
}

type threadRun struct {
	thread string
	key    *string
}

type subagents struct {
	tasks   map[string]codexTask
	early   map[string]string
	running []threadRun
}

func (s *subagents) owner(thread string) *string {
	for _, run := range s.running {
		if run.thread == thread {
			return run.key
		}
	}
	return nil
}

func givesTask(item obj) bool {
	switch item.str("type") {
	case "collabAgentToolCall":
		switch item.str("tool") {
		case "spawnAgent", "sendInput", "resumeAgent", "sendMessage", "followupTask":
			return true
		}
	case "subAgentActivity":
		return item["kind"] == "started" || item["kind"] == "interacted"
	}
	return false
}

func taskDescription(item obj) string {
	var title string
	if path, ok := item["agentPath"].(string); ok {
		title = path[strings.LastIndexByte(path, '/')+1:]
	} else {
		title = oneLine(item.str("prompt"))
	}
	if title == "" {
		return defaultSubagentRole
	}
	return title
}

func (s *subagents) assign(item obj, caller *string, id string) []Output {
	if !givesTask(item) {
		return nil
	}
	threads := array(item["receiverThreadIds"])
	if thread, ok := item["agentThreadId"].(string); ok {
		threads = []any{thread}
	}
	task := codexTask{caller: caller, description: taskDescription(item), itemID: id}
	var out []Output
	for _, value := range threads {
		thread, ok := value.(string)
		if !ok {
			continue
		}
		s.tasks[thread] = task
		if turn, ok := s.early[thread]; ok {
			delete(s.early, thread)
			out = append(out, s.start(thread, turn)...)
		}
	}
	return out
}

func (s *subagents) start(thread, turn string) []Output {
	task, ok := s.tasks[thread]
	if !ok {
		s.early[thread] = turn
		return nil
	}
	s.running = append(s.running, threadRun{thread: thread, key: &turn})
	return []Output{SubagentStart{Key: turn, Parent: clonePtr(task.caller), Role: defaultSubagentRole, Description: task.description, ItemID: &task.itemID}}
}

func (s *subagents) end(thread string) *string {
	delete(s.early, thread)
	for i, run := range s.running {
		if run.thread == thread {
			s.running = slices.Delete(s.running, i, i+1)
			return run.key
		}
	}
	return nil
}
