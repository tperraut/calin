package git

import "testing"

func TestCommandThatMergesAPullRequest(t *testing.T) {
	for _, command := range []string{
		"gh pr merge",
		"gh pr merge 5 --rebase",
		"gh pr checks 5 && gh pr merge 5 --squash --delete-branch 2>&1 | tail -3",
		"gh -R acme/api pr merge 5 --merge",
		"gh pr -R acme/api merge 5",
		"rtk gh pr merge 5",
		"bash -c 'gh pr merge 5'",
		"gh api -X PUT repos/acme/api/pulls/5/merge -f merge_method=rebase",
		"gh api --method=PUT /repos/acme/api/pulls/5/merge",
		"gh api --hostname github.com -X PUT repos/acme/api/pulls/5/merge",
		"gh api -XPUT repos/acme/api/pulls/5/merge",
		"gh api -X=PUT repos/acme/api/pulls/5/merge",
		"repo=acme/api; gh api -X PUT repos/$repo/pulls/5/merge",
		"gh api -X PUT \"repos/{owner}/{repo}/pulls/$n/merge\"",
		"gh api graphql -f query='mutation{mergePullRequest(input:{pullRequestId:\"x\"}){clientMutationId}}'",
	} {
		isTrue(t, MergesPullRequest(command), command)
	}
	for _, command := range []string{
		"",
		"gh pr view 5",
		"gh pr create --title 'merge' --fill",
		"gh pr",
		"gh",
		"gh api repos/acme/api/pulls/5",
		"gh api -X PUT repos/acme/api/pulls/5/update-branch",
		"gh api repos/acme/api/pulls/5/merge",
		"gh api -X GET repos/acme/api/pulls/5/merge",
		"gh api repos/acme/api/merges -f base=main -f head=x",
		"git merge main",
		"echo gh pr merge 5",
		"# gh pr merge 5",
	} {
		isTrue(t, !MergesPullRequest(command), command)
	}
}
