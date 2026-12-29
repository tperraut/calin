package agents

import (
	"fmt"
	"strings"
	"time"

	"calin/internal/proto"
)

func (a *mockAgent) turn(prompt string) {
	s := demoScript(prompt)
	if s.kind != "" && (s.kind != "limit" || !a.ranOut) {
		a.demo(s)
		return
	}
	q := quote(prompt)
	a.stream(&proto.ContentReasoning{}, "The request is: ", q, ". ", "I should look at the tests first, ", "then make the smallest change that satisfies it.")
	a.say("I'll start by ", "running the test suite ", "to see where ", "things stand.")
	a.plan(0)
	a.tool(bash("cargo test -q"), "", "running 3 tests\n", "...\n", "test result: ok. 3 passed; 0 failed\n")
	a.plan(1)
	a.subagent()
	a.edit(q)
	a.plan(2)
	a.say("Done. ", "You asked: \"", q, "\". ", "The tests pass and the change is in calin-mock-notes.md.")
	a.plan(3)
	const offer = "is one of `"
	if at := strings.LastIndex(prompt, offer); at >= 0 {
		word, _, _ := strings.Cut(prompt[at+len(offer):], "`")
		if word != "" {
			a.say("VERDICT: ", word)
		}
	}
	a.usage()
}

func bash(command string) *proto.ContentTool {
	return &proto.ContentTool{Name: "Bash", ToolKind: proto.ToolKindExecute, Title: command, Input: raw(obj{"command": command})}
}

func (a *mockAgent) locations() []string {
	if a.path != "" {
		return []string{a.path}
	}
	return nil
}

func (a *mockAgent) edit(subject string) {
	note := fmt.Sprintf("- turn %d: %s\n", a.turns, subject)
	a.tool(&proto.ContentTool{Name: "Edit", ToolKind: proto.ToolKindEdit, Title: notes, Input: raw(obj{"file_path": notes, "old_string": "", "new_string": note}), Locations: a.locations()}, note)
}

func (a *mockAgent) leaveSubagent() { a.inside = ""; a.open = a.calling; a.calling = nil }

func (a *mockAgent) subagent() {
	const task = "Read the project notes"
	input := obj{"description": task, "subagent_type": "explorer", "prompt": "Read calin-mock-notes.md and say what it holds."}
	if !a.start(&proto.ContentTool{Name: "Agent", ToolKind: proto.ToolKindTask, Title: task, Input: raw(input)}) || !a.pause(a.delay) {
		return
	}
	key := a.open.ID
	a.Emit(SubagentStart{Key: key, Role: "explorer", Description: task, ItemID: &key})
	a.calling, a.open, a.inside = a.open, nil, key
	n := a.turns - 1
	a.tool(&proto.ContentTool{Name: "Read", ToolKind: proto.ToolKindRead, Title: notes, Input: raw(obj{"file_path": notes}), Locations: a.locations()}, "", fmt.Sprintf("%d notes from earlier turns\n", n))
	a.say("The notes file holds ", "one line ", "per earlier turn.")
	if !a.pause(a.delay) {
		return
	}
	a.Emit(SubagentEnded{Key: key, OK: true})
	a.leaveSubagent()
	a.chunk(fmt.Sprintf("The notes file holds %d lines.\n", n))
	a.complete(proto.ItemStatusCompleted)
}

func (a *mockAgent) plan(done int) {
	var entries []proto.PlanEntry
	for i, title := range []string{"Run the test suite", "Make the change", "Summarize the result"} {
		status := proto.PlanStatusPending
		if i == done {
			status = proto.PlanStatusInProgress
		} else if i < done {
			status = proto.PlanStatusCompleted
		}
		entries = append(entries, proto.PlanEntry{Content: title, Status: status})
	}
	a.event(Event{&proto.EventPlanUpdated{Entries: entries}})
}

func (a *mockAgent) usage() {
	n := a.turns
	if a.event(Event{mockContext(n)}) && a.event(Event{&proto.EventUsage{CacheRead: new(800 * n), CacheWrite: new(100 * n), CostUSD: .0125 * float64(n), TokensIn: 1200 * n, TokensOut: 350 * n}}) {
		a.Emit(Limits{mockWindow(n)})
	}
}

func mockWindow(turns uint64) proto.LimitWindow {
	const period = int64(5 * time.Hour / time.Millisecond)
	reset := (time.Now().UnixMilli()/period + 1) * period
	return proto.LimitWindow{Name: "five_hour", Used: float64(min(95, 10+turns*2)) / 100, ResetsAt: &reset}
}

func mockContext(n uint64) *proto.EventContextUsage {
	messages := 4000 * n
	used := 12300 + messages
	return &proto.EventContextUsage{UsedTokens: used, MaxTokens: 200000, Categories: []proto.ContextCategory{
		{ID: "system_prompt", Name: "System prompt", Tokens: 3400, Kind: proto.ContextKindUsed},
		{ID: "system_tools", Name: "System tools", Tokens: 6800, Kind: proto.ContextKindUsed},
		{ID: "memory_files", Name: "Memory files", Tokens: 1200, Kind: proto.ContextKindUsed},
		{ID: "skills", Name: "Skills", Tokens: 900, Kind: proto.ContextKindUsed},
		{ID: "messages", Name: "Messages", Tokens: messages, Kind: proto.ContextKindUsed},
		{ID: "autocompact_buffer", Name: "Autocompact buffer", Tokens: 33000, Kind: proto.ContextKindBuffer},
		{ID: "free_space", Name: "Free space", Tokens: 167000 - min(used, 167000), Kind: proto.ContextKindFree},
	}, Details: []proto.ContextDetail{
		{Category: "messages", Name: "Read", Tokens: messages / 2},
		{Category: "messages", Name: "Bash", Tokens: messages / 4},
		{Category: "messages", Name: "Agent's messages", Tokens: messages / 5},
		{Category: "messages", Name: "Your messages", Tokens: messages / 20},
		{Category: "memory_files", Name: "User", Tokens: 1200},
	}}
}
