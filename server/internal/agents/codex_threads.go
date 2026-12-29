package agents

import "slices"

func (c *codex) foreign(p obj) bool {
	thread, ok := p["threadId"].(string)
	return ok && c.thread != nil && thread != *c.thread
}

func (c *codex) notification(method string, p obj) reply {
	thread := p.str("threadId")
	if method == "thread/closed" || method == "thread/status/changed" && p.child("status")["type"] == "notLoaded" {
		return c.threadGone(thread)
	}
	if c.foreign(p) {
		return c.childEvent(method, p, thread)
	}
	if method == "turn/completed" {
		r := c.decline(nil, false)
		clear(c.pending)
		r.outputs = c.turnCompleted(p.child("turn"))
		return r
	}
	if method == "item/completed" && p.child("item")["type"] == "contextCompaction" {
		return reply{outputs: []Output{observed()}}
	}
	return reply{outputs: c.leadEvent(method, p)}
}

func (c *codex) childEvent(method string, p obj, thread string) reply {
	owner := c.subagents.owner(thread)
	var r reply
	switch method {
	case "turn/started":
		if turn, ok := p.child("turn")["id"].(string); ok {
			c.tokens.turns[turn] = true
			r.outputs = c.subagents.start(thread, turn)
		}
	case "turn/completed":
		return c.childOver(thread, p.child("turn"))
	case "thread/tokenUsage/updated":
		if owner != nil {
			r.outputs = c.answered(owner, p)
		} else {
			r.outputs = []Output{c.tokens.reading(p)}
		}
	default:
		if owner != nil {
			r.outputs = c.itemEvent(method, p, owner)
		} else if method == "item/completed" {
			r.outputs, _ = c.lateCompletion(p.child("item"))
		}
	}
	return r
}

func (c *codex) childOver(thread string, turn obj) reply {
	r := c.decline(&thread, true)
	owner := c.subagents.end(thread)
	if owner == nil {
		return r
	}
	ok := turn["status"] == "completed"
	r.outputs = append(r.outputs, c.closeTurn(owner, ok)...)
	if msg := errorText(turn["error"]); msg != "" {
		r.outputs = append(r.outputs, eventOf(owner, failed(msg)))
	}
	r.outputs = append(r.outputs, SubagentEnded{Key: *owner, OK: ok})
	return r
}

func (c *codex) threadGone(thread string) reply {
	if c.thread != nil && thread == *c.thread {
		r := c.decline(nil, true)
		r.outputs = append(r.outputs, c.closeEverything()...)
		return r
	}
	r := c.childOver(thread, nil)
	c.commands = slices.DeleteFunc(c.commands, func(cmd leftCommand) bool {
		if cmd.thread != thread {
			return false
		}
		r.outputs = append(r.outputs, SubagentEnded{Key: cmd.key})
		return true
	})
	return r
}

func (c *codex) closeEverything() []Output {
	var out []Output
	for _, cmd := range c.commands {
		out = append(out, SubagentEnded{Key: cmd.key})
	}
	for _, item := range c.items {
		out = append(out, eventOf(item.owner, completed(item.id, CutStatus(item.content), item.content)))
	}
	for _, run := range slices.Backward(c.subagents.running) {
		out = append(out, SubagentEnded{Key: *run.key})
	}
	c.items = nil
	c.commands = nil
	clear(c.subagents.early)
	c.subagents.running = nil
	return out
}

func (c *codex) finish() []Output {
	clear(c.pending)
	return c.closeEverything()
}
