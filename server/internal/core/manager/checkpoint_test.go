package manager

import (
	"fmt"
	"strings"
	"testing"

	"calin/internal/proto"
)

func byTheLead(id string, body proto.EventBody) *proto.Event {
	return &proto.Event{ID: id, SessionID: "root", Seq: 1, AgentID: new("lead"), Body: body}
}

func reviewerSays(said string) proto.EventBody {
	return &proto.EventMessageReceived{Message: proto.AgentMessage{
		ID: "message", Kind: proto.MessageKindReport, FromSessionID: "child", FromAgentID: new("reviewer"),
		ToSessionID: "root", ToAgentID: new("lead"), Body: said,
	}}
}

// historyOf is the history of a task whose user said only that.
func historyOf(objective string) *history {
	told := newHistory()
	told.apply(byTheLead("goal", &proto.EventUserMessage{Text: objective}), "lead")
	return told
}

func (h *history) edited(path string) {
	h.apply(byTheLead("edit", &proto.EventFileChanged{SessionRepoID: new("api"), Path: path, Op: proto.FileOpEdit}), "lead")
}

func (h *history) ran(id, script string, status proto.ItemStatus) {
	h.completed(id, ranItem(script, status))
}

func ranItem(script string, status proto.ItemStatus) *proto.Item {
	return &proto.Item{ID: "tool", Status: status, Content: &proto.ContentTool{
		Name:      "Bash",
		ToolKind:  proto.ToolKindExecute,
		Title:     script,
		Input:     fmt.Appendf(nil, `{"command":%q,"key":"sk-private"}`, script),
		Output:    new(strings.Repeat("secret dump", 10_000)),
		Locations: []string{},
	}}
}

func (h *history) concluded(said string) {
	h.completed("result", &proto.Item{ID: "final", Status: proto.ItemStatusCompleted, Content: &proto.ContentText{Text: said}})
}

func (h *history) mustTell(t *testing.T) string {
	t.Helper()
	told, reason := h.checkpoint()
	if reason != nil {
		t.Fatalf("no checkpoint: %s", *reason)
	}
	equal(t, len(told) <= checkpointLimit, true)
	return told
}

func (h *history) wantRefused(t *testing.T, wanted proto.IdleResumeReason) {
	t.Helper()
	told, reason := h.checkpoint()
	equal(t, told, "")
	equal(t, reason, &wanted)
}

func TestAFailedSessionCannotHandOffEarlierProgressAsItsResult(t *testing.T) {
	told := historyOf("Fix pagination")
	told.concluded("Checking page two")
	told.apply(byTheLead("failure", &proto.EventSessionStatus{Status: proto.SessionStatusFailed}), "lead")
	told.wantRefused(t, proto.IdleResumeReasonMissingResult)
}

func TestLargeReportsAndRepeatedEditsLeaveRoomForTheTaskAndFailedChecks(t *testing.T) {
	told := historyOf("Fix pagination without new dependencies")
	told.apply(byTheLead("choice", &proto.EventQuestionAnswered{
		QuestionID: "question", Answer: "Keep cursor order", By: proto.DecisionSourceUser,
	}), "lead")
	for i := range 50 {
		told.apply(byTheLead(fmt.Sprintf("old-%d", i), reviewerSays(strings.Repeat("Reviewed the parser. ", 100))), "lead")
		told.edited(fmt.Sprintf("src/old%d.rs", i))
	}
	for range 200 {
		told.edited("src/parser.rs")
	}
	told.apply(byTheLead("huge", reviewerSays(strings.Repeat("Ran many checks. ", 2000))), "lead")
	told.apply(byTheLead("private", reviewerSays("password=unsafe")), "lead")
	told.apply(byTheLead("short", reviewerSays("Reviewed offsets")), "lead")
	told.ran("check-0", "cargo test", proto.ItemStatusFailed)
	for i := 1; i < 20; i++ {
		told.ran(fmt.Sprintf("search-%d", i), "rg unused", proto.ItemStatusFailed)
		told.ran(fmt.Sprintf("check-%d", i), "git status", proto.ItemStatusCompleted)
	}
	told.concluded("Updated parser, still debugging Unicode")
	checkpoint := told.mustTell(t)
	wantParts(t, checkpoint,
		"Fix pagination without new dependencies",
		"Keep cursor order",
		"still debugging Unicode",
		"Command check-0 Failed (includes cargo test)",
		"huge",
		"private",
		"Reviewed offsets",
	)
	equal(t, strings.Count(checkpoint, "src/parser.rs"), 1)
	equal(t, strings.Count(checkpoint, "Team short"), 1)
	wantNoParts(t, checkpoint, "old-0", "src/old0.rs", "unsafe", "Ran many checks")
}

func TestWrappedChecksKeepTheirLatestResultAndNeverCopyArguments(t *testing.T) {
	told := historyOf("Review the parser")
	told.ran("earlier", "make check", proto.ItemStatusFailed)
	told.ran("gate", "/bin/zsh -lc 'cd /private/path && make check TARGET=private'", proto.ItemStatusCompleted)
	told.ran("lint", "env CI=1 rtk cargo clippy --private", proto.ItemStatusFailed)
	told.ran("unit", "RUST_TEST_THREADS=12 rtk proxy cargo test --private", proto.ItemStatusCompleted)
	told.ran("python", "rtk test pytest private", proto.ItemStatusCompleted)
	told.ran("echo", "echo 'make check'", proto.ItemStatusFailed)
	told.ran("grep", "grep -n 'cargo test' private", proto.ItemStatusFailed)
	for i := range 20 {
		told.ran(fmt.Sprintf("read-%d", i), "git status", proto.ItemStatusCompleted)
	}
	told.concluded("Finished the checks")
	checkpoint := told.mustTell(t)
	wantParts(t, checkpoint,
		"Command gate Completed (includes make check)",
		"Command lint Failed (includes cargo clippy)",
		"Command unit Completed (includes cargo test)",
		"Command python Completed (includes pytest)",
		"Command echo Failed",
		"Command grep Failed",
	)
	wantNoParts(t, checkpoint, "earlier", "private", "secret", "TARGET", "RUST_TEST_THREADS")
}

func TestSubsequentShellSyntaxCannotLeaveAStaleCheckResult(t *testing.T) {
	for _, script := range []string{
		"make check 2>&1",
		"make check 2>&1 | tail -40",
		"make check && echo ok",
		"make check; echo $?",
		"cargo test && make check && pytest",
		"/opt/homebrew/bin/rtk proxy make check",
		"2>&1 rtk make check",
	} {
		known := newHistory().references
		known.command("old", "make check", proto.ItemStatusCompleted)
		known.command("new", script, proto.ItemStatusFailed)
		wantParts(t, known.checks["make check"], "new Failed")
	}
}

func TestOversizedFinalResultHasASizeReason(t *testing.T) {
	told := historyOf("Fix pagination")
	told.concluded(strings.Repeat("🍎", 2200))
	told.wantRefused(t, proto.IdleResumeReasonTooLarge)
}

func TestTaskNamesAreSafeButKeyPrefixesAtWordBoundariesAreNot(t *testing.T) {
	told := historyOf("Review task-123")
	told.concluded("Finished task-123")
	wantParts(t, told.mustTell(t), "Finished task-123")
	for _, objective := range []string{"Use sk-private", "key=sk-private", "key: 'SK-private'"} {
		told := historyOf(objective)
		told.concluded("Done")
		told.wantRefused(t, proto.IdleResumeReasonUnsafeText)
	}
}

func TestLaterWorkInvalidatesProgressEvenIfTheItemNeverCompleted(t *testing.T) {
	thought := proto.Item{ID: "failed", Status: proto.ItemStatusFailed, Content: &proto.ContentReasoning{Text: "private"}}
	for _, later := range []proto.EventBody{
		&proto.EventItemStarted{Item: *ranItem("make check", proto.ItemStatusRunning)},
		&proto.EventItemCompleted{Item: thought},
	} {
		told := historyOf("Review the parser")
		told.concluded("Starting checks")
		told.apply(byTheLead("later", later), "lead")
		told.wantRefused(t, proto.IdleResumeReasonMissingResult)
	}
}

func TestReferencesFitAroundRequiredTextWithoutCuttingUTF8(t *testing.T) {
	told := historyOf("Preserve Unicode")
	told.apply(byTheLead("latest", reviewerSays(strings.Repeat("More evidence. ", 30))), "lead")
	for i := range 16 {
		told.edited(fmt.Sprintf("src/changed%d.rs", i))
	}
	latest := strings.Repeat("🍎", 1900)
	told.concluded(latest)
	checkpoint := told.mustTell(t)
	wantParts(t, checkpoint, latest, "Team latest", "src/changed15.rs")
	wantNoParts(t, checkpoint, "More evidence")
}

func TestGitHubLinksKeepOnlyWorkIdentifiers(t *testing.T) {
	told := historyOf("Review [this](https://github.com/acme/api/pull/42?token=hidden#top) carefully.")
	told.concluded("Fixed https://github.com/acme/web/issues/7#comment.")
	checkpoint := told.mustTell(t)
	wantParts(t, checkpoint, "acme/api#42", "acme/web#7", "carefully")
	wantNoParts(t, checkpoint, "://", "hidden", "#comment", "token=")
}

func TestEssentialContextMustBeCompleteSafeAndCurrent(t *testing.T) {
	for objective, reason := range map[string]proto.IdleResumeReason{
		"": proto.IdleResumeReasonIncompleteHistory,
		"https://user:pass@github.com/acme/api/pull/1":       proto.IdleResumeReasonUnsafeText,
		"https://github.com.evil/acme/api/issues/1":          proto.IdleResumeReasonUnsafeText,
		"https://github.com/acme/api/pull/1 password=unsafe": proto.IdleResumeReasonUnsafeText,
	} {
		told := historyOf(objective)
		told.concluded("Done")
		told.wantRefused(t, reason)
	}
	for said, reason := range map[string]proto.IdleResumeReason{
		"":               proto.IdleResumeReasonIncompleteHistory,
		"API_KEY=unsafe": proto.IdleResumeReasonUnsafeText,
	} {
		told := historyOf("Fix pagination")
		told.concluded(said)
		told.wantRefused(t, reason)
	}
	told := historyOf("Fix pagination")
	told.concluded("Done")
	told.apply(byTheLead("late", reviewerSays("New blocker")), "lead")
	told.wantRefused(t, proto.IdleResumeReasonMissingResult)
	told = historyOf("Fix pagination")
	told.concluded("Done")
	told.ran("late", "make check", proto.ItemStatusFailed)
	told.wantRefused(t, proto.IdleResumeReasonMissingResult)
}

func TestCommandsReportTheCheckAndItsStatusWithoutArgumentsOrOutput(t *testing.T) {
	told := historyOf("Check the parser")
	told.ran("event-id", "cargo test --private-key", proto.ItemStatusFailed)
	told.concluded("Checked")
	checkpoint := told.mustTell(t)
	wantParts(t, checkpoint, "cargo test", "Failed", "event-id")
	wantNoParts(t, checkpoint, "private", "secret")
}

func TestUnsafeOrOversizedHistoryCannotBeACheckpoint(t *testing.T) {
	for said, reason := range map[string]proto.IdleResumeReason{
		"password=abc":                  proto.IdleResumeReasonUnsafeText,
		"sk-example":                    proto.IdleResumeReasonUnsafeText,
		"https://user:pass@example.org": proto.IdleResumeReasonUnsafeText,
		"API_KEY=x":                     proto.IdleResumeReasonUnsafeText,
		strings.Repeat("🍎", 2200):       proto.IdleResumeReasonTooLarge,
	} {
		told := newHistory()
		told.objective, told.summary = true, &finding{"result", "done"}
		told.add("User", "input", said)
		told.wantRefused(t, reason)
	}
}
