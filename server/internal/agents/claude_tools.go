package agents

import (
	"path/filepath"
	"slices"
	"strings"

	"calin/internal/proto"
)

func firstText(m obj, keys ...string) string {
	for _, k := range keys {
		if s := m.str(k); strings.TrimSpace(s) != "" {
			return s
		}
	}
	return ""
}

func toolInput(m obj) any {
	if m.has("input") {
		return m["input"]
	}
	return obj{}
}

func describe(name string, input any, cwd string) (proto.ContentTool, ToolAccess) {
	m := object(input)
	kind := proto.ToolKindOther
	var file, title string
	switch name {
	case "Read":
		kind = proto.ToolKindRead
		file = firstText(m, "file_path")
	case "Edit", "Write", "MultiEdit":
		kind = proto.ToolKindEdit
		file = firstText(m, "file_path")
	case "NotebookEdit":
		kind = proto.ToolKindEdit
		file = firstText(m, "notebook_path", "file_path")
	case "Bash":
		kind = proto.ToolKindExecute
		title = firstText(m, "command")
	case "Grep", "Glob":
		kind = proto.ToolKindSearch
		title = firstText(m, "pattern")
	case "WebFetch":
		kind = proto.ToolKindFetch
		title = firstText(m, "url")
	case "WebSearch":
		kind = proto.ToolKindFetch
		title = firstText(m, "query")
	case "Task", "Agent":
		kind = proto.ToolKindTask
		title = firstText(m, "description", "subagent_type")
	}
	tool := proto.ContentTool{Name: name, ToolKind: kind, Title: name, Input: raw(input)}
	if title != "" {
		tool.Title = oneLine(title)
	}
	access := ToolAccess{Kind: Other}
	switch {
	case file != "":
		path := filepath.Clean(rooted(cwd, file))
		tool.Locations = []string{path}
		tool.Title = path
		if !slices.Contains(strings.Split(cwd, "/"), "..") {
			tool.Title = strings.TrimPrefix(path, strings.TrimSuffix(filepath.Clean(cwd), "/")+"/")
		}
		if tool.Title == "" {
			tool.Title = path
		}
		access = ToolAccess{Kind: Files, Paths: tool.Locations, Write: kind == proto.ToolKindEdit}
	case kind == proto.ToolKindSearch:
		path := firstText(m, "path")
		if path == "" {
			path = "."
		}
		access = ToolAccess{Kind: Files, Paths: []string{filepath.Clean(rooted(cwd, path))}}
	case strings.HasPrefix(name, "mcp__calin__"):
		access.Kind = Orchestrator
	}
	return tool, access
}

func (c *claude) startTool(id, name string, input any, owner string) {
	if c.started[id] {
		return
	}
	c.started[id] = true
	tool, _ := describe(name, input, c.cwd)
	c.event(owner, started(id, &tool))
	m := object(input)
	if name == "TodoWrite" && array(m["todos"]) != nil {
		c.event(owner, todoPlan(array(m["todos"])))
	}
	if tool.ToolKind == proto.ToolKindTask {
		role := oneLine(firstText(m, "subagent_type"))
		if role == "" {
			role = defaultSubagentRole
		}
		desc := oneLine(firstText(m, "description", "prompt"))
		if desc == "" {
			desc = role
		}
		c.emit(SubagentStart{Key: id, Parent: optional(owner), Role: role, Description: desc, ItemID: &id})
		c.subs = append(c.subs, &subagent{key: id, parent: owner, background: m["run_in_background"] == true})
	}
	c.running = append(c.running, toolCall{owner, id, tool, m})
}

func (c *claude) permission(m obj) {
	id := textPtr(m["request_id"])
	req := m.child("request")
	name := textPtr(req["tool_name"])
	if id == nil || name == nil || req["subtype"] != "can_use_tool" {
		return
	}
	input := toolInput(req)
	item := textPtr(req["tool_use_id"])
	owner := c.owner(m.str("parent_tool_use_id"))
	if owner == "" {
		owner = c.owner(req.str("parent_tool_use_id"))
	}
	if item != nil {
		for _, call := range c.running {
			if call.id == *item {
				owner = call.owner
				break
			}
		}
		c.startTool(*item, *name, input, owner)
	}
	tool, access := describe(*name, input, c.cwd)
	c.pending[*id] = claudeAsk{owner, req}
	c.emit(PermissionAsk{Request: proto.PermissionRequest{ID: *id, ToolName: *name, ToolKind: tool.ToolKind, Title: tool.Title, Input: tool.Input, ItemID: item}, Access: access, Subagent: optional(owner)})
}

func (c *claude) decide(d Decision) obj {
	ask, waits := c.pending[d.RequestID]
	if !waits {
		return nil
	}
	req := ask.request
	delete(c.pending, d.RequestID)
	var answer obj
	if d.Decision.Allows() {
		answer = obj{"behavior": "allow", "updatedInput": toolInput(req)}
		var updates []obj
		for _, g := range d.Grants {
			if g.Write {
				updates = append(updates, obj{"type": "addDirectories", "directories": []string{g.Dir}, "destination": "session"})
			} else {
				updates = append(updates, obj{"type": "addRules", "rules": []obj{{"toolName": "Read", "ruleContent": "/" + g.Dir + "/**"}}, "behavior": "allow", "destination": "session"})
			}
		}
		if len(updates) > 0 {
			answer["updatedPermissions"] = updates
		}
	} else {
		if id := textPtr(req["tool_use_id"]); id != nil {
			c.denied[*id] = true
		}
		message := "The user denied this request."
		if d.Message != nil && strings.TrimSpace(*d.Message) != "" {
			message = *d.Message
		}
		answer = obj{"behavior": "deny", "message": message}
	}
	return obj{"type": "control_response", "response": obj{"subtype": "success", "request_id": d.RequestID, "response": answer}}
}

func (c *claude) user(m obj) {
	if m["isReplay"] == true {
		if m["parent_tool_use_id"] == nil && !c.repeats(m.str("uuid")) {
			c.emit(InputTaken{})
		}
		return
	}
	for _, row := range array(m.child("message")["content"]) {
		b := object(row)
		if b["type"] != "tool_result" {
			continue
		}
		i := slices.IndexFunc(c.running, func(call toolCall) bool { return call.id == b["tool_use_id"] })
		if i < 0 {
			continue
		}
		call := c.running[i]
		c.running = slices.Delete(c.running, i, i+1)
		c.toolResult(call, m, b)
	}
}

// repeats is true for the echo of a message that was echoed already. One with no id, or with one Calin
// does not know, still counts: a message that is never said to be read is waited for without end.
func (c *claude) repeats(id string) bool {
	if id == "" {
		return false
	}
	before := c.echoed[id]
	c.echoed[id] = true
	return before
}

func (c *claude) toolResult(call toolCall, m, b obj) {
	status := proto.ItemStatusCompleted
	if b["is_error"] == true {
		status = proto.ItemStatusFailed
	}
	for _, row := range array(m["tool_result_meta"]) {
		meta := object(row)
		if meta["id"] == call.id && meta.child("permission_decision")["decision"] == "reject" {
			status = proto.ItemStatusDeclined
		}
	}
	if c.denied[call.id] {
		delete(c.denied, call.id)
		status = proto.ItemStatusDeclined
	}
	ok := status == proto.ItemStatusCompleted
	r := m.child("tool_use_result")
	if sub := c.sub(call.id); sub == nil {
		c.closeScope(call.id)
	} else if ok && (sub.background || r["status"] == "async_launched" || r["isAsync"] == true) {
		sub.background = true
		sub.detached = true
	} else {
		c.endSub(call.id, ok)
	}
	output, modelText := resultText(b["content"])
	call.tool.Output = new(capped(output))
	c.event(call.owner, completed(call.id, status, &call.tool))
	if ok && c.tasks.apply(call.tool.Name, call.input, r, output) {
		c.event(call.owner, c.tasks.plan())
	}
	c.event(call.owner, c.measure(call, ok, modelText, r))
}
