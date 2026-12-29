package manager

import (
	"strings"
	"testing"

	"calin/internal/proto"
)

const begin = "<!-- calin:begin (Calin rewrites this block each time the session is shipped; write outside it) -->\n"
const end = "<!-- calin:end -->"
const linksHeading = "<!-- calin:related -->\n### Related pull requests\n\n"

func TestShipDescription(t *testing.T) {
	pairs := []relatedPull{{"web", "https://github.com/acme/web/pull/3"}, {"docs", "https://github.com/acme/docs/pull/9"}}
	equal(t, describe("", new("What it does.\n\nAnd why.\n"), "", pairs), begin+"What it does.\n\nAnd why.\n\n"+linksHeading+"- web: https://github.com/acme/web/pull/3\n- docs: https://github.com/acme/docs/pull/9\n"+end)
	equal(t, describe("", new("Body."), "", nil), begin+"Body.\n"+end)
	equal(t, describe("  \n", nil, "", []relatedPull{{"web", "u"}}), begin+linksHeading+"- web: u\n"+end)
	equal(t, describe("", nil, "", nil), begin+end)
}

func TestShipReplaceBlock(t *testing.T) {
	before, after := "Reviewer notes above.\r\n\r\n", "\n\n## Checklist\n- [x] done\n"
	first := before + describe("", new("First."), "", []relatedPull{{"web", "u1"}}) + after
	links := []relatedPull{{"web", "u2"}}
	second := describe(first, new("Second."), "", links)
	equal(t, second, before+begin+"Second.\n\n"+linksHeading+"- web: u2\n"+end+after)
	equal(t, describe(second, new("Second."), "", links), second)
	equal(t, describe(second, nil, "", nil), before+begin+"Second.\n"+end+after)
	equal(t, describe(second, new(""), "", nil), before+begin+end+after)
}

func TestShipHandwrittenDescription(t *testing.T) {
	equal(t, describe("Written on GitHub.\n", new("From Calin."), "", nil), begin+"From Calin.\n"+end+"\n\nWritten on GitHub.\n")
	equal(t, describe("<!-- calin:begin -->\nOld.\n<!-- calin:end -->\ntail", new("New."), "", nil), begin+"New.\n"+end+"\ntail")
	half := "<!-- calin:begin -->\nno end"
	equal(t, strings.HasSuffix(describe(half, new("x"), "", nil), half), true)
}

func TestShipBodyCannotEndBlock(t *testing.T) {
	text := describe("", new("sneaky <!-- calin:end --> tail"), "", nil)
	equal(t, text, begin+"sneaky <!-- calin end --> tail\n"+end)
	contains(t, describe(text, nil, "", []relatedPull{{"web", "u"}}), "tail\n\n<!-- calin:related -->")
}

func TestShipIssueLineNotRepeated(t *testing.T) {
	links := []relatedPull{{"web", "u2"}}
	first := describe("", new("Body."), "Closes #12", links)
	equal(t, first, begin+"Body.\n\n<!-- calin:issue -->\nCloses #12\n\n"+linksHeading+"- web: u2\n"+end)
	equal(t, describe(first, nil, "Closes #12", links), first)
	equal(t, describe("", nil, "Issue: https://x/issues/1", nil), begin+"<!-- calin:issue -->\nIssue: https://x/issues/1\n"+end)
	equal(t, describe(first, nil, "", links), begin+"Body.\n\n"+linksHeading+"- web: u2\n"+end)
}

func TestShipClosesOnlyInIssuesRepo(t *testing.T) {
	issue := &proto.IssueRef{RepoID: "api", Number: 12, URL: "https://github.com/acme/api/issues/12"}
	equal(t, issueLine(issue, "api"), "Closes #12")
	equal(t, issueLine(issue, "web"), "Issue: https://github.com/acme/api/issues/12")
	equal(t, issueLine(nil, "api"), "")
}

func TestShipSameDescription(t *testing.T) {
	equal(t, sameDescription("a\r\nb\r\n", "a\nb"), true)
	equal(t, sameDescription("  a\n", "a"), true)
	equal(t, sameDescription("a\nb", "a\nc"), false)
}

func TestShipCommitMessage(t *testing.T) {
	equal(t, commitMessage("Add the thing", "01ABC"), "Add the thing\n\nCalin-Session: 01ABC\n")
}

func TestShipPullIgnoresObservationTime(t *testing.T) {
	first := proto.PullRequest{SessionRepoID: "r", Number: 1, URL: "u", Title: "t", State: proto.PullRequestStateOpen, Checks: proto.CheckStatePending, Review: proto.ReviewStateNone, UpdatedAt: 1}
	later := first
	later.UpdatedAt = 2
	equal(t, samePullRequest(first, later), true)
	later.Checks = proto.CheckStatePassing
	equal(t, samePullRequest(first, later), false)
}
