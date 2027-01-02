package agents

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"uuid"

	"calin/internal/proto"
)

type claude struct {
	cwd, prefix                  string
	minted, interrupts, contexts uint64
	compactEnabled               bool
	native                       *NativeSession
	lead                         scope
	scopes                       map[string]*scope
	subs                         []*subagent
	commands                     []string
	running                      []toolCall
	started, denied              map[string]bool
	pending                      map[string]claudeAsk
	echoed                       map[string]bool
	totals                       proto.EventUsage
	turnError                    string
	refused                      *proto.LimitWindow
	tasks                        taskList
	saved                        []savedOutput
	out                          []Output
}

type subagent struct {
	key, parent          string
	background, detached bool
}

type toolCall struct {
	owner, id string
	tool      proto.ContentTool
	input     obj
}

// claudeAsk is a permission request with no answer yet, and the subagent that asks, if one does.
type claudeAsk struct {
	owner   string
	request obj
}

func newClaude(cwd, prefix string) *claude {
	return &claude{cwd: cwd, prefix: prefix, scopes: make(map[string]*scope), started: make(map[string]bool), denied: make(map[string]bool), pending: make(map[string]claudeAsk), echoed: make(map[string]bool)}
}

func (c *claude) emit(o Output) { c.out = append(c.out, o) }

func (c *claude) event(owner string, e Event) { c.emit(eventOf(optional(owner), e)) }

func (c *claude) take() []Output { out := c.out; c.out = nil; return out }

func (c *claude) line(line string) reply {
	m := object(parse(line))
	switch m.str("type") {
	case "system":
		c.system(m)
	case "stream_event":
		c.stream(m)
	case "assistant":
		c.assistant(m)
	case "user":
		c.user(m)
	case "control_request":
		c.permission(m)
	case "control_cancel_request":
		if id, ok := m["request_id"].(string); ok {
			delete(c.pending, id)
		}
	case "control_response":
		r := m.child("response")
		if r["subtype"] == "success" && strings.HasPrefix(r.str("request_id"), "calin-context-") {
			if usage := contextUsage(r.child("response")); usage != nil {
				c.emit(Event{usage})
			}
		}
	case "result":
		c.result(m)
		return reply{outputs: c.take(), writes: []obj{c.contextRequest()}}
	case "rate_limit_event":
		c.rateLimits(m.child("rate_limit_info"))
	}
	return reply{outputs: c.take()}
}

func (c *claude) finish() []Output {
	c.closeAll(true)
	for _, key := range c.commands {
		c.emit(SubagentEnded{Key: key})
	}
	c.commands = nil
	return c.take()
}

func (c *claude) redact(s string) string { return s }

func (c *claude) open(prompt string) []obj {
	return append([]obj{c.contextRequest()}, c.userMessage(prompt)...)
}

// userMessage has an id: the CLI echoes each message it reads in one turn only when they have one
// (fixtures/claude/2.1.352/merged-messages and merged-messages-without-ids).
func (c *claude) userMessage(text string) []obj {
	message := claudeUser(text)
	message["uuid"] = uuid.NewV4().String()
	return []obj{message}
}

func claudeUser(text string) obj {
	return obj{"type": "user", "message": obj{"role": "user", "content": []obj{{"type": "text", "text": text}}}}
}

func (c *claude) canCompact() bool { return c.compactEnabled }

func (c *claude) compact() obj {
	if !c.canCompact() {
		return nil
	}
	return claudeUser("/compact")
}

func control(id, subtype string) obj {
	return obj{"type": "control_request", "request_id": id, "request": obj{"subtype": subtype}}
}

func (c *claude) contextRequest() obj {
	c.contexts++
	return control(fmt.Sprintf("calin-context-%d", c.contexts), "get_context_usage")
}

func (c *claude) interrupt() []obj {
	c.interrupts++
	return []obj{control(fmt.Sprintf("calin-interrupt-%d", c.interrupts), "interrupt")}
}

func (c *claude) system(m obj) {
	key, hasKey := m["tool_use_id"].(string)
	switch m.str("subtype") {
	case "init":
		id, ok := m["session_id"].(string)
		if !ok {
			return
		}
		c.compactEnabled = slices.Contains(array(m["slash_commands"]), any("compact"))
		model := textPtr(m["model"])
		if c.native == nil || c.native.ID != id || !same(c.native.Model, model) {
			c.native = &NativeSession{ID: id, Model: model}
			c.emit(*c.native)
		}
	case "task_list_statuses":
		if c.tasks.setStatuses(array(m["statuses"])) {
			c.emit(c.tasks.plan())
		}
	case "compact_boundary":
		if textPtr(m["parent_tool_use_id"]) == nil {
			c.emit(observed())
		}
	case "task_started":
		if hasKey && m["is_backgrounded"] == true && m["task_type"] == "local_bash" && !slices.Contains(c.commands, key) {
			c.commands = append(c.commands, key)
			c.emit(SubagentStart{Key: key, Role: CommandRole, Description: oneLine(textOr(m["description"], "shell")), ItemID: &key})
		}
	case "task_notification":
		if !hasKey {
			return
		}
		ok := m["status"] == "completed"
		if i := slices.Index(c.commands, key); i >= 0 {
			c.commands = slices.Delete(c.commands, i, i+1)
			c.emit(SubagentEnded{Key: key, OK: ok})
		} else if sub := c.sub(key); sub != nil && sub.background {
			c.endSub(key, ok)
		}
	}
}

func (c *claude) sub(key string) *subagent {
	for _, s := range c.subs {
		if s.key == key {
			return s
		}
	}
	return nil
}

func (c *claude) owner(parent string) string {
	if c.sub(parent) != nil {
		return parent
	}
	return ""
}

func (c *claude) outlivesTurn(s *subagent) bool {
	for ; s != nil; s = c.sub(s.parent) {
		if s.detached && s.background {
			return true
		}
		if s.parent == "" {
			break
		}
	}
	return false
}

func (c *claude) endSub(key string, ok bool) {
	for {
		i := slices.IndexFunc(c.subs, func(s *subagent) bool { return s.parent == key && s.key != key })
		if i < 0 {
			break
		}
		c.endSub(c.subs[i].key, false)
	}
	c.closeScope(key)
	c.cutCalls(key)
	c.subs = slices.DeleteFunc(c.subs, func(s *subagent) bool { return s.key == key })
	c.emit(SubagentEnded{Key: key, OK: ok})
}

func (c *claude) cutCalls(owner string) {
	maps.DeleteFunc(c.pending, func(_ string, ask claudeAsk) bool { return ask.owner == owner })
	c.running = slices.DeleteFunc(c.running, func(call toolCall) bool {
		if call.owner != owner {
			return false
		}
		status := proto.ItemStatusFailed
		if c.denied[call.id] {
			status = proto.ItemStatusDeclined
			delete(c.denied, call.id)
		}
		c.event(owner, completed(call.id, status, &call.tool))
		return true
	})
}

func (c *claude) closeAll(all bool) {
	for {
		i := slices.IndexFunc(c.subs, func(s *subagent) bool { return all || !c.outlivesTurn(s) })
		if i < 0 {
			break
		}
		c.endSub(c.subs[i].key, false)
	}
	c.closeBlock(&c.lead)
	c.lead = scope{}
	for _, key := range slices.Sorted(maps.Keys(c.scopes)) {
		if c.owner(key) == "" {
			c.closeScope(key)
		}
	}
	c.cutCalls("")
	clear(c.denied)
}

func same[T comparable](a, b *T) bool { return a == b || a != nil && b != nil && *a == *b }

func optional(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}
