package git

import "testing"

func TestRepositoryThatIsNotOnGitHubIsRefusedWithoutRunningGh(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	for remote, why := range map[string]string{
		"":                                "the repository has no `origin` remote, so it has no GitHub issues",
		"https://gitlab.com/acme/api.git": "the repository's `origin` remote is not on GitHub",
		"git@bitbucket.org:acme/api.git":  "the repository's `origin` remote is not on GitHub",
		"/srv/git/api.git":                "the repository's `origin` remote is not on GitHub",
	} {
		f := newFakeCloneOf(t, remote)
		for _, err := range []error{
			second(f.ListIssues(ctx, f.work, openIssues)),
			second(f.Issue(ctx, f.work, 1)),
			second(f.ListOpenPullRequests(ctx, f.work, 10)),
			second(f.PullRequestItem(ctx, f.work, 1)),
		} {
			equal(t, fails[*ConflictError](t, err, remote).Why, why)
		}
		equal(t, len(f.log()), 0, remote)
	}
	// Not a directory at all.
	f := newFakeClone(t)
	fails[*NotFoundError](t, second(f.Issue(ctx, f.sandbox.path("gone"), 1)))
}

func TestTheOriginNamesTheRepository(t *testing.T) {
	t.Parallel()
	f := newFakeClone(t)
	dir, repository, err := GitHubOrigin(t.Context(), f.work)
	check(t, err)
	equal(t, [2]string{dir, repository}, [2]string{f.work, "acme/api"})
}

func TestGitHubRemotesAreToldFromOthersInEveryURLForm(t *testing.T) {
	for _, url := range []string{
		"https://github.com/acme/api.git",
		"https://github.com/acme/api",
		"http://github.com/acme/api",
		"https://user:token@github.com/acme/api.git",
		"ssh://git@github.com/acme/api.git",
		"ssh://git@github.com:22/acme/api.git",
		"git@github.com:acme/api.git",
		"GitHub.com:acme/api",
		"git://github.com/acme/api.git",
		"https://github.example.com/acme/api.git",
		"git@acme.ghe.com:acme/api.git",
		"  https://www.github.com/acme/api  ",
	} {
		isTrue(t, isGitHubURL(url), url)
	}
	for _, url := range []string{
		"https://gitlab.com/acme/api.git",
		"git@gitlab.com:acme/api.git",
		"https://notgithub.com/acme/api",
		"https://github.com.evil.example/acme/api",
		"https://github./acme/api",
		"file:///srv/git/api.git",
		"/srv/git/api.git",
		"../api",
		"./github.com:acme/api",
		"",
	} {
		isTrue(t, !isGitHubURL(url), url)
	}
}

func TestTheRepositoryARemoteNamesIsReadInEveryFormOfURL(t *testing.T) {
	for url, repository := range map[string]string{
		"https://github.com/acme/api.git":   "acme/api",
		"https://github.com/acme/api":       "acme/api",
		"https://github.com/acme/api/":      "acme/api",
		"git@github.com:acme/api.git":       "acme/api",
		"ssh://git@github.com/acme/api.git": "acme/api",
		"https://github.com/acme":           "",
		"https://github.com/acme/api/x":     "",
		"/srv/git/acme":                     "",
	} {
		equal(t, repositoryOfRemote(url), repository, url)
	}
}
