package agents

import (
	"fmt"
	"slices"
	"strings"

	"calin/internal/proto"
)

func (c *codex) notification(method string, p obj) []Output {
	if id := textPtr(p["threadId"]); id != nil && c.thread != nil && *id != *c.thread {
		return nil
	}
	switch method {
	case "turn/started":
		c.nameTurn(p.child("turn"))
		c.turnError = nil
		c.retrying = false
	case "turn/completed":
		return c.turnCompleted(p.child("turn"))
	case "error":
		if c.turn == nil || p["turnId"] != *c.turn {
			return nil
		}
		if p["willRetry"] != true {
			c.turnError = p["error"]
			return nil
		}
		if overloaded(p.child("error")) {
			c.retrying = true
			return []Output{Overloaded}
		}
		return []Output{RetryOther}
	case "turn/plan/updated":
		var entries []proto.PlanEntry
		for _, row := range array(p["plan"]) {
			step := object(row)
			status, ok := step["status"].(string)
			text := textPtr(step["step"])
			if !ok || text == nil {
				continue
			}
			state := proto.PlanStatusPending
			switch status {
			case "completed":
				state = proto.PlanStatusCompleted
			case "inProgress":
				state = proto.PlanStatusInProgress
			}
			entries = append(entries, proto.PlanEntry{Content: *text, Status: state})
		}
		return []Output{Event{&proto.EventPlanUpdated{Entries: entries}}}
	case "thread/tokenUsage/updated":
		usage := p.child("tokenUsage")
		total := usage.child("total")
		out := []Output{Event{&proto.EventUsage{TokensIn: unsigned(total["inputTokens"]), TokensOut: unsigned(total["outputTokens"]), CacheRead: uintPtr(total["cachedInputTokens"]), CacheWrite: uintPtr(total["cacheWriteInputTokens"])}}}
		used, maxTokens := uintPtr(usage.child("last")["totalTokens"]), uintPtr(usage["modelContextWindow"])
		if used != nil && maxTokens != nil {
			out = append(out, Event{&proto.EventContextUsage{UsedTokens: *used, MaxTokens: *maxTokens}})
		}
		return out
	case "account/rateLimits/updated":
		if windows := codexWindows(p.child("rateLimits")); len(windows) > 0 {
			c.windows = windows
			return []Output{windows}
		}
	case "item/started", "item/completed":
		return c.item(p.child("item"), method == "item/completed")
	default:
		return c.stream(method, p)
	}
	return nil
}

func (c *codex) stream(method string, p obj) []Output {
	id := c.prefix + "-" + p.str("itemId")
	text := p.str("delta")
	if method == "item/reasoning/summaryPartAdded" && unsigned(p["summaryIndex"]) > 0 {
		text = "\n\n"
		method = "item/reasoning/textDelta"
	}
	if text == "" || textPtr(p["itemId"]) == nil || !slices.ContainsFunc(c.items, func(i proto.Item) bool { return i.ID == id }) {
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
	return []Output{delta(id, d)}
}

func (c *codex) item(m obj, done bool) []Output {
	if done && m["type"] == "contextCompaction" {
		return []Output{observed()}
	}
	native, ok := m["id"].(string)
	if !ok {
		return nil
	}
	content := codexContent(c.params.Cwd, m)
	if content == nil {
		return nil
	}
	id := c.prefix + "-" + native
	if !done {
		if m["type"] == "fileChange" && array(m["changes"]) != nil {
			c.patches[native] = content.(*proto.ContentTool).Locations
		}
		c.items = append(c.items, proto.Item{ID: id, Content: content, Status: proto.ItemStatusRunning})
		return []Output{started(id, content)}
	}
	var out []Output
	if i := slices.IndexFunc(c.items, func(i proto.Item) bool { return i.ID == id }); i >= 0 {
		c.items = slices.Delete(c.items, i, i+1)
	} else {
		out = append(out, started(id, content))
	}
	status := proto.ItemStatusCompleted
	switch m.str("status") {
	case "failed":
		status = proto.ItemStatusFailed
	case "declined":
		status = proto.ItemStatusDeclined
	}
	return append(out, completed(id, status, content))
}

func (c *codex) finish() []Output {
	var out []Output
	for _, item := range c.items {
		out = append(out, completed(item.ID, CutStatus(item.Content), item.Content))
	}
	c.items = nil
	clear(c.pending)
	return out
}

func (c *codex) turnCompleted(turn obj) []Output {
	out := c.finish()
	c.turn = nil
	c.interruptWaiting = false
	earlier, retrying := c.turnError, c.retrying
	c.turnError = nil
	c.retrying = false
	if turn["status"] == "failed" {
		err := turn["error"]
		msg := errorText(err)
		if msg == "" {
			msg = errorText(earlier)
		}
		if msg == "" {
			msg = "the turn failed"
		}
		out = append(out, failed(msg))
		switch {
		case object(err)["codexErrorInfo"] == "usageLimitExceeded" || object(earlier)["codexErrorInfo"] == "usageLimitExceeded":
			out = append(out, c.fullWindow())
		case overloaded(object(err)) || overloaded(object(earlier)):
			out = append(out, OverloadFailed)
		case retrying:
			out = append(out, RetryFinished)
		}
	} else if retrying && turn["status"] != "interrupted" {
		out = append(out, RetryFinished)
	}
	return append(out, TurnEnded{})
}

func (c *codex) fullWindow() LimitReached {
	var hit LimitReached
	for _, w := range c.windows {
		if (w.Used >= 1 || w.Refused) && (hit.Window == nil || w.ResetsAt == nil || hit.ResetsAt != nil && *hit.ResetsAt <= *w.ResetsAt) {
			hit = LimitReached{Window: &w.Name, ResetsAt: w.ResetsAt}
		}
	}
	return hit
}

func codexWindows(snapshot obj) Limits {
	var windows Limits
	for _, key := range []string{"primary", "secondary"} {
		w := snapshot.child(key)
		used, ok := number(w["usedPercent"])
		if !ok {
			continue
		}
		name := key
		if mins := integer(w["windowDurationMins"]); mins != nil {
			switch *mins {
			case 300:
				name = "five_hour"
			case 10080:
				name = "seven_day"
			default:
				name = fmt.Sprintf("%d_minutes", *mins)
			}
		}
		windows = append(windows, proto.LimitWindow{Name: name, Used: max(0, min(1, used/100)), ResetsAt: seconds(w["resetsAt"]), Refused: snapshot["rateLimitReachedType"] != nil && used >= 100})
	}
	return windows
}

func overloaded(err obj) bool {
	info := err.child("codexErrorInfo")
	disconnected := info.child("responseStreamDisconnected") != nil
	if err["codexErrorInfo"] == "serverOverloaded" || disconnected && err["additionalDetails"] == "Selected model is at capacity. Please try a different model." {
		return true
	}
	if !disconnected && !info.has("httpConnectionFailed") && err["codexErrorInfo"] != "other" {
		return false
	}
	for _, key := range []string{"additionalDetails", "message"} {
		reason, _, _ := strings.Cut(err.str(key), ", url:")
		reason = strings.ReplaceAll(strings.ToLower(reason), "currently ", "")
		if strings.Contains(reason, "model is overloaded") || strings.Contains(reason, "server overloaded") || strings.Contains(reason, "server is overloaded") {
			return true
		}
	}
	return false
}

func errorText(v any) string { return clip(textOr(v, object(v).str("message")), 500) }
