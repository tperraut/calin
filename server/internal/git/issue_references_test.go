package git

import (
	"fmt"
	"strings"
	"testing"

	"calin/internal/proto"
)

const ownRepository = "pony-lab/pony-chaser-app"

func named(repository string, number uint32) proto.IssueReference {
	return proto.IssueReference{Repository: repository, Number: number}
}

func own(number uint32) proto.IssueReference { return named(ownRepository, number) }

// refers checks what a pull request of ownRepository without closing references refers to.
func refers(t *testing.T, number uint32, title, body string, want ...proto.IssueReference) {
	t.Helper()
	equal(t, IssueReferences(ownRepository, number, nil, title, body), want, title, body)
}

func TestClosingWordInTheBodyAndANumberInTheTitleNameTheIssueOnce(t *testing.T) {
	refers(t, 174, "fix(ops): logout button size and repair card wording #173", "Closes #173\n\nMore text.", own(173))
}

func TestNumberInTheTitleCountsWithoutAKeyword(t *testing.T) {
	refers(t, 10696, "feat(hint): show a hint #9977", "", own(9977))
}

func TestReferenceToAnotherRepositoryKeepsItsRepository(t *testing.T) {
	refers(t, 129, "fix(data): drop the stale rows pony-lab/pony-core#9737", "", named("pony-lab/pony-core", 9737))
}

func TestEveryClosingWordInAnyCaseWithAnOptionalColonCounts(t *testing.T) {
	for _, word := range []string{
		"close", "closes", "closed", "fix", "fixes", "fixed", "resolve", "resolves", "resolved",
		"CLOSES", "Fixes", "rEsOlVeD",
	} {
		refers(t, 1, "t", word+" #5", own(5))
		refers(t, 1, "t", word+": #5", own(5))
	}
}

func TestSeveralReferencesAfterOneWordCountWhenCommasSeparateThem(t *testing.T) {
	refers(t, 1, "t", "Closes #2, #3,owner/repo#4, https://github.com/o/r/issues/5.",
		own(2), own(3), named("owner/repo", 4), named("o/r", 5))
}

func TestIssueLinkAfterAClosingWordCountsAndABareOneDoesNot(t *testing.T) {
	refers(t, 1, "t", "Fixes https://github.com/pony-lab/pony-core/issues/9737#issuecomment-1",
		named("pony-lab/pony-core", 9737))
	refers(t, 1, "t", "See https://github.com/o/r/issues/5")
	refers(t, 1, "t", "Closes https://github.com/o/r/pull/5")
}

func TestNumberInTheBodyWithoutAClosingWordDoesNotCount(t *testing.T) {
	refers(t, 1, "t", "Related to #5 and see #6")
}

func TestSecondNumberAfterSomethingElseThanACommaDoesNotCount(t *testing.T) {
	refers(t, 1, "t", "Closes #2 and #3", own(2))
}

func TestWordThatOnlyContainsAClosingWordDoesNotCount(t *testing.T) {
	refers(t, 1, "t", "prefix #2, closer #3, fixture #4, unfixed #5")
}

func TestMarkdownCodeSpansAreNotSpecial(t *testing.T) {
	refers(t, 1, "Fix `#7`", "Closes `#8`", own(7))
}

func TestNumberInsideAWordOrALinkFragmentDoesNotCount(t *testing.T) {
	refers(t, 1, "abc#12 and x/y/z#13 and a_b#14", "Closes abc#15")
	refers(t, 1, "see https://example.com/page#12 and /docs#13", "")
	refers(t, 1, "https://github.com/o/r#12", "")
	refers(t, 1, "&#39; entity", "")
}

func TestColourOrANumberFollowedByLettersDoesNotCount(t *testing.T) {
	refers(t, 1, "make it #fff and #a1b2c3", "Closes #fff")
	refers(t, 1, "#12abc and #0 and #1234567890", "")
}

func TestReferenceNextToPunctuationCounts(t *testing.T) {
	refers(t, 1, "(#5) [#6]: #7.", "", own(5), own(6), own(7))
}

func TestThePullRequestNeverRefersToItselfButMayToThatNumberElsewhere(t *testing.T) {
	refers(t, 174, "t #174 other-org/other#174 PONY-LAB/PONY-CHASER-APP#174", "", named("other-org/other", 174))
}

func TestGitHubReferencesTheBodyAndTheTitleAreMergedEachOnce(t *testing.T) {
	closing := []proto.IssueReference{named("Pony-Lab/Pony-Chaser-App", 173), named("pony-lab/pony-core", 9)}
	equal(t, IssueReferences(ownRepository, 174, closing, "t #173 #8", "Fixes #8, #7"),
		append(closing, own(8), own(7)))
}

func TestWithoutAKnownRepositoryOnlyNamedReferencesCount(t *testing.T) {
	equal(t, IssueReferences("", 1, nil, "t #5 o/r#6", "Closes #7"), []proto.IssueReference{named("o/r", 6)})
}

func TestTheReferencesKeptAreCapped(t *testing.T) {
	var all []string
	for n := range 50 {
		all = append(all, fmt.Sprintf("#%d", n+1))
	}
	found := IssueReferences(ownRepository, 99, nil, "t", "Closes "+strings.Join(all, ", "))
	equal(t, len(found), maxReferences)
	equal(t, found[0], own(1))
}

func TestTextWithOtherScriptsAndOddBytesIsReadWithoutPanicking(t *testing.T) {
	refers(t, 1, "é #5 日本 #6é", "Closes é #7", own(5))
	refers(t, 1, "", "")
	refers(t, 1, "\xe6 #5", "\xffcloses #7, ", own(7), own(5))
}
