package agents

import (
	"slices"

	"calin/internal/proto"
)

type leftCommand struct{ native, key, thread string }

func (item codexItem) runningCommand() (string, bool) {
	tool, ok := item.content.(*proto.ContentTool)
	if !ok || tool.ToolKind != proto.ToolKindExecute || item.allowed != nil && !*item.allowed {
		return "", false
	}
	return tool.Title, true
}

func (c *codex) answered(owner *string, p obj) []Output {
	for i := range c.items {
		if c.items[i].owner == owner {
			c.items[i].answers++
		}
	}
	// The first answer called the command. A second means the call returned.
	return append(c.leaveRunning(owner, 2), c.tokens.reading(p))
}

func (c *codex) leaveRunning(owner *string, minimum uint32) []Output {
	var out []Output
	for _, item := range c.items {
		if item.owner == owner && item.answers >= minimum {
			out = c.leave(item, out)
		}
	}
	return out
}

func (c *codex) hasLeft(native string) bool {
	return slices.ContainsFunc(c.commands, func(cmd leftCommand) bool { return cmd.native == native })
}

func (c *codex) leave(item codexItem, out []Output) []Output {
	command, ok := item.runningCommand()
	if !ok || c.hasLeft(item.native) {
		return out
	}
	c.commands = append(c.commands, leftCommand{native: item.native, key: item.id, thread: item.thread})
	return append(out, SubagentStart{Key: item.id, Role: CommandRole, Description: oneLine(command), ItemID: &item.id})
}

func (c *codex) lateCompletion(item obj) ([]Output, bool) {
	native, ok := item["id"].(string)
	if !ok {
		return nil, false
	}
	cut := c.cut[native]
	delete(c.cut, native)
	for i, cmd := range c.commands {
		if cmd.native == native {
			c.commands = slices.Delete(c.commands, i, i+1)
			return []Output{SubagentEnded{Key: cmd.key, OK: itemStatus(item) == proto.ItemStatusCompleted}}, cut
		}
	}
	return nil, cut
}

func (c *codex) closeTurn(owner *string, finished bool) []Output {
	var out []Output
	c.items = slices.DeleteFunc(c.items, func(item codexItem) bool {
		if item.owner != owner {
			return false
		}
		status := CutStatus(item.content)
		if _, running := item.runningCommand(); running && (finished || c.hasLeft(item.native)) {
			status = proto.ItemStatusCompleted
		}
		out = c.leave(item, out)
		c.cut[item.native] = true
		out = append(out, eventOf(owner, completed(item.id, status, item.content)))
		return true
	})
	return out
}
