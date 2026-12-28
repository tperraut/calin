package git

import (
	"context"
	"slices"
	"strings"
)

// originRemote is the remote whose host decides whether a repository is on GitHub.
const originRemote = "origin"

// OnGitHub is dir, canonical, when its `origin` is on GitHub, else a [ConflictError] with the
// reason: nothing else can answer for its issues.
func OnGitHub(ctx context.Context, dir string) (string, error) {
	dir, _, err := GitHubOrigin(ctx, dir)
	return dir, err
}

// GitHubOrigin is [OnGitHub], with the `owner/name` the `origin` remote names ("" for a URL of
// another shape): one `git` call for both.
func GitHubOrigin(ctx context.Context, dir string) (canonical, repository string, err error) {
	dir, err = workDir(dir)
	if err != nil {
		return "", "", err
	}
	url, known, err := remoteURL(ctx, dir, originRemote)
	switch {
	case err != nil:
		return "", "", err
	case !known:
		return "", "", conflict("the repository has no `%s` remote, so it has no GitHub issues", originRemote)
	case !isGitHubURL(url):
		return "", "", conflict("the repository's `%s` remote is not on GitHub", originRemote)
	}
	return dir, repositoryOfRemote(url), nil
}

// repositoryOfRemote is `owner/name` of a remote URL in any of git's forms
// (`https://host/owner/name.git`, `git@host:owner/name`, `ssh://git@host/owner/name`), else "".
func repositoryOfRemote(url string) string {
	url = strings.TrimRight(strings.TrimSpace(url), "/")
	path := ""
	if _, rest, hasScheme := strings.Cut(url, "://"); hasScheme {
		_, path, _ = strings.Cut(rest, "/")
	} else {
		_, path, _ = strings.Cut(url, ":")
	}
	path = strings.TrimSuffix(path, ".git")
	owner, name, _ := strings.Cut(path, "/")
	if owner == "" || name == "" || strings.Contains(name, "/") {
		return ""
	}
	return path
}

// isGitHubURL is true for a remote URL on github.com or on a GitHub Enterprise host, in any of
// git's URL forms.
func isGitHubURL(url string) bool {
	host := urlHost(strings.TrimSpace(url))
	enterprise, named := strings.CutPrefix(host, "github.")
	return host == "github.com" || host == "www.github.com" || strings.HasSuffix(host, ".ghe.com") ||
		named && enterprise != "" && !strings.HasPrefix(enterprise, "com.")
}

// urlHost is the host of a remote URL, lowercase, "" for a local path and for a scheme that is not
// one of git's network ones.
func urlHost(url string) string {
	scheme, rest, hasScheme := strings.Cut(url, "://")
	if hasScheme {
		if !slices.Contains([]string{"https", "http", "ssh", "git", "git+ssh"}, scheme) {
			return ""
		}
	} else {
		// The scp-like form, `user@host:owner/repo`; a local path has no colon before a slash.
		host, _, hasColon := strings.Cut(url, ":")
		if !hasColon || strings.Contains(host, "/") {
			return ""
		}
		rest = host
	}
	authority, _, _ := strings.Cut(rest, "/")
	host, _, _ := strings.Cut(authority[strings.LastIndexByte(authority, '@')+1:], ":")
	return strings.ToLower(host)
}

// askInClone runs `gh args…`, which must be about a GitHub repository, in its clone dir, and reads
// the JSON it prints.
func askInClone[T any](ctx context.Context, g GitHub, dir string, args ...string) (T, error) {
	var none T
	dir, err := OnGitHub(ctx, dir)
	if err != nil {
		return none, err
	}
	what := args[0] + " " + args[1]
	out, err := g.gh(ctx, dir, what, args...)
	if err != nil {
		return none, err
	}
	return parseAnswer[T](what, out)
}
