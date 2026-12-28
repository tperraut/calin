package agents

import (
	"fmt"
	"strings"

	"calin/internal/proto"
)

type scope struct {
	messageID *string
	block     *block
}

type block struct {
	id, owner, kind string
	index           *uint64
	text            strings.Builder
	started         bool
}

func (c *claude) newBlock(owner, kind string, index *uint64) *block {
	c.minted++
	return &block{id: fmt.Sprintf("%s-%d", c.prefix, c.minted), owner: owner, kind: kind, index: index}
}

func (b *block) content(s string) proto.ItemContent {
	if b.kind == "thinking" {
		return &proto.ContentReasoning{Text: s}
	}
	return &proto.ContentText{Text: s}
}

func (c *claude) startBlock(b *block) {
	if !b.started {
		b.started = true
		c.event(b.owner, started(b.id, b.content("")))
	}
}

func (c *claude) appendBlock(b *block, s string) {
	if s == "" {
		return
	}
	c.startBlock(b)
	b.text.WriteString(s)
	var d proto.ItemDelta = &proto.DeltaText{Text: s}
	if b.kind == "thinking" {
		d = &proto.DeltaReasoning{Text: s}
	}
	c.event(b.owner, delta(b.id, d))
}

func (c *claude) closeBlock(s *scope) {
	if b := s.block; b != nil && b.started {
		c.event(b.owner, completed(b.id, proto.ItemStatusCompleted, b.content(b.text.String())))
	}
	s.block = nil
}

func (c *claude) closeScope(key string) {
	if s := c.scopes[key]; s != nil {
		c.closeBlock(s)
		delete(c.scopes, key)
	}
}

func (c *claude) scopeFor(m obj) *scope {
	parent, ok := m["parent_tool_use_id"].(string)
	if !ok {
		return &c.lead
	}
	if c.scopes[parent] == nil {
		c.scopes[parent] = &scope{}
	}
	return c.scopes[parent]
}

func (c *claude) stream(m obj) {
	if !m.has("event") {
		return
	}
	parent := m.str("parent_tool_use_id")
	s := c.scopeFor(m)
	e := m.child("event")
	idx := uintPtr(e["index"])
	id := textPtr(e.child("message")["id"])
	if id == nil {
		id = textPtr(m["api_message_id"])
	}
	if id != nil && !same(s.messageID, id) {
		c.closeBlock(s)
		s.messageID = id
	}
	switch e.str("type") {
	case "message_start", "message_stop":
		c.closeBlock(s)
	case "content_block_start":
		c.closeBlock(s)
		content := e.child("content_block")
		kind := content.str("type")
		if kind != "text" && kind != "thinking" {
			return
		}
		s.block = c.newBlock(c.owner(parent), kind, idx)
		if kind == "text" {
			c.startBlock(s.block)
		}
		c.appendBlock(s.block, content.str(kind))
	case "content_block_delta":
		d := e.child("delta")
		if b := s.block; b != nil && same(idx, b.index) && d["type"] == b.kind+"_delta" {
			c.appendBlock(b, d.str(b.kind))
		}
	case "content_block_stop":
		if s.block != nil && same(idx, s.block.index) {
			c.closeBlock(s)
		}
	}
}

func (c *claude) assistant(m obj) {
	if !m.has("message") {
		return
	}
	inner := m.child("message")
	if m["is_api_error_message"] == true || textPtr(m["error"]) != nil {
		c.reportError(blockText(inner["content"]))
		return
	}
	parent := m.str("parent_tool_use_id")
	owner := c.owner(parent)
	s := c.scopeFor(m)
	streamed := s.messageID != nil && inner["id"] == *s.messageID
	for _, row := range array(inner["content"]) {
		part := object(row)
		kind := part.str("type")
		switch kind {
		case "text", "thinking":
			text := part.str(kind)
			if streamed {
				if s.block == nil || s.block.kind != kind {
					continue
				}
				if text != "" {
					c.startBlock(s.block)
					s.block.text.Reset()
					s.block.text.WriteString(text)
				}
				c.closeBlock(s)
			} else if kind == "text" || text != "" {
				b := c.newBlock(owner, kind, nil)
				c.startBlock(b)
				c.event(owner, completed(b.id, proto.ItemStatusCompleted, b.content(text)))
			}
		case "tool_use":
			id, name := textPtr(part["id"]), textPtr(part["name"])
			if id != nil && name != nil {
				c.startTool(*id, *name, toolInput(part), owner)
			}
		}
	}
}
