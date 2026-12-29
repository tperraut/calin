package agents

import (
	"slices"
	"strings"

	"calin/internal/proto"
)

type codexRequest struct {
	message obj
	thread  *string
}

func (c *codex) decline(thread *string, void bool) reply {
	var ids []string
	for id, ask := range c.pending {
		if ask.thread != nil && (thread == nil || *ask.thread == *thread) {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	var r reply
	for _, id := range ids {
		r.writes = append(r.writes, c.decide(Decision{RequestID: id, Decision: proto.PermissionDecisionDeny}))
		if void {
			r.outputs = append(r.outputs, PermissionVoid(id))
		}
	}
	return r
}

func rpcText(id any) string {
	if s, ok := id.(string); ok {
		return s
	}
	return string(raw(id))
}

func (c *codex) approval(m obj) reply {
	p := m.child("params")
	id := c.prefix + "-request-" + rpcText(m["id"])
	request := proto.PermissionRequest{ID: id, ToolKind: proto.ToolKindOther, Input: raw(m["params"])}
	if itemID := textPtr(p["itemId"]); itemID != nil {
		request.ItemID = new(c.prefix + "-" + *itemID)
	}
	access := ToolAccess{Kind: Other}
	switch method := m.str("method"); method {
	case "item/commandExecution/requestApproval":
		request.ToolName = "shell"
		request.ToolKind = proto.ToolKindExecute
		request.Title = p.str("command")
	case "item/fileChange/requestApproval":
		paths := c.patches[p.str("itemId")]
		request.ToolName = "apply_patch"
		request.ToolKind = proto.ToolKindEdit
		request.Title = strings.Join(paths, ", ")
		access = ToolAccess{Kind: Files, Paths: paths, Write: true}
	case "item/permissions/requestApproval":
		request.ToolName = "permissions"
		request.Title = p.str("reason")
		access.Kind = Escalation
	case "mcpServer/elicitation/request":
		request.ToolName = "mcp__" + p.str("serverName")
		request.Title = p.str("message")
		if p.str("serverName") == "calin" {
			access.Kind = Orchestrator
		}
	default:
		return reply{writes: []obj{{"id": m["id"], "error": obj{"code": -32601, "message": "calin does not handle " + method}}}}
	}
	var thread, owner *string
	if c.foreign(p) {
		thread = textPtr(p["threadId"])
		owner = c.subagents.owner(*thread)
	}
	if item := c.openItem(p["itemId"]); item != nil && item.allowed == nil {
		item.allowed = new(false)
	}
	c.pending[id] = codexRequest{message: m, thread: thread}
	return reply{outputs: []Output{PermissionAsk{Request: request, Access: access, Subagent: clonePtr(owner)}}}
}

func (c *codex) decide(d Decision) obj {
	ask, ok := c.pending[d.RequestID]
	if !ok {
		return nil
	}
	delete(c.pending, d.RequestID)
	m := ask.message
	action := "decline"
	if d.Decision.Allows() {
		action = "accept"
		if item := c.openItem(m.child("params")["itemId"]); item != nil {
			item.allowed = new(true)
		}
		for _, g := range d.Grants {
			if g.Write {
				c.granted = append(c.granted, g.Dir)
			}
		}
	}
	result := obj{"decision": action}
	switch m.str("method") {
	case "item/permissions/requestApproval":
		result = obj{"scope": "turn", "permissions": obj{}}
		if d.Decision.Allows() {
			result["permissions"] = m.child("params")["permissions"]
		}
	case "mcpServer/elicitation/request":
		result = obj{"action": action, "content": nil, "_meta": nil}
		if d.Decision.Allows() {
			result["content"] = obj{}
		}
	}
	return obj{"id": m["id"], "result": result}
}
