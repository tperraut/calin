package git

import (
	"cmp"
	"context"
	"slices"
	"strings"

	"calin/internal/proto"
)

// MineLimit is the most issues one search returns; with more, [Mine] is not Complete.
const MineLimit = 100

const (
	// Labels and assignees an issue shows; a rare issue with more shows the first of them.
	mineQueryStart = "query($q:String!){search(query:$q,type:ISSUE,first:100){pageInfo{hasNextPage} " +
		"nodes{... on Issue{number title state stateReason url createdAt updatedAt " +
		"author{login} labels(first:20){nodes{name}} assignees(first:20){nodes{login}} " +
		"repository{nameWithOwner} "
	mineQueryEnd = "}}}}"

	// myPullsQuery reads the viewer's newest pull requests from their account and not from a
	// search: GitHub's search index does not have a pull request that was just created yet.
	myPullsQuery = "query MyPulls{viewer{pullRequests(first:100," +
		"orderBy:{field:CREATED_AT,direction:DESC}){nodes{title url createdAt headRefName " +
		"isCrossRepository}}}}"
)

// MyPullRequest is a pull request the viewer created.
type MyPullRequest struct {
	// Repository is `owner/name`, lowercase.
	Repository string
	Number     uint32
	URL        string
	Title      string

	// Branch is the head branch, in the repository or, with FromFork, in a fork of it.
	Branch   string
	FromFork bool

	// CreatedAt is in Unix milliseconds, of a whole second.
	CreatedAt int64
}

// MineIssue is an issue of the viewer, and the repository it is in.
type MineIssue struct {
	// Repository is `owner/name`.
	Repository string
	Issue      proto.Issue

	// Fields are the project fields, when the issue sits in the project asked for.
	Fields *ProjectFields
}

// Mine is what a search for the viewer's issues found.
type Mine struct {
	Issues []MineIssue

	// Complete is false when GitHub has more than [MineLimit] issues: the caller asks repo by
	// repo.
	Complete bool
}

// MyIssues are the issues of state assigned to the signed-in user, in every repository, with
// their project fields when project is given. One call, where one `gh issue list` and one fields
// call per repo took 2 × N (docs/specs/2026-11-29-github-work.md, section 4).
//
// A token without the project scope is a [ConflictError] with [MissingScope] in its words, which
// the caller retries without project.
func (g GitHub) MyIssues(ctx context.Context, state proto.IssueState, project *ProjectRef) (Mine, error) {
	fields := ""
	if project != nil {
		fields = projectItemsQuery
	}
	search := "q=is:issue " + searchedState(state) + " assignee:@me archived:false sort:created-desc"
	answer, err := g.searchIssues(ctx, mineQueryStart+fields+mineQueryEnd, search)
	if err != nil {
		return Mine{}, err
	}
	raw, err := parseAnswer[rawMineAnswer]("api graphql", answer)
	found := Mine{Issues: []MineIssue{}, Complete: !raw.Data.Search.PageInfo.HasNextPage}
	for _, node := range withoutNulls(raw.Data.Search.Nodes) {
		if !node.isIssue() {
			continue
		}
		issue, err := node.mine(project)
		if err != nil {
			return Mine{}, err
		}
		found.Issues = append(found.Issues, issue)
	}
	return found, err
}

func searchedState(state proto.IssueState) string {
	if state == proto.IssueStateClosed {
		return "is:closed"
	}
	return "is:open"
}

// searchIssues is one GraphQL search for issues, with project fields in it or not.
func (g GitHub) searchIssues(ctx context.Context, query, search string) (string, error) {
	return g.projectCall(ctx, readProjects, "api", "graphql", "-f", "query="+query, "-f", search)
}

// MyPullRequests are the 100 newest pull requests the signed-in user created, in every repository.
// One call.
func (g GitHub) MyPullRequests(ctx context.Context) ([]MyPullRequest, error) {
	const what = "api graphql"
	ran, failure := g.run(ctx, "", nil, "api", "graphql", "-f", "query="+myPullsQuery)
	// `gh` fails when GitHub hides one of them (an organization's sign-in): the rest counts.
	answer, err := decodeAnswer[rawMyPulls](ran.stdout)
	if failure != nil || err != nil {
		out, err := g.succeeded(what)(ran, failure)
		if err != nil {
			return nil, err
		}
		if answer, err = parseAnswer[rawMyPulls](what, out); err != nil {
			return nil, err
		}
	}
	mine := []MyPullRequest{}
	for _, raw := range withoutNulls(answer.Data.Viewer.PullRequests.Nodes) {
		_, repository, number, ok := ParseWorkURL(raw.URL)
		if !ok {
			continue
		}
		createdAt, err := timestamp(what, raw.CreatedAt)
		if err != nil {
			return nil, err
		}
		mine = append(mine, MyPullRequest{
			Repository: strings.ToLower(repository),
			Number:     number,
			URL:        raw.URL,
			Title:      raw.Title,
			Branch:     raw.HeadRefName,
			FromFork:   raw.IsCrossRepository,
			CreatedAt:  createdAt,
		})
	}
	return mine, nil
}

type rawNodes[T any] struct {
	Nodes []*T `json:"nodes"`
}

type rawMyPulls struct {
	Data struct {
		Viewer struct {
			PullRequests rawNodes[rawMyPull] `json:"pullRequests"`
		} `json:"viewer"`
	} `json:"data"`
}

type rawMyPull struct {
	Title             string `json:"title"`
	URL               string `json:"url"`
	CreatedAt         string `json:"createdAt"`
	HeadRefName       string `json:"headRefName"`
	IsCrossRepository bool   `json:"isCrossRepository"`
}

type rawMineAnswer struct {
	Data struct {
		Search struct {
			PageInfo struct {
				HasNextPage bool `json:"hasNextPage"`
			} `json:"pageInfo"`
			rawNodes[rawMineIssue]
		} `json:"search"`
	} `json:"data"`
}

// rawMineIssue is a node of the search. One that is not an issue is `{}`: every field is optional.
type rawMineIssue struct {
	rawIssueFields
	Title       *string              `json:"title"`
	State       *string              `json:"state"`
	StateReason *string              `json:"stateReason"`
	URL         *string              `json:"url"`
	CreatedAt   *string              `json:"createdAt"`
	UpdatedAt   *string              `json:"updatedAt"`
	Author      *rawAuthor           `json:"author"`
	Labels      *rawNodes[rawLabel]  `json:"labels"`
	Assignees   *rawNodes[rawAuthor] `json:"assignees"`
	Repository  *struct {
		NameWithOwner string `json:"nameWithOwner"`
	} `json:"repository"`
}

func (raw rawMineIssue) isIssue() bool {
	_, known := issueState(orZero(raw.State))
	return known && raw.Number != nil && raw.Repository != nil &&
		!slices.Contains([]*string{raw.Title, raw.URL, raw.UpdatedAt}, nil)
}

// mine reads a node that is an issue.
func (raw rawMineIssue) mine(project *ProjectRef) (MineIssue, error) {
	createdAt, errCreated := optionalTimestamp("api graphql", raw.CreatedAt)
	updatedAt, errUpdated := timestamp("api graphql", *raw.UpdatedAt)
	state, _ := issueState(*raw.State)
	issue := proto.Issue{
		Number:      *raw.Number,
		Title:       *raw.Title,
		State:       state,
		StateReason: issueStateReason(raw.StateReason),
		Labels:      labelNames(withoutNulls(orZero(raw.Labels).Nodes)),
		Author:      raw.Author.login(),
		CreatedAt:   createdAt,
		UpdatedAt:   updatedAt,
		URL:         *raw.URL,
	}
	if raw.Assignees != nil {
		issue.Assignees = logins(new(withoutNulls(raw.Assignees.Nodes)))
	}
	var fields *ProjectFields
	if project != nil {
		fields = raw.fieldsIn(*project)
	}
	return MineIssue{raw.Repository.NameWithOwner, issue, fields}, cmp.Or(errCreated, errUpdated)
}
