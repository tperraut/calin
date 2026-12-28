package agents

import (
	"slices"

	"calin/internal/proto"
)

type codexItem struct {
	native, id, thread string
	content            proto.ItemContent
	owner              *string
	answers            uint32
	allowed            *bool
}

func (c *codex) openItem(native any) *codexItem {
	for i := range c.items {
		if c.items[i].native == native {
			return &c.items[i]
		}
	}
	return nil
}

func itemStatus(item obj) proto.ItemStatus {
	switch item.str("status") {
	case "failed":
		return proto.ItemStatusFailed
	case "declined":
		return proto.ItemStatusDeclined
	}
	return proto.ItemStatusCompleted
}

func (c *codex) itemEvent(method string, p obj, owner *string) []Output {
	switch method {
	case "item/started":
		return c.itemStarted(p, owner)
	case "item/completed":
		return c.itemCompleted(p.child("item"), owner)
	default:
		return c.stream(method, p)
	}
}

func (c *codex) itemStarted(p obj, owner *string) []Output {
	item := p.child("item")
	native, ok := item["id"].(string)
	if !ok {
		return nil
	}
	var out []Output
	if item["type"] == "agentMessage" || item["type"] == "reasoning" {
		out = c.leaveRunning(owner, 1)
	}
	content := codexContent(c.params.Cwd, item)
	if content == nil {
		return out
	}
	if item["type"] == "fileChange" && array(item["changes"]) != nil {
		c.patches[native] = content.(*proto.ContentTool).Locations
	}
	id := c.prefix + "-" + native
	c.items = append(c.items, codexItem{native: native, id: id, thread: p.str("threadId"), content: content, owner: owner})
	out = append(out, eventOf(owner, started(id, content)))
	return append(out, c.subagents.assign(item, owner, id)...)
}

func (c *codex) itemCompleted(item obj, owner *string) []Output {
	out, cut := c.lateCompletion(item)
	native, ok := item["id"].(string)
	if cut || !ok {
		return out
	}
	content := codexContent(c.params.Cwd, item)
	if content == nil {
		return out
	}
	id := c.prefix + "-" + native
	if i := slices.IndexFunc(c.items, func(it codexItem) bool { return it.native == native }); i >= 0 {
		owner = c.items[i].owner
		c.items = slices.Delete(c.items, i, i+1)
	} else {
		out = append(out, eventOf(owner, started(id, content)))
	}
	out = append(out, eventOf(owner, completed(id, itemStatus(item), content)))
	return append(out, c.subagents.assign(item, owner, id)...)
}

func (c *codex) stream(method string, p obj) []Output {
	item := c.openItem(p["itemId"])
	text := p.str("delta")
	if method == "item/reasoning/summaryPartAdded" && unsigned(p["summaryIndex"]) > 0 {
		text = "\n\n"
		method = "item/reasoning/textDelta"
	}
	if text == "" || item == nil {
		return nil
	}
	var d proto.ItemDelta
	switch method {
	case "item/agentMessage/delta":
		d = &proto.DeltaText{Text: text}
	case "item/reasoning/summaryTextDelta", "item/reasoning/textDelta":
		d = &proto.DeltaReasoning{Text: text}
	case "item/commandExecution/outputDelta":
		d = &proto.DeltaOutput{Text: text}
	default:
		return nil
	}
	return []Output{eventOf(item.owner, delta(item.id, d))}
}
