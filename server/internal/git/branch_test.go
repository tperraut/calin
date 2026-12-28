package git

import (
	"strings"
	"testing"
)

const testID = "01KB2M5S7Q9ZC4X8HVTPA3DWEN"

func TestFolderNameHoldsTheWholeIDSoTwoSessionsNeverShareOne(t *testing.T) {
	equal(t, SessionFolderName("Fix the login bug", testID), "fix-the-login-bug-01kb2m5s7q9zc4x8hvtpa3dwen")
	// Same title, same last six characters: same branch name, two folders.
	other := strings.Replace(testID, "01KB", "01KC", 1)
	equal(t, SessionBranchName("x", testID), SessionBranchName("x", other))
	isTrue(t, SessionFolderName("x", testID) != SessionFolderName("x", other))
	isTrue(t, strings.HasSuffix(SessionFolderName("x", testID), SessionFolderSuffix(testID)))
}

func TestSlugs(t *testing.T) {
	for title, want := range map[string]string{
		"Fix the login bug":     "calin/fix-the-login-bug-a3dwen",
		"  Fix -- the   bug!! ": "calin/fix-the-bug-a3dwen",
		"":                      "calin/session-a3dwen",
		"?!... ///":             "calin/session-a3dwen",
		"Ünïcödé café ☕ naïve":  "calin/n-c-d-caf-na-ve-a3dwen",
		"日本語のタイトル":              "calin/session-a3dwen",
		"feat/api: add v2":      "calin/feat-api-add-v2-a3dwen",
		"...hidden.lock":        "calin/hidden-lock-a3dwen",
	} {
		equal(t, SessionBranchName(title, testID), want, title)
	}
}

func TestSlugIsAtMost40CharactersAndNeverEndsWithAHyphen(t *testing.T) {
	// Cut at 40 lands on a hyphen here, which is then dropped.
	equal(t, SessionBranchName(strings.Repeat("abcdefghi ", 20), testID),
		"calin/abcdefghi-abcdefghi-abcdefghi-abcdefghi-a3dwen")
	equal(t, len(SessionBranchName(strings.Repeat("x", 200), testID)), 6+40+7)
}

func TestSessionBranchIsKnownByItsPrefixAndTheIDsEndWhateverTheTitle(t *testing.T) {
	for _, title := range []string{"Fix the login bug", "", "日本語", strings.Repeat("long ", 30)} {
		isTrue(t, IsSessionBranch(SessionBranchName(title, testID), testID), title)
	}
	// Another session's, a pull request's own branch, and look-alikes.
	other := strings.Replace(testID, "A3DWEN", "B3DWEN", 1)
	for _, branch := range []string{
		SessionBranchName("x", other),
		"feature/login",
		"main",
		"calin/a3dwen",
		"calin/-a3dwen",
		"calin/x-a3dwenx",
		"calin/X-a3dwen",
		"calin/x/y-a3dwen",
		"x-a3dwen",
		"",
	} {
		isTrue(t, !IsSessionBranch(branch, testID), branch)
	}
	isTrue(t, !IsSessionBranch("calin/x", ""))
}

func TestIDSuffix(t *testing.T) {
	for id, want := range map[string]string{
		"AbC":                                  "calin/t-abc",
		"":                                     "calin/t",
		"../~^:x y?":                           "calin/t-xy",
		"7c9e6679-7425-40de-944b-e07fc1f90ae7": "calin/t-f90ae7",
	} {
		equal(t, SessionBranchName("t", id), want, id)
	}
}

func TestEveryNameIsAValidRef(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	for _, title := range []string{
		"", " ", "?!...", ".", "..", ".hidden", "...leading dots", "trailing.lock", "a/b/c",
		"/leading/slash/", "back\\slash", "-leading-hyphen", "@{-1}", "HEAD", "tilde~caret^colon:",
		"tab\tand\nnewline", "Ünïcödé", "日本語", "emoji 🚀 launch", "a..b", "x.lock",
		strings.Repeat("very long title ", 30),
	} {
		for _, id := range []string{testID, "", "-", "a/b..c"} {
			name := SessionBranchName(title, id)
			isTrue(t, gitOK(s.root, "check-ref-format", "--branch", name), title, id, name)
			slug := strings.TrimPrefix(name, "calin/")
			isTrue(t, strings.Trim(slug, "abcdefghijklmnopqrstuvwxyz0123456789-") == "", name)
			isTrue(t, !strings.Contains(slug, "--") && strings.Trim(slug, "-") == slug, name)
		}
	}
}
