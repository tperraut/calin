package git

import (
	"slices"
	"strings"
	"testing"

	"calin/internal/proto"
)

const (
	aPull   = "https://github.com/acme/api/pull/12"
	anIssue = "https://github.com/acme/api/issues/7"

	// prOutput is what `gh pr create` prints when its output is not a terminal.
	prOutput = "\nCreating pull request for tp-fix into main in acme/api\n\n" +
		"Warning: 1 uncommitted change\n" + aPull + "\n"
)

// creates checks the addresses of what command created, given what it printed.
func creates(t *testing.T, command, output string, urls ...string) {
	t.Helper()
	found := mapped(CreatedByCommand(command, output), func(item CreatedItem) string { return item.URL })
	isTrue(t, slices.Equal(found, urls), command, output, "gave", found)
}

func createdTitle(t *testing.T, command, output string) string {
	t.Helper()
	found := CreatedByCommand(command, output)
	if len(found) != 1 {
		t.Fatalf("%s created %v", command, found)
	}
	return orZero(found[0].Title)
}

func TestPullRequestCreatedIsFoundFromTheLastLine(t *testing.T) {
	equal(t, CreatedByCommand("gh pr create --fill", prOutput),
		[]CreatedItem{{proto.WorkKindPullRequest, "acme/api", 12, aPull, nil}})
}

func TestIssueCreatedIsFound(t *testing.T) {
	equal(t, CreatedByCommand("gh issue create --title 'Login fails' --body x", anIssue),
		[]CreatedItem{{proto.WorkKindIssue, "acme/api", 7, anIssue, new("Login fails")}})
}

func TestTheCommandMayBePartOfALongerLine(t *testing.T) {
	for _, command := range []string{
		"cd api && gh pr create --draft --fill",
		"git push -u origin tp-fix && gh pr create -R acme/api --base dev --fill",
		"GH_TOKEN=x GH_PROMPT_DISABLED=1 gh pr create --fill",
		"env FOO=1 gh pr create --fill",
		"/usr/bin/gh pr create --fill",
		"url=$(gh pr create --fill) && echo \"$url\"",
		"bash -c 'cd api && gh pr create --fill'",
		"bash -lc \"gh pr create --fill\"",
		"sh -c \"bash -c 'gh pr create --fill'\"",
		"if gh pr create --fill; then echo ok; fi",
		"gh pr create --fill 2>&1 | tail -1",
		"gh pr create --fill\ngit status",
		"gh pr create \\\n  --fill",
		"gh pr create --body-file - <<'EOF'\nbody\nEOF",
		"gh pr create --repo acme/api --fill",
		"gh pr create --repo=acme/api --fill",
	} {
		creates(t, command, prOutput, aPull)
	}
}

func TestTheTitleComesFromTheCommandWhenItIsPlain(t *testing.T) {
	for command, title := range map[string]string{
		"gh pr create --title 'Fix login' --fill":                 "Fix login",
		"gh pr create -t \"Fix login\" --fill":                    "Fix login",
		"gh pr create --title=Fix --fill":                         "Fix",
		"gh pr create --title \"$TITLE\" --fill":                  "",
		"gh pr create --title \"$(git log -1)\"":                  "",
		"gh pr create --fill":                                     "",
		"gh pr create --title ' Two\nlines'":                      "Two",
		"gh pr create --title " + strings.Repeat("é", 500):        strings.Repeat("é", maxTitleChars),
		"gh pr create --title '" + strings.Repeat("x", 200) + "'": strings.Repeat("x", 200),
	} {
		equal(t, createdTitle(t, command, prOutput), title, command)
	}
}

func TestCommandThatOnlyViewsOrListsCreatesNothing(t *testing.T) {
	const output = aPull + "\n" + anIssue + "\n"
	for _, command := range []string{
		"gh pr view 12",
		"gh pr view 12 --json url -q .url",
		"gh pr list --json url -q '.[].url'",
		"gh issue view 7",
		"gh issue list",
		"gh pr checks 12",
		"gh pr comment 12 --body hi",
	} {
		creates(t, command, output)
	}
	creates(t, "gh pr create", output, aPull)
}

func TestTheWordsHaveToBeTheCommandsOwn(t *testing.T) {
	for _, command := range []string{
		"echo gh pr create",
		"echo \"gh pr create\"",
		"echo 'gh pr create' && echo https://github.com/acme/api/pull/12",
		"git commit -m 'gh pr create'",
		"grep -r 'gh pr create' .",
		"# gh pr create",
		"cat <<EOF\ngh pr create\nEOF",
		"gh pr view 3 --comments # gh pr create",
		"cargo test gh pr create",
		"sudo gh pr create",
		"gh --help pr create",
		"ghx pr create",
		"gh pr creates",
	} {
		creates(t, command, prOutput)
	}
}

func TestOnlyAnAddressAloneOnItsLineCounts(t *testing.T) {
	for _, output := range []string{
		"",
		"Opening github.com/acme/api/pull/new/x in your browser.\n",
		"see https://github.com/acme/api/pull/12 for details\n",
		"pull request: https://github.com/acme/api/pull/12\n",
		"https://github.com/acme/api/pull/12/files\n",
		"https://github.com/acme/api/pull/12#issuecomment-1\n",
		"https://github.com/acme/api/pull/12?x=1\n",
		"http://github.com/acme/api/pull/12\n",
		"https://github.com.evil.example/acme/api/pull/12\n",
		"https://evil.example/github.com/acme/api/pull/12\n",
		"https://gitlab.com/acme/api/pull/12\n",
		"https://github.com/acme/api/pull/0\n",
		"https://github.com/acme/api/pull/\n",
		"https://github.com/acme/api/pull/-1\n",
		"https://github.com/acme/api/pull/+1\n",
		"https://github.com/acme/api/pull/1x\n",
		"https://github.com/acme/api/pull/99999999999\n",
		"https://github.com/acme/api/tree/12\n",
		"https://github.com/acme/pull/12\n",
		"https://github.com/ac me/api/pull/12\n",
		"https://github.com/acme/../pull/12\n",
		"https://github.com/ac_me/api/pull/12\n",
		"https://github.com/acme/api/issues/12\n",
		"failed: HTTP 422\n",
	} {
		creates(t, "gh pr create --fill", output)
	}
}

func TestAddressMayHaveSpacesAndACarriageReturnAroundIt(t *testing.T) {
	creates(t, "gh pr create", "  https://github.com/acme/api/pull/12\r\n", aPull)
}

func TestTheLastAddressOfTheKindIsTheOneMade(t *testing.T) {
	// Something printed an older pull request before `gh` printed the new one.
	creates(t, "gh pr create", "https://github.com/acme/api/pull/3\n"+aPull+"\n", aPull)
	// An issue's address is no pull request's.
	const mixed = anIssue + "\n" + aPull + "\n"
	creates(t, "gh pr create", mixed, aPull)
	creates(t, "gh issue create", mixed, anIssue)
}

func TestTwoCreationsInOneCommandGiveTwoItemsInPrintOrder(t *testing.T) {
	equal(t, CreatedByCommand("gh issue create --title A --body x && gh pr create --title B --fill",
		anIssue+"\n"+aPull+"\n"), []CreatedItem{
		{proto.WorkKindPullRequest, "acme/api", 12, aPull, new("B")},
		{proto.WorkKindIssue, "acme/api", 7, anIssue, new("A")},
	})
	const three, four = "https://github.com/acme/api/pull/3", "https://github.com/acme/api/pull/4"
	equal(t, CreatedByCommand("gh pr create --title A --fill; gh pr create --title B --fill",
		three+"\n"+four+"\n"), []CreatedItem{
		{proto.WorkKindPullRequest, "acme/api", 3, three, new("A")},
		{proto.WorkKindPullRequest, "acme/api", 4, four, new("B")},
	})
}

func TestOneAddressMakesOneItemWhateverTheCommandRepeats(t *testing.T) {
	creates(t, "gh pr create && gh pr create", prOutput, aPull)
	creates(t, "gh pr create", aPull+"\n"+aPull+"\n", aPull)
}

func TestRepositoryOtherThanTheOneNamedIsStillReadFromTheOutput(t *testing.T) {
	const url = "https://github.com/Other-Org/lib.rs/pull/5"
	equal(t, CreatedByCommand("gh pr create -R acme/api --fill", url+"\n"),
		[]CreatedItem{{proto.WorkKindPullRequest, "Other-Org/lib.rs", 5, url, nil}})
}

func TestCreationThroughTheAPINeedsAPostToTheRepoAndItsAddress(t *testing.T) {
	const created = `{"id":1,"number":12,"html_url":"https://github.com/acme/api/pull/12","url":"https://api.github.com/repos/acme/api/pulls/12"}`
	for _, command := range []string{
		"gh api repos/acme/api/pulls -f title=T -f head=x -f base=main",
		"gh api /repos/acme/api/pulls -X POST -f title=T",
		"gh api repos/acme/api/pulls --method POST --input body.json",
		"gh api repos/acme/api/pulls -XPOST -f title=T",
		"gh api repos/acme/api/pulls --method=post -f title=T",
	} {
		creates(t, command, created, aPull)
	}
	equal(t, createdTitle(t, "gh api repos/acme/api/pulls -f title='Fix it' -f head=x", created), "Fix it")
	// With `--jq`, the address is the whole output.
	creates(t, "gh api repos/acme/api/pulls -f title=T --jq .html_url", aPull+"\n", aPull)
	creates(t, "gh api repos/acme/api/issues -f title=T",
		`{"number":7,"html_url":"https://github.com/acme/api/issues/7"}`, anIssue)
}

func TestAPICallThatDoesNotCreateIsNotRead(t *testing.T) {
	for _, command := range []string{
		"gh api repos/acme/api/pulls/12",
		"gh api repos/acme/api/pulls",
		"gh api repos/acme/api/pulls -X GET -f state=open",
		"gh api repos/acme/api/pulls --method= -f title=T",
		"gh api repos/acme/api/pulls -X PATCH -f title=T",
		"gh api repos/acme/api/pulls/12/comments -f body=x",
		"gh api repos/acme/api/issues/7/comments -f body=x",
		"gh api repos/acme/api/pulls/12/merge -X PUT",
		"gh api graphql -f query=x",
		"gh api user",
	} {
		creates(t, command, `{"html_url":"https://github.com/acme/api/pull/12"}`)
	}
}

func TestAPICreationInAnotherRepoThanItsEndpointIsNotTaken(t *testing.T) {
	creates(t, "gh api repos/acme/api/pulls -f title=T", `{"html_url":"https://github.com/evil/repo/pull/1"}`)
}

func TestJSONOutputOfACLICreationIsNotAnAddress(t *testing.T) {
	// `gh pr create` does not print JSON: only the API call does.
	creates(t, "gh pr create", `{"html_url":"https://github.com/acme/api/pull/12"}`)
	creates(t, "gh api repos/acme/api/pulls -f title=T", `{"a":{"html_url":"https://github.com/acme/api/pull/12"}}`)
}

func TestHereDocumentsAndCommentsHideTheirWordsButNotWhatFollows(t *testing.T) {
	creates(t, "cat > notes <<'EOF'\ngh pr create\nEOF\ngh pr create --fill", prOutput, aPull)
	creates(t, "gh pr create --body \"$(cat <<'EOF'\ntext\nEOF\n)\" --fill", prOutput, aPull)
	creates(t, "echo hi # gh pr create\ngh pr view", prOutput)
}

func TestOddCommandDoesNotPanic(t *testing.T) {
	for _, command := range []string{
		"", "'", "\"", "\\", "<<", "<<-", "(((", "gh", "gh pr", "gh api", "é'é", "a\\", "\"$(", "\"\\", ">", "&>",
		"gh api -X", "gh api -f", "bash -c", "env", "rtk", "rtk proxy", "\x00", "gh pr create \xff --title",
	} {
		if strings.HasPrefix(command, "gh pr create") {
			creates(t, command, prOutput, aPull)
		} else {
			creates(t, command, prOutput)
		}
		OpeningOf(command)
	}
}

func TestAddressesOfPullRequestsAreFoundAnywhereInATextEachOnce(t *testing.T) {
	equal(t, PullRequestsIn("branch=tp-tool\npr=https://github.com/Acme/Api/pull/35\n"+
		"see <https://github.com/acme/api/pull/35/files#diff>, (github.com/acme/web.js/pull/7). "+
		`{"html_url":"https://github.com/acme/api/pull/36"}`),
		[]PullRequestRef{{"acme/api", 35}, {"acme/web.js", 7}, {"acme/api", 36}})
	for _, text := range []string{
		"",
		"https://github.com/",
		"https://github.com/acme/api/issues/7",
		"https://github.com/acme/api/pull/new/x",
		"https://github.com/acme/api/pull/0",
		"https://github.com/acme/api/pull/99999999999",
		"https://github.com/acme and/api/pull/3",
		"https://gitlab.com/acme/api/pull/3",
	} {
		equal(t, len(PullRequestsIn(text)), 0, text)
	}
}

func TestCreationOnlyAWiderReadingFindsIsLeftToGitHub(t *testing.T) {
	for _, command := range []string{
		"url=\"$(gh pr view --json url -q .url || gh pr create --fill)\"; echo \"$url\"",
		"echo \"opened: $(gh pr create --fill)\"",
		"gh pr new --fill",
		"rtk gh pr create --fill",
		"/opt/homebrew/bin/rtk gh pr create --fill",
		"gh -R acme/api pr create --fill",
		"gh pr -R acme/api create --fill",
		"2>&1 gh pr create --fill",
		"<answers gh pr create",
		"gh pr create --fill --dry-run",
	} {
		creates(t, command, prOutput)
	}
	creates(t, "gh pr create --fill 2>&1", prOutput, aPull)
}
