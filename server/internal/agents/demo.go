package agents

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	"calin/internal/proto"
)

type demo struct {
	kind, subject, extra string
	steps                bool
}

var directive = regexp.MustCompile(`(?:^|[^a-zA-Z0-9])((?i:demo)[\t\n\f\r ]*:[\t\n\f\r ]*([a-zA-Z0-9_-]+))`)

func directives(s string) ([]string, string) {
	var found []string
	var kept strings.Builder
	from := 0
	for _, match := range directive.FindAllStringSubmatchIndex(s, -1) {
		word := strings.ToLower(s[match[4]:match[5]])
		switch word {
		case "orchestrate", "child", "note", "question", "steps", "checklist", "ask", "impact", "limit", "overload", "busy", "ponder", "background", "gh":
			found = append(found, word)
			kept.WriteString(s[from:match[2]])
			kept.WriteString(" ")
			from = match[1]
		}
	}
	kept.WriteString(s[from:])
	return found, strings.Join(strings.Fields(kept.String()), " ")
}

func demoScript(s string) demo {
	for _, marker := range []struct{ prefix, kind string }{{"[Calin] Report from child session \"", "report"}, {"[Calin] Note from child session \"", "child_note"}, {"[Calin] Question from \"", "question"}} {
		if _, tail, ok := strings.Cut(s, marker.prefix); ok {
			if title, _, ok := strings.Cut(tail, "\" ("); ok {
				return demo{kind: marker.kind, subject: title}
			}
			if title, _, ok := strings.Cut(tail, "\""); ok {
				return demo{kind: marker.kind, subject: title}
			}
		}
	}
	if _, answer, ok := strings.Cut(s, "[Calin] The user answered: "); ok {
		return demo{kind: "answer", subject: strings.TrimSpace(answer)}
	}
	handoff := strings.HasPrefix(s, "You take over this session from another agent")
	if _, brief, ok := strings.Cut(s, "[Calin] Brief from the session that dispatched you"); ok {
		_, s, _ = strings.Cut(brief, "\n\n")
	}
	words, _ := directives(s)
	if len(words) == 0 {
		return demo{}
	}
	d := demo{kind: words[0], steps: slices.Contains(words, "steps")}
	if slices.Contains(words, "question") {
		d.extra = "question"
	} else if slices.Contains(words, "note") {
		d.extra = "note"
	}
	if slices.Contains(words, "orchestrate") {
		d.kind = "orchestrate"
	} else if d.kind == "note" || d.kind == "question" {
		d.kind = "child"
	}
	if d.kind == "limit" && handoff {
		return demo{}
	}
	if d.kind == "gh" {
		for word := range strings.FieldsSeq(s) {
			if path, ok := strings.CutPrefix(word, "https://github.com/"); ok {
				parts := strings.Split(path, "/")
				if len(parts) == 4 && (parts[2] == "pull" || parts[2] == "issues") {
					d.subject = word
					break
				}
			}
		}
		return d
	}
	for line := range strings.SplitSeq(s, "\n") {
		if _, subject := directives(line); subject != "" {
			d.subject = quote(subject)
			break
		}
	}
	return d
}

func (a *mockAgent) demo(d demo) {
	subject := d.subject
	switch d.kind {
	case "orchestrate", "child", "ask", "steps", "checklist":
		if a.endpoint == nil {
			a.say("Calin's tool endpoint is unavailable (" + a.endpointError + "), so this demo cannot run.")
			return
		}
	}
	switch d.kind {
	case "orchestrate":
		a.orchestrate(d)
	case "child":
		a.childDemo(d)
	case "ask":
		a.say("Before I go on, ", "I need a decision from you.")
		a.call("ask_user", "Ask the user", obj{"question": "Which way should I go for \"" + subject + "\"?", "options": []string{"The simple way", "The thorough way", "The careful way: read every module the change touches first, write the tests that describe what must stay true, then make the change in small steps"}})
	case "steps":
		a.steps(0)
		a.say("Planned \"", subject, "\" in three steps.")
		a.steps(1)
		a.steps(2)
		a.say("Implemented; the tests are next.")
	case "checklist":
		todos := []obj{{"id": "build", "kind": "agent", "text": "Build preview", "done": true}, {"id": "open", "kind": "manual", "text": "Open preview", "blocking": true}, {"id": "rows", "kind": "manual", "text": "Check exported rows", "blocking": true}}
		a.call("set_steps", "Verify export", obj{"steps": []obj{{"title": "Verify export", "state": "needs_user", "todos": todos}}})
		a.say("Please check the export in To do.")
	case "impact":
		a.say(fmt.Sprintf(impact, subject))
	case "limit":
		a.runOut()
	case "overload":
		if a.model != mockModel {
			a.say("The model resumed the work.")
			return
		}
		if a.Emit(Overloaded) && a.pause(a.delay) {
			a.Emit(Overloaded)
			a.pause(busyFor)
		}
	case "busy", "ponder", "background":
		a.longDemo(d.kind)
	case "gh":
		a.ghCreate(subject)
	case "report":
		a.say("Got the report from \"" + subject + "\".")
		if a.cut() {
			return
		}
		a.reported = append(a.reported, "\""+subject+"\"")
		n := a.dispatched
		if n == 0 {
			n = 2
		}
		if len(a.reported) == n {
			a.say("Summary: ", fmt.Sprintf("All %d parts are done: %s. Each child's change is in its own session.", n, strings.Join(a.reported, " and ")))
		}
	case "child_note":
		a.say("Noted the update from \"" + subject + "\".")
	case "question":
		a.say("Got the question from \"" + subject + "\". A real agent would answer it with send_message.")
	case "answer":
		a.say("You answered: ", subject, ". ", "I'll go on with that.")
	}
}

func (a *mockAgent) runOut() {
	a.say("Starting on it: ", "reading the code first.")
	if a.cut() {
		return
	}
	w := mockWindow(a.turns)
	w.Used = 1
	w.Refused = true
	if a.reset != nil {
		w.ResetsAt = new(time.Now().UnixMilli() + a.reset.Milliseconds())
	}
	a.ranOut = true
	if a.Emit(Limits{w}) && a.event(failed("You've hit your session limit.")) {
		a.Emit(LimitReached{Window: &w.Name, ResetsAt: w.ResetsAt})
	}
}

func (a *mockAgent) longDemo(kind string) {
	switch kind {
	case "busy":
		a.say("Starting the long command.")
		a.start(bash("sleep 600"))
	case "ponder":
		a.start(&proto.ContentText{})
		a.chunk("Thinking it over before touching anything…")
	case "background":
		a.say("Starting the command in the background.")
		tool := bash("sleep 5")
		tool.Input = raw(obj{"command": "sleep 5", "run_in_background": true})
		if !a.start(tool) {
			return
		}
		key := a.open.ID
		a.Emit(SubagentStart{Key: key, Role: CommandRole, Description: "sleep 5", ItemID: &key})
		a.chunk("Command running in background.\n")
		a.complete(proto.ItemStatusCompleted)
		if !a.cut() {
			a.background = key
			a.ends = time.After(5 * time.Second)
			a.usage()
		}
		return
	}
	if a.pause(busyFor) {
		a.complete(proto.ItemStatusCompleted)
		a.usage()
	}
}

func (a *mockAgent) ghCreate(url string) {
	if url == "" {
		a.say("Name a GitHub pull request or issue address after `demo: gh`.")
		return
	}
	if strings.Contains(url, "/pull/") {
		a.tool(bash(`gh pr create --draft --title "Created by the agent" --fill`), "", "\nCreating draft pull request into main\n\n", url+"\n")
	} else {
		a.tool(bash(`gh issue create --title "Created by the agent" --body "Found while working"`), "", url+"\n")
	}
	a.say("Created it.")
	a.usage()
}

func (a *mockAgent) steps(current int) {
	var steps []obj
	for i, title := range []string{"Plan", "Implement", "Test"} {
		state := "pending"
		if i < current {
			state = "done"
		} else if i == current {
			state = "running"
		}
		steps = append(steps, obj{"title": title, "state": state})
	}
	a.call("set_steps", "Steps of the task", obj{"steps": steps})
}

func (a *mockAgent) orchestrate(d demo) {
	if d.steps {
		a.steps(0)
		a.plan(1)
	}
	a.say("I'll split \"", d.subject, "\" in two ", "and hand each part to a child session.")
	parts := strings.Fields(d.subject)
	words := strings.TrimRightFunc(strings.Join(parts[:min(4, len(parts))], " "), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsNumber(r) && !unicode.Is(unicode.Other_Alphabetic, r)
	})
	if words == "" {
		words = "Demo"
	}
	dispatched := 0
	for _, part := range []string{"A", "B"} {
		title := words + ": part " + part
		word := "child"
		if part == "B" && d.extra != "" {
			word = d.extra
		}
		brief := fmt.Sprintf("Part %s of \"%s\": add a line to the notes file, then report back.\n\ndemo: %s", part, d.subject, word)
		args := obj{"title": title, "brief": brief}
		if part == "B" {
			args["model"] = "mock-2"
		}
		if a.call("dispatch", "Dispatch "+title, args) {
			dispatched++
		}
		if a.cut() {
			return
		}
	}
	a.dispatched = dispatched
	a.reported = nil
	msg := fmt.Sprintf("Both parts are under way: \"%s: part A\" and \"%s: part B\". Their reports will come back here.", words, words)
	a.call("send_message", "Note to the user", obj{"to": "user", "text": msg})
	if d.steps {
		a.steps(1)
	}
}

func (a *mockAgent) childDemo(d demo) {
	a.edit(d.subject)
	switch d.extra {
	case "note":
		a.call("send_message", "Note to the parent", obj{"to": "parent", "text": "Half way: the notes file has its new line. The report follows."})
	case "question":
		a.call("send_message", "Question to the parent", obj{"to": "parent", "text": "Should the new line go at the top of the notes file or the bottom?", "question": true})
	}
	a.call("report", "Report to the parent", obj{"summary": "Added a line to calin-mock-notes.md; nothing is committed. The brief was: " + d.subject})
}

const impact = "## Impact report\n\n(A sample report: Calin runs in dry run.) %s\n\n" +
	"**In one paragraph.** Users see a dark theme that follows their system setting. No public interface changes.\n\n" +
	"**What changed.** The style sheet gains a dark palette; the settings page gains a theme choice.\n\n" +
	"**Who is affected.** Every user of the web app; nobody who calls the API.\n\n" +
	"**Risks.** Low: a color without a dark value would show unreadable text.\n\n" +
	"**What to test.** Switch the system theme; open every page in both themes.\n\n" +
	"**Evidence.** `Cargo.lock` (+12 −9), inferred for the rest.\n\n" +
	"**Recommendation:** merge with conditions: both themes checked on a phone."
