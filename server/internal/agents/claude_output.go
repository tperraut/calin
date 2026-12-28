package agents

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"calin/internal/proto"
)

func resultText(content any) (string, string) {
	if s, ok := content.(string); ok {
		return s, s
	}
	var parts []string
	var model strings.Builder
	for _, row := range array(content) {
		m := object(row)
		s, ok := row.(string)
		if m["type"] == "image" {
			parts = append(parts, "[image]")
			continue
		}
		if m["type"] == "text" {
			s, ok = m["text"].(string)
		}
		if ok {
			parts = append(parts, s)
			model.WriteString(s)
		}
	}
	return strings.Join(parts, "\n"), model.String()
}

func capped(text string) string {
	const limit = 64 * 1024
	if len(text) <= limit {
		return text
	}
	end := limit
	for !utf8.RuneStart(text[end]) {
		end--
	}
	return fmt.Sprintf("%s\n[output truncated: first %d of %d bytes]", text[:end], end, len(text))
}

type savedOutput struct{ path, id string }

func (c *claude) measure(call toolCall, ok bool, text string, result obj) Event {
	event := &proto.EventToolOutputMeasured{ItemID: call.id, Tool: call.tool.Name, ModelBytes: uint64(len(text))}
	if ok && call.tool.Name == "Read" {
		for _, s := range slices.Backward(c.saved) {
			if call.input["file_path"] == s.path {
				event.ReadsBack = &s.id
				break
			}
		}
	}
	bound, path := outputBound(call.tool.Name, text, result)
	event.Bound = bound
	if path != "" {
		if len(c.saved) == 64 {
			c.saved = c.saved[1:]
		}
		c.saved = append(c.saved, savedOutput{path, call.id})
	}
	return Event{event}
}

func outputBound(tool, text string, result obj) (*proto.OutputBound, string) {
	if path, size := result.str("persistedOutputPath"), uintPtr(result["persistedOutputSize"]); path != "" && size != nil {
		return &proto.OutputBound{Kind: proto.OutputBoundKindSaved, Full: *size, Unit: proto.SizeUnitBytes}, path
	}
	if strings.HasPrefix(tool, "mcp__") {
		_, after, found := strings.Cut(text, "Error: result (")
		digits, _, _ := strings.Cut(after, " characters")
		_, saved, ok := strings.Cut(after, "exceeds maximum allowed tokens. Output has been saved to ")
		if n, err := parseSize(digits); found && ok && err == nil {
			line, _, _ := strings.Cut(saved, "\n")
			return &proto.OutputBound{Kind: proto.OutputBoundKindSaved, Full: n, Unit: proto.SizeUnitChars}, strings.TrimSuffix(strings.TrimSuffix(line, "\r"), ".")
		}
	}
	if tool == "Read" {
		_, after, found := strings.Cut(text, "File content (")
		digits, _, ok := strings.Cut(after, " tokens) exceeds maximum allowed tokens")
		if n, err := parseSize(digits); found && ok && err == nil {
			return &proto.OutputBound{Kind: proto.OutputBoundKindRefused, Full: n, Unit: proto.SizeUnitTokens}, ""
		}
	}
	return nil, ""
}

func parseSize(s string) (uint64, error) {
	return strconv.ParseUint(strings.ReplaceAll(strings.TrimSpace(s), ",", ""), 10, 64)
}
