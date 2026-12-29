package git

import (
	"slices"
	"testing"
)

func TestCommandThatOnlyReadsOpensNothing(t *testing.T) {
	for _, command := range []string{
		"gh pr list --json url -q '.[].url'",
		"cd api && gh pr view 9 | tail -1",
		"rtk gh pr status",
		"until gh pr checks 9; do sleep 5; done",
		"for n in 1 2; do gh pr view $n; done",
		"gh pr edit 9 --add-label x",
		"gh api repos/acme/api/pulls",
		"gh api graphql -f query='query{viewer{login}}'",
		"gh api -X GET repos/acme/api/pulls -f state=all",
		"git log feature-x && git branch && git status",
		"git -C /api log",
		"echo \"$(gh pr list)\"",
		"curl -s https://api.github.com/repos/acme/api/pulls",
		"git push origin feature-x",
		"gh pr list --json url 2>&1 | head -10",
		"gh pr list >urls.txt 2>>log && cat <urls.txt",
		"gh pr list &>/dev/null; gh pr view 9 >&2 2>&-",
		"gh -R acme/api pr list",
		"gh pr --repo=acme/api list",
		"/opt/homebrew/bin/rtk gh pr list",
		"/usr/bin/env gh pr list",
		"gh pr create --dry-run --fill",
	} {
		isTrue(t, !OpeningOf(command).MayOpen(), command)
	}
}

func TestCreationAndAProgramNobodyKnowsMayOpenOne(t *testing.T) {
	for _, command := range []string{
		"gh pr create --fill",
		"gh pr new --fill",
		"gh stack submit",
		"gh api repos/acme/api/pulls -f head=x -f base=main",
		"gh api graphql -f query='mutation{createPullRequest}'",
		"./publish.sh",
		"cd api && bash publish.sh",
		"url=\"$(./publish.sh)\"; echo \"$url\"",
		"2>&1 ./publish.sh >log",
		"diff <(./publish.sh) urls.txt",
		"url=\"$(gh pr create --fill)\"",
		"bash -c \"url=$(gh pr create --fill)\"",
		"gh -R acme/api pr create --fill",
		"/opt/homebrew/bin/rtk proxy gh pr new",
		"git town propose",
		"curl -X POST https://api.github.com/repos/acme/api/pulls -d @pr.json",
	} {
		isTrue(t, OpeningOf(command).MayOpen(), command)
	}
	isTrue(t, OpeningOf("git push origin x").Speaks() && OpeningOf("./publish.sh").Speaks())
	isTrue(t, !OpeningOf("git log").Speaks())
}

func TestCreationSaysItsRepositoryAndHeadWhenItHasThem(t *testing.T) {
	for _, c := range []struct{ command, repository, head string }{
		{"gh pr create --head fix --fill", "", "fix"},
		{"gh pr create -H me:tp/fix", "", "me:tp/fix"},
		{"rtk gh pr create --head=fix", "", "fix"},
		{"url=\"$(gh pr create -H fix)\"", "", "fix"},
		{"gh pr create --head \"$BRANCH\"", "", ""},
		{"gh pr create --fill", "", ""},
		{"gh pr create -R Acme/API", "acme/api", ""},
		{"gh -R github.com/acme/api pr new", "acme/api", ""},
		{"gh pr --repo=https://github.com/acme/api.git create", "acme/api", ""},
		{"gh pr create -R git@github.com:acme/api.git", "acme/api", ""},
		{"gh pr create -R api", "", ""},
		{"gh api repos/Acme/api/pulls -f title=T -f head=fix -f base=main", "acme/api", "fix"},
	} {
		equal(t, OpeningOf(c.command).Creations,
			[]PullRequestCreation{{filled(&c.repository), filled(&c.head)}}, c.command)
	}
	equal(t, len(OpeningOf("gh issue create --title T").Creations), 0)
	equal(t, len(OpeningOf("gh pr list --head fix").Creations), 0)
}

func TestCreationFitsThePullRequestNothingItNamesContradicts(t *testing.T) {
	for _, c := range []struct {
		command   string
		own, fork bool
	}{
		{"gh pr create --fill", true, true},
		{"gh pr create --head fix", true, false},
		{"gh pr create --head acme:fix", true, false},
		{"gh pr create --head me:fix", false, true},
		{"gh pr create --head other", false, false},
		{"gh pr create -R acme/web --head fix", false, false},
	} {
		made := OpeningOf(c.command).Creations[0]
		pull := MyPullRequest{Repository: "acme/api", Number: 9, Branch: "fix"}
		equal(t, made.Fits(pull), c.own, c.command)
		pull.FromFork = true
		equal(t, made.Fits(pull), c.fork, c.command, "from a fork")
	}
}

func TestCommandNamesABranchOnlyWhereABranchStands(t *testing.T) {
	for _, command := range []string{
		"git push -u origin fix",
		"git -C /api push origin +HEAD:fix",
		"git push origin HEAD:refs/heads/fix",
		"git push -o ci.skip origin main:fix",
		"git checkout -b fix origin/main",
		"git switch -c fix",
		"./publish.sh --head fix",
		"./publish.sh refs/heads/fix",
	} {
		equal(t, OpeningOf(command).Branches, []string{"fix"}, command)
	}
	for _, command := range []string{
		"cargo test fix",
		"git log fix",
		"git log refs/heads/fix",
		"git push origin --delete fix",
		"git push origin :fix",
		"git push origin \"$BRANCH\"",
		"git push origin HEAD",
		"git push fix",
		"git commit -m fix",
		"gh pr list --head fix",
		"curl -H fix https://example.com",
	} {
		equal(t, len(OpeningOf(command).Branches), 0, command)
	}
}

func TestOutputNamesABranchOnlyWhereABranchStands(t *testing.T) {
	for _, output := range []string{
		" * [new branch]      HEAD -> fix",
		"   1a2b3c4..5d6e7f8  fix -> fix",
		" + 1a2b3c4...5d6e7f8 fix -> fix (forced update)",
		"remote:      https://github.com/acme/api/pull/new/fix",
		"installed\nbranch=fix\ncommit=1",
		"created refs/heads/fix",
	} {
		equal(t, BranchesPrinted(output), []string{"fix"}, output)
	}
	for _, output := range []string{
		"fix",
		"fix: ok",
		"  renamed: a -> fix",
		" * [new branch]      fix -> origin/fix",
		" ! [rejected]        fix -> fix (fetch first)",
		"mybranch=fix",
	} {
		isTrue(t, !slices.Contains(BranchesPrinted(output), "fix"), output)
	}
}
