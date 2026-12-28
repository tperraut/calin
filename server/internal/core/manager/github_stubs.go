package manager

import (
	"context"

	"calin/internal/git"
	"calin/internal/proto"
)

// What automations ask of GitHub, until the port of the issues and pull requests replaces this file.

func (*Manager) openIssues(context.Context, string, *string) ([]proto.IssueDetail, error) {
	return nil, notPorted("listing issues")
}

func (*Manager) openPullRequests(context.Context, string) ([]git.PullRequestItem, error) {
	return nil, notPorted("listing pull requests")
}

func (*Manager) pullRequestItem(context.Context, string, uint32) (*git.PullRequestItem, error) {
	return nil, notPorted("reading a pull request")
}
