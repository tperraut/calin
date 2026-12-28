package agents

import (
	"cmp"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"

	"calin/internal/proto"
)

func contextUsage(m obj) *proto.EventContextUsage {
	used, limit := uintPtr(m["totalTokens"]), uintPtr(m["maxTokens"])
	if used == nil || limit == nil {
		return nil
	}
	u := &proto.EventContextUsage{UsedTokens: *used, MaxTokens: *limit}
	for _, row := range array(m["categories"]) {
		cat := object(row)
		id, tokens := textPtr(cat["id"]), uintPtr(cat["tokens"])
		if id == nil || tokens == nil {
			continue
		}
		kind := proto.ContextKindUsed
		switch cat.str("kind") {
		case "deferred":
			kind = proto.ContextKindDeferred
		case "buffer":
			kind = proto.ContextKindBuffer
		case "free":
			kind = proto.ContextKindFree
		}
		u.Categories = append(u.Categories, proto.ContextCategory{ID: *id, Name: textOr(cat["name"], *id), Tokens: *tokens, Kind: kind})
	}
	breakdown := m.child("messageBreakdown")
	add := func(name string, n uint64) {
		if n > 0 {
			u.Details = append(u.Details, proto.ContextDetail{Category: "messages", Name: name, Tokens: n})
		}
	}
	for _, row := range array(breakdown["toolCallsByType"]) {
		tool := object(row)
		name, a, b := textPtr(tool["name"]), uintPtr(tool["callTokens"]), uintPtr(tool["resultTokens"])
		if name != nil && a != nil && b != nil {
			add(*name, *a+*b)
		}
	}
	slices.SortFunc(u.Details, func(a, b proto.ContextDetail) int {
		return cmp.Or(cmp.Compare(b.Tokens, a.Tokens), cmp.Compare(a.Name, b.Name))
	})
	add("Your messages", unsigned(breakdown["userMessageTokens"]))
	add("Agent's messages", unsigned(breakdown["assistantMessageTokens"]))
	add("Attachments", unsigned(breakdown["attachmentTokens"]))
	files := map[string]uint64{}
	for _, row := range array(m["memoryFiles"]) {
		file := object(row)
		if k, n := textPtr(file["type"]), uintPtr(file["tokens"]); k != nil && n != nil {
			files[*k] += *n
		}
	}
	for _, name := range slices.Sorted(maps.Keys(files)) {
		u.Details = append(u.Details, proto.ContextDetail{Category: "memory_files", Name: name, Tokens: files[name]})
	}
	return u
}

func (c *claude) result(m obj) {
	c.closeAll(false)
	c.count(m)
	totals := c.totals
	c.emit(Event{&totals})
	subtype, has := m["subtype"].(string)
	if (m["is_error"] == true || has && subtype != "success") && !strings.HasPrefix(m.str("terminal_reason"), "aborted") {
		text := failureText(m)
		c.reportError(text)
		hit := limitText(text)
		if c.refused != nil {
			if hit == nil {
				hit = &LimitReached{}
			}
			hit.Window = &c.refused.Name
			if c.refused.ResetsAt != nil {
				hit.ResetsAt = c.refused.ResetsAt
			}
		}
		if hit != nil {
			c.emit(*hit)
		}
	}
	c.turnError = ""
	c.refused = nil
	c.emit(TurnEnded{})
}

func (c *claude) reportError(text string) {
	msg := clip(text, 500)
	if msg != "" && msg != c.turnError {
		c.emit(failed(msg))
		c.turnError = msg
	}
}

func failureText(m obj) string {
	if result := firstText(m, "result"); result != "" {
		return result
	}
	var errors []string
	for _, v := range array(m["errors"]) {
		if s, ok := v.(string); ok {
			errors = append(errors, s)
		}
	}
	if len(errors) > 0 {
		return strings.Join(errors, "\n")
	}
	s := textOr(m["subtype"], "success")
	switch s {
	case "error_max_turns":
		return "The agent reached its turn limit."
	case "error_max_budget_usd":
		return "The agent reached its budget."
	case "success":
		return "The turn ended with an error."
	}
	return "The turn ended with an error (" + s + ")."
}

func addTokens(prev, n *uint64) *uint64 {
	if prev == nil || n == nil || *prev+*n < *prev {
		return nil
	}
	return new(*prev + *n)
}

func (c *claude) count(m obj) {
	t := &c.totals
	if cost, ok := number(m["total_cost_usd"]); ok {
		t.CostUSD = max(cost, t.CostUSD)
	}
	if models := m.child("modelUsage"); len(models) > 0 {
		var in, out uint64
		read, write := new(uint64), new(uint64)
		for _, v := range models {
			u := object(v)
			in += unsigned(u["inputTokens"]) + unsigned(u["cacheReadInputTokens"]) + unsigned(u["cacheCreationInputTokens"])
			out += unsigned(u["outputTokens"])
			read = addTokens(read, uintPtr(u["cacheReadInputTokens"]))
			write = addTokens(write, uintPtr(u["cacheCreationInputTokens"]))
		}
		if in >= t.TokensIn {
			t.TokensIn, t.CacheRead, t.CacheWrite = in, read, write
		}
		t.TokensOut = max(out, t.TokensOut)
	} else if m.has("usage") {
		u := m.child("usage")
		if t.TokensIn == 0 {
			t.CacheRead, t.CacheWrite = new(uint64), new(uint64)
		}
		t.CacheRead = addTokens(t.CacheRead, uintPtr(u["cache_read_input_tokens"]))
		t.CacheWrite = addTokens(t.CacheWrite, uintPtr(u["cache_creation_input_tokens"]))
		t.TokensIn += unsigned(u["input_tokens"]) + unsigned(u["cache_read_input_tokens"]) + unsigned(u["cache_creation_input_tokens"])
		t.TokensOut += unsigned(u["output_tokens"])
	}
}

func epochMS(n float64) *int64 {
	if n <= 0 || n >= 1e15 {
		return nil
	}
	if n < 1e12 {
		n *= 1000
	}
	return new(int64(math.Round(n)))
}

func limitText(text string) *LimitReached {
	lower := strings.ToLower(text)
	if _, tail, ok := strings.Cut(lower, "usage limit reached"); ok {
		_, rest, _ := strings.Cut(tail, "|")
		rest = strings.TrimSpace(rest)
		i := 0
		for i < len(rest) && rest[i] >= '0' && rest[i] <= '9' {
			i++
		}
		seconds, _ := strconv.ParseFloat(rest[:i], 64)
		return &LimitReached{ResetsAt: epochMS(seconds)}
	}
	_, rest, _ := strings.Cut(lower, "hit your ")
	kind, _, ok := strings.Cut(rest, "limit")
	if !ok {
		return nil
	}
	switch strings.TrimSpace(kind) {
	case "session", "5-hour":
		return &LimitReached{Window: new("five_hour")}
	case "weekly":
		return &LimitReached{Window: new("seven_day")}
	case "", "usage", "monthly", "opus", "sonnet":
		return &LimitReached{}
	}
	return nil
}

func refuses(m obj) bool { return !strings.HasPrefix(textOr(m["status"], "allowed"), "allowed") }

func (c *claude) rateLimits(info obj) {
	var windows Limits
	add := func(name string, m obj) {
		if strings.TrimSpace(name) == "" || m == nil {
			return
		}
		refused := refuses(m)
		used, ok := number(m["utilization"])
		if !ok {
			if !refused {
				return
			}
			used = 1
		}
		reset, _ := number(m["resetsAt"])
		windows = append(windows, proto.LimitWindow{Name: name, Used: max(0, min(1, used)), Refused: refused || refuses(info) && name == info.str("rateLimitType"), ResetsAt: epochMS(reset)})
	}
	unified := info.child("unifiedWindows")
	for _, name := range slices.Sorted(maps.Keys(unified)) {
		add(name, unified.child(name))
	}
	if len(windows) == 0 {
		add(info.str("rateLimitType"), info)
	}
	if len(windows) == 0 {
		return
	}
	c.refused = nil
	for _, w := range windows {
		if w.Refused {
			c.refused = &w
			break
		}
	}
	c.emit(windows)
}
