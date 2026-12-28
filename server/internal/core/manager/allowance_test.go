package manager

import (
	"testing"

	"calin/internal/proto"
)

func pairOf(runner, model string) proto.RunnerModel {
	if model == "" {
		return proto.RunnerModel{Runner: runner}
	}
	return proto.RunnerModel{Runner: runner, Model: &model}
}

func TestTheFirstPairThatCanTakeOverDoes(t *testing.T) {
	order := []proto.RunnerModel{
		pairOf("claude", "sonnet"),
		pairOf("gemini", ""),
		pairOf("codex", "gpt-6"),
		pairOf("opencode", ""),
		pairOf("codex", "gpt-6-mini"),
	}
	catalog := []proto.RunnerInfo{{ID: "codex", SignedIn: new(true)}, {ID: "opencode", SignedIn: new(false)}}
	installed := func(runner string) bool { return runner != "gemini" }
	always := func(string) bool { return true }
	never := func(string) bool { return false }
	none := (*proto.RunnerModel)(nil)
	// The spent runner, whatever the model; one not installed.
	equal(t, firstUsable(order, "claude", catalog, installed, never), new(pairOf("codex", "gpt-6")))
	// A refusing runner is skipped with all its models; a signed-out one too.
	equal(t, firstUsable(order, "claude", catalog, installed, func(runner string) bool { return runner == "codex" }), none)
	// A runner the catalog does not list (dry run) is not known to be signed out.
	equal(t, firstUsable([]proto.RunnerModel{pairOf("codex", "")}, "mock", nil, always, never), new(pairOf("codex", "")))
	equal(t, firstUsable(nil, "mock", nil, always, never), none)
}

func TestWindowsAreNamedAsAPersonWould(t *testing.T) {
	equal(t, windowWords(new("five_hour")), "5-hour limit")
	equal(t, windowWords(new("seven_day")), "weekly limit")
	equal(t, windowWords(new("seven_day_opus")), "weekly limit")
	equal(t, windowWords(new("60_minutes")), "60 minutes limit")
	equal(t, windowWords(nil), "usage limit")
}
