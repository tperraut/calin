package git

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"

	"calin/internal/proto"
)

const (
	// workFields is what a list asks of `gh` about each pull request, in its `--json` vocabulary.
	workFields = "number,title,state,isDraft,author,updatedAt,url,headRefName," +
		"baseRefName,isCrossRepository,statusCheckRollup,reviewDecision,additions,deletions,assignees,createdAt,labels," +
		"body,closingIssuesReferences,headRefOid"

	summaryFragment = "fragment Summary on PullRequest { number title state isDraft author { login } " +
		"updatedAt createdAt url headRefName baseRefName headRefOid isCrossRepository reviewDecision " +
		"additions deletions check:statusCheckRollup { state } }"

	// diffTooLarge is what `gh pr diff` says when GitHub will not render a diff this long.
	diffTooLarge = "exceeded the maximum number of lines"
)

// PullRequestStates is which pull requests to list.
type PullRequestStates int

const (
	OpenPullRequests PullRequestStates = iota

	// AllPullRequests are open, closed and merged ones, newest first.
	AllPullRequests
)

// Linked sessions are not GitHub's to know: the lists below come back with none, and the caller
// adds them.

// ListPullRequests are the pull requests of the repository dir is a clone of, forks' included,
// most recently updated first.
func (g GitHub) ListPullRequests(ctx context.Context, dir string, states PullRequestStates, limit uint32) ([]proto.WorkPullRequest, error) {
	state := "--state=open"
	if states == AllPullRequests {
		state = "--state=all"
	}
	listed, err := askInClone[[]rawWorkPullRequest](ctx, g, dir, "pr", "list", state, limitFlag(limit), "--json="+workFields)
	if err != nil {
		return nil, err
	}
	items, err := tryMapped(listed, func(raw rawWorkPullRequest) (proto.WorkPullRequest, error) { return raw.work("pr list") })
	slices.SortStableFunc(items, func(a, b proto.WorkPullRequest) int { return cmp.Compare(b.UpdatedAt, a.UpdatedAt) })
	return items, err
}

// PullRequestsByNumber are the pull requests numbers name, in that order, without those that do
// not exist.
func (g GitHub) PullRequestsByNumber(ctx context.Context, dir string, numbers []uint32) ([]proto.WorkPullRequest, error) {
	dir, err := OnGitHub(ctx, dir)
	if err != nil {
		return nil, err
	}
	fields := mapped(numbers, func(n uint32) string { return fmt.Sprintf("p%d:pullRequest(number:%d){...Summary}", n, n) })
	query := "query=query MissingPulls($owner:String!,$name:String!) { repository(owner:$owner,name:$name) { " +
		strings.Join(fields, " ") + " } } " + summaryFragment
	ran, failure := g.run(ctx, dir, nil, "api", "graphql", "-f", query, "-F", "owner={owner}", "-F", "name={repo}")
	// gh exits nonzero even when only one alias was not found.
	if failure == nil && !ran.status.Success() {
		if answer, err := decodeAnswer[rawBatch](ran.stdout); err == nil && answer.onlyMisses() {
			return answer.pulls(numbers)
		}
	}
	out, err := g.succeeded("api graphql")(ran, failure)
	if err != nil {
		return nil, err
	}
	answer, err := parseAnswer[rawBatch]("api graphql", out)
	if err != nil {
		return nil, err
	}
	return answer.pulls(numbers)
}

// PullRequestDiff is the changed files of pull request number with their patches, cut as
// [ParsePullRequestDiff] does. A [NotFoundError] when there is none.
func (g GitHub) PullRequestDiff(ctx context.Context, dir string, number uint32) (proto.PullRequestDiff, error) {
	dir, err := OnGitHub(ctx, dir)
	if err != nil {
		return proto.PullRequestDiff{}, err
	}
	out, err := g.gh(ctx, dir, "pr diff", "pr", "diff", decimal(number), "--color=never")
	if ghSaid(err, diffTooLarge) {
		return proto.PullRequestDiff{Files: []proto.PullRequestFileDiff{}, Truncated: true}, nil
	}
	if err != nil {
		return proto.PullRequestDiff{}, itemError(err, "pr", number)
	}
	return ParsePullRequestDiff(out), nil
}

// MergeMethods are the merge methods the repository dir is a clone of allows, in the order merge
// commit, squash, rebase (docs/specs/2026-11-29-github-work.md, section 3).
func (g GitHub) MergeMethods(ctx context.Context, dir string) ([]proto.MergeMethod, error) {
	raw, err := askInClone[struct {
		Merge  bool `json:"mergeCommitAllowed" absent:"ok"`
		Rebase bool `json:"rebaseMergeAllowed" absent:"ok"`
		Squash bool `json:"squashMergeAllowed" absent:"ok"`
	}](ctx, g, dir, "repo", "view", "--json=mergeCommitAllowed,rebaseMergeAllowed,squashMergeAllowed")
	allowed := []proto.MergeMethod{}
	if raw.Merge {
		allowed = append(allowed, proto.MergeMethodMerge)
	}
	if raw.Squash {
		allowed = append(allowed, proto.MergeMethodSquash)
	}
	if raw.Rebase {
		allowed = append(allowed, proto.MergeMethodRebase)
	}
	return allowed, err
}

// RepositoryOf is `owner/repo` of a pull request's or an issue's address
// (`https://<host>/<owner>/<repo>/pull/<n>` or `…/issues/<n>`), "" for an address of another shape.
func RepositoryOf(url string) string {
	_, rest, _ := strings.Cut(url, "://")
	_, path, _ := strings.Cut(rest, "/")
	parts := strings.Split(path, "/")
	if len(parts) < 4 || parts[0] == "" || parts[1] == "" || parts[2] != "pull" && parts[2] != "issues" {
		return ""
	}
	if _, ok := parseUint32(parts[3]); !ok {
		return ""
	}
	return parts[0] + "/" + parts[1]
}

type rawBatch struct {
	Data struct {
		Repository map[string]*rawWorkPullRequest `json:"repository"`
	} `json:"data"`
	Errors []struct {
		Type string `json:"type"`
	} `json:"errors" absent:"ok"`
}

// onlyMisses is true when all that went wrong is numbers that name nothing.
func (b rawBatch) onlyMisses() bool {
	for _, one := range b.Errors {
		if one.Type != "NOT_FOUND" {
			return false
		}
	}
	return len(b.Errors) > 0
}

func (b rawBatch) pulls(numbers []uint32) ([]proto.WorkPullRequest, error) {
	pulls := []proto.WorkPullRequest{}
	for _, number := range numbers {
		alias := "p" + decimal(number)
		raw := b.Data.Repository[alias]
		delete(b.Data.Repository, alias)
		if raw == nil || raw.Number != number {
			continue
		}
		pull, err := raw.work("api graphql")
		if err != nil {
			return nil, err
		}
		pulls = append(pulls, pull)
	}
	return pulls, nil
}

type rawWorkPullRequest struct {
	Number            uint32       `json:"number"`
	Title             string       `json:"title"`
	State             rawState     `json:"state"`
	IsDraft           bool         `json:"isDraft"`
	Author            *rawAuthor   `json:"author"`
	Assignees         *[]rawAuthor `json:"assignees"`
	CreatedAt         *string      `json:"createdAt"`
	Labels            *[]rawLabel  `json:"labels"`
	UpdatedAt         string       `json:"updatedAt"`
	URL               string       `json:"url"`
	HeadRefName       string       `json:"headRefName"`
	BaseRefName       *string      `json:"baseRefName"`
	IsCrossRepository bool         `json:"isCrossRepository"`
	StatusCheckRollup *[]rawCheck  `json:"statusCheckRollup"`
	Check             *rawCheck    `json:"check"`
	ReviewDecision    *string      `json:"reviewDecision"`
	Additions         *uint32      `json:"additions"`
	Deletions         *uint32      `json:"deletions"`

	// Body is only parsed for the issues it names in a list: never sent on.
	Body                    *string            `json:"body"`
	ClosingIssuesReferences *[]rawClosingIssue `json:"closingIssuesReferences"`

	// HeadRefOid is the head's last commit: what a clean-up checks a merged branch against.
	HeadRefOid *string `json:"headRefOid"`
}

// rawClosingIssue is an issue GitHub says the pull request closes.
type rawClosingIssue struct {
	Number     uint32 `json:"number"`
	Repository *struct {
		Name  string    `json:"name"`
		Owner rawAuthor `json:"owner"`
	} `json:"repository"`
}

func (raw rawWorkPullRequest) work(what string) (proto.WorkPullRequest, error) {
	createdAt, errCreated := optionalTimestamp(what, raw.CreatedAt)
	updatedAt, errUpdated := timestamp(what, raw.UpdatedAt)
	if err := cmp.Or(errCreated, errUpdated); err != nil {
		return proto.WorkPullRequest{}, err
	}
	repository := RepositoryOf(raw.URL)
	checks := orZero(raw.StatusCheckRollup)
	if raw.Check != nil {
		checks = append(slices.Clip(checks), *raw.Check)
	}
	pull := proto.WorkPullRequest{
		Number:     raw.Number,
		Title:      raw.Title,
		State:      raw.State.withDraft(raw.IsDraft),
		Author:     raw.Author.login(),
		CreatedAt:  createdAt,
		Assignees:  logins(raw.Assignees),
		UpdatedAt:  updatedAt,
		URL:        raw.URL,
		Branch:     ownBranch(&raw.HeadRefName, raw.IsCrossRepository),
		Base:       filled(raw.BaseRefName),
		HeadSHA:    filled(raw.HeadRefOid),
		Checks:     checkState(checks),
		Review:     reviewState(raw.ReviewDecision),
		Sessions:   []proto.LinkedSession{},
		Repository: filled(&repository),
		Additions:  raw.Additions,
		Deletions:  raw.Deletions,
	}
	if raw.Labels != nil {
		pull.Labels = new(labelNames(*raw.Labels))
	}
	issues := IssueReferences(repository, raw.Number, raw.closing(), raw.Title, orZero(raw.Body))
	if len(issues) > 0 {
		pull.Issues = &issues
	}
	return pull, nil
}

func (raw rawWorkPullRequest) closing() []proto.IssueReference {
	var closing []proto.IssueReference
	for _, issue := range orZero(raw.ClosingIssuesReferences) {
		if in := issue.Repository; in != nil {
			closing = append(closing, proto.IssueReference{Repository: in.Owner.Login + "/" + in.Name, Number: issue.Number})
		}
	}
	return closing
}
