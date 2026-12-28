package agents

import (
	"strings"

	"calin/internal/proto"
)

func codexContent(cwd string, m obj) proto.ItemContent {
	tool := &proto.ContentTool{}
	switch m.str("type") {
	case "agentMessage":
		return &proto.ContentText{Text: m.str("text")}
	case "reasoning":
		var parts []string
		for _, p := range array(m["summary"]) {
			if s, ok := p.(string); ok {
				parts = append(parts, s)
			}
		}
		return &proto.ContentReasoning{Text: strings.Join(parts, "\n\n")}
	case "commandExecution":
		tool.Name, tool.ToolKind, tool.Title = "shell", proto.ToolKindExecute, m.str("command")
		tool.Input = raw(obj{"command": m["command"], "cwd": m["cwd"]})
		tool.Output = textPtr(m["aggregatedOutput"])
	case "fileChange":
		deletes := true
		for _, row := range array(m["changes"]) {
			change := object(row)
			if path, ok := change["path"].(string); ok {
				tool.Locations = append(tool.Locations, rooted(cwd, path))
			}
			deletes = deletes && change.child("kind")["type"] == "delete"
		}
		tool.Name, tool.ToolKind, tool.Title = "apply_patch", proto.ToolKindEdit, strings.Join(tool.Locations, ", ")
		if deletes && len(tool.Locations) > 0 {
			tool.ToolKind = proto.ToolKindDelete
		}
		tool.Input = raw(obj{"changes": m["changes"]})
	case "mcpToolCall":
		tool.Name, tool.ToolKind, tool.Title = "mcp__"+m.str("server")+"__"+m.str("tool"), proto.ToolKindOther, m.str("tool")
		tool.Input = raw(m["arguments"])
		if m["error"] != nil {
			tool.Output = new(errorText(m["error"]))
		} else if m["result"] != nil {
			text := blockText(m.child("result")["content"])
			if text == "" {
				text = string(raw(m["result"]))
			}
			tool.Output = &text
		}
	case "webSearch":
		tool.Name, tool.ToolKind, tool.Title = "web_search", proto.ToolKindFetch, m.str("query")
		tool.Input = raw(obj{"query": m["query"]})
	case "collabAgentToolCall", "subAgentActivity":
		tool.Title = m.str("prompt")
		if givesTask(m) {
			tool.Name, tool.ToolKind = "spawn_agent", proto.ToolKindTask
			if m["type"] == "subAgentActivity" {
				tool.Title = taskDescription(m)
			}
		} else if m["type"] == "collabAgentToolCall" {
			tool.Name, tool.ToolKind = textOr(m["tool"], "agent"), proto.ToolKindOther
		} else {
			return nil
		}
		tool.Input = raw(m)
	default:
		return nil
	}
	return tool
}

func blockText(v any) string {
	var parts []string
	for _, b := range array(v) {
		if s, ok := object(b)["text"].(string); ok {
			parts = append(parts, s)
		}
	}
	return strings.Join(parts, "\n")
}
