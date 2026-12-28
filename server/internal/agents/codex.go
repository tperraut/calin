package agents

import (
	"strings"

	"calin/internal/proto"
)

type codex struct {
	params                        StartParams
	prefix                        string
	next                          uint64
	calls                         map[uint64]string
	thread, turn, prompt          *string
	unsupported, interruptWaiting bool
	items                         []proto.Item
	patches                       map[string][]string
	pending                       map[string]obj
	turnError                     any
	retrying                      bool
	windows                       Limits
	granted                       []string
}

func newCodex(p StartParams, prefix string) *codex {
	return &codex{params: p, prefix: prefix, calls: make(map[uint64]string), patches: make(map[string][]string), pending: make(map[string]obj)}
}

func clientInfo() obj {
	return obj{"clientInfo": obj{"name": "calin", "title": "Calin", "version": "0.0.1"}, "capabilities": obj{"experimentalApi": true}}
}

func initialized() obj { return obj{"method": "initialized", "params": obj{}} }

func (c *codex) request(method string, params obj) obj {
	c.next++
	c.calls[c.next] = method
	return obj{"id": c.next, "method": method, "params": params}
}

func (c *codex) open(prompt string) []obj {
	c.prompt = &prompt
	return []obj{c.request("initialize", clientInfo())}
}

func (c *codex) threadRequest() obj {
	o := c.params
	p := obj{"cwd": o.Cwd, "approvalPolicy": "untrusted", "sandbox": "read-only"}
	switch o.PermissionMode {
	case proto.PermissionModeAutonomous:
		p["sandbox"] = "danger-full-access"
		p["approvalPolicy"] = "never"
	case proto.PermissionModeAcceptEdits:
		p["sandbox"] = "workspace-write"
	case proto.PermissionModeAsk:
	}
	if o.Model != nil {
		p["model"] = o.Model
	}
	if o.SystemPrompt != nil && *o.SystemPrompt != "" {
		p["developerInstructions"] = o.SystemPrompt
	}
	if o.ToolEndpoint != nil {
		p["config"] = obj{"mcp_servers.calin": obj{"url": o.ToolEndpoint}}
	}
	if o.Resume != nil {
		p["threadId"] = o.Resume
		return c.request("thread/resume", p)
	}
	return c.request("thread/start", p)
}

func (c *codex) sandbox() obj {
	switch c.params.PermissionMode {
	case proto.PermissionModeAutonomous:
		return obj{"type": "dangerFullAccess"}
	case proto.PermissionModeAcceptEdits:
		roots := append([]string{c.params.Cwd}, c.params.AddDirs...)
		return obj{"type": "workspaceWrite", "writableRoots": append(roots, c.granted...), "networkAccess": true, "excludeTmpdirEnvVar": false, "excludeSlashTmp": false}
	case proto.PermissionModeAsk:
	}
	return obj{"type": "readOnly", "networkAccess": true}
}

func (c *codex) userMessage(text string) []obj {
	if c.thread == nil {
		c.prompt = &text
		return nil
	}
	p := obj{"threadId": *c.thread, "input": []obj{{"type": "text", "text": text, "text_elements": []any{}}}, "sandboxPolicy": c.sandbox(), "summary": "auto"}
	if c.params.Effort != nil {
		p["effort"] = string(*c.params.Effort)
	}
	return []obj{c.request("turn/start", p)}
}

func (c *codex) interrupt() []obj {
	c.interruptWaiting = c.turn == nil || c.thread == nil
	if c.interruptWaiting {
		return nil
	}
	return []obj{c.request("turn/interrupt", obj{"threadId": *c.thread, "turnId": *c.turn})}
}

func (c *codex) canCompact() bool { return c.thread != nil && !c.unsupported }

func (c *codex) compact() obj {
	if !c.canCompact() {
		return nil
	}
	return c.request("thread/compact/start", obj{"threadId": *c.thread})
}

func (c *codex) redact(s string) string {
	if url := c.params.ToolEndpoint; url != nil && *url != "" {
		return strings.ReplaceAll(s, *url, "<calin tool endpoint>")
	}
	return s
}

func (c *codex) line(line string) reply {
	m := object(parse(c.redact(line)))
	method, ok := m["method"].(string)
	switch {
	case m.has("id") && ok:
		return c.approval(m)
	case m.has("id"):
		return c.response(m)
	case ok:
		return reply{outputs: c.notification(method, m.child("params"))}
	}
	return reply{}
}

func (c *codex) response(m obj) reply {
	id := unsigned(m["id"])
	method := c.calls[id]
	delete(c.calls, id)
	if method == "" {
		return reply{}
	}
	if m.has("error") {
		err := m.child("error")
		msg := clip(textOr(err["message"], "the request failed"), 500)
		switch method {
		case "turn/interrupt":
			return reply{}
		case "thread/compact/start", "turn/start":
			if code := integer(err["code"]); method == "thread/compact/start" && code != nil && *code == -32601 {
				c.unsupported = true
			}
			return reply{outputs: []Output{failed(msg), TurnEnded{}}}
		}
		return fatal(msg)
	}
	result := m.child("result")
	switch method {
	case "initialize":
		return reply{writes: []obj{initialized(), c.threadRequest()}}
	case "thread/start", "thread/resume":
		c.thread = textPtr(result.child("thread")["id"])
		if c.thread == nil {
			return fatal("codex started no thread")
		}
		session := NativeSession{ID: *c.thread}
		if model := result.str("model"); model != "" {
			session.Model = &model
		}
		r := reply{outputs: []Output{session}}
		if c.prompt != nil {
			r.writes = c.userMessage(*c.prompt)
			c.prompt = nil
		}
		return r
	case "turn/start":
		c.nameTurn(result.child("turn"))
		if c.interruptWaiting {
			return reply{writes: c.interrupt()}
		}
	}
	return reply{}
}

func fatal(msg string) reply { return reply{outputs: []Output{failed(msg)}, fatal: &msg} }

func (c *codex) nameTurn(turn obj) {
	if id := textPtr(turn["id"]); id != nil {
		c.turn = id
	}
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
	c.pending[id] = m
	return reply{outputs: []Output{PermissionAsk{Request: request, Access: access}}}
}

func (c *codex) decide(d Decision) obj {
	m, ok := c.pending[d.RequestID]
	if !ok {
		return nil
	}
	delete(c.pending, d.RequestID)
	action := "decline"
	if d.Decision.Allows() {
		action = "accept"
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
