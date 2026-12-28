package manager

import (
	"strings"
	"testing"
)

func TestAHandoffSaysTheTaskWhereTheWorkIsAndWhatToDo(t *testing.T) {
	text := handoff("Fix the login", "claude · opus", new("Done, tests pass."), "Review it.")
	equal(t, strings.HasPrefix(text, "You take over this session from another agent (claude · opus)."), true)
	wantParts(t, text, "The session's task:\n\nFix the login", "Its last message:\n\nDone, tests pass.")
	equal(t, strings.HasSuffix(text, "Now:\n\nReview it."), true)
	wantNoParts(t, handoff("t", "mock", nil, "go"), "last message")

	named := &leadMove{model: new("gpt-6-luna"), why: "workflow step `review`"}
	equal(t, named.line("codex"), "Handed over to `codex` · `gpt-6-luna`: workflow step `review`.")
	equal(t, (&leadMove{why: "x"}).line("mock"), "Handed over to `mock`: x.")
}
