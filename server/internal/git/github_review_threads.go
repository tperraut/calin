package git

import (
	"context"

	"calin/internal/proto"
)

// activityQuery is the review threads of a pull request and who is asked to review it. `gh` fills `{owner}` and `{repo}` from the
// clone.
const activityQuery = "query($owner: String!, $name: String!, $number: Int!) { " +
	"repository(owner: $owner, name: $name) { pullRequest(number: $number) { " +
	"reviewThreads(first: 100) { nodes { isResolved isOutdated path line " +
	"comments(first: 50) { nodes { author { login } body createdAt url " +
	"pullRequestReview { id } } } } } " +
	"reviewRequests(first: 100) { nodes { requestedReviewer { __typename ... on Bot { login } } } } } } }"

// How many threads, and comments in a thread, are read (docs/specs/2026-11-29-github-work.md,
// section 2).
const (
	maxReviewThreads  = 100
	maxThreadComments = 50
)

// ReviewActivity is what `gh pr view` leaves out of a pull request's reviews.
type ReviewActivity struct {
	// Threads are the line comments of the reviews.
	Threads []proto.ReviewThread
	// AskedBots are the logins of the bots asked to review: `gh pr view --json reviewRequests`
	// lists users and teams only (gh 2.97.0).
	AskedBots []string
}

// ReviewActivity reads that of pull request number, in one `gh api graphql` call. A
// [NotFoundError] when there is no such pull request.
func (g GitHub) ReviewActivity(ctx context.Context, dir string, number uint32) (ReviewActivity, error) {
	answer, err := askInClone[rawActivityAnswer](ctx, g, dir, "api", "graphql", "-f", "query="+activityQuery,
		"-F", "owner={owner}", "-F", "name={repo}", "-F", "number="+decimal(number))
	if err != nil {
		return ReviewActivity{}, err
	}
	pull := orZero(orZero(answer.Data).Repository).PullRequest
	if pull == nil {
		return ReviewActivity{}, noSuchItem("pr", number)
	}
	raw := pull.ReviewThreads.Nodes
	threads, err := tryMapped(raw[:min(len(raw), maxReviewThreads)], rawThread.thread)
	activity := ReviewActivity{Threads: threads}
	for _, request := range pull.ReviewRequests.Nodes {
		if reviewer := orZero(request.RequestedReviewer); reviewer.Type == "Bot" && reviewer.Login != nil {
			activity.AskedBots = append(activity.AskedBots, *reviewer.Login)
		}
	}
	return activity, err
}

type rawActivityAnswer struct {
	Data *struct {
		Repository *struct {
			PullRequest *struct {
				ReviewThreads struct {
					Nodes []rawThread `json:"nodes"`
				} `json:"reviewThreads"`
				ReviewRequests struct {
					Nodes []rawAskedReviewer `json:"nodes"`
				} `json:"reviewRequests"`
			} `json:"pullRequest"`
		} `json:"repository"`
	} `json:"data"`
}

type rawAskedReviewer struct {
	RequestedReviewer *struct {
		Type  string  `json:"__typename"`
		Login *string `json:"login"`
	} `json:"requestedReviewer"`
}

type rawThread struct {
	IsResolved bool    `json:"isResolved" absent:"ok"`
	IsOutdated bool    `json:"isOutdated" absent:"ok"`
	Path       string  `json:"path"`
	Line       *uint32 `json:"line"`
	Comments   struct {
		Nodes []rawThreadComment `json:"nodes"`
	} `json:"comments"`
}

type rawThreadComment struct {
	rawComment
	PullRequestReview *struct {
		ID string `json:"id"`
	} `json:"pullRequestReview"`
}

func (raw rawThread) thread() (proto.ReviewThread, error) {
	comments := raw.Comments.Nodes
	thread := proto.ReviewThread{Path: raw.Path, Line: raw.Line, Resolved: raw.IsResolved, Outdated: raw.IsOutdated}
	if len(comments) > 0 && comments[0].PullRequestReview != nil {
		thread.ReviewID = &comments[0].PullRequestReview.ID
	}
	var err error
	thread.Comments, err = tryMapped(comments[:min(len(comments), maxThreadComments)], rawThreadComment.cut)
	return thread, err
}

func (raw rawThreadComment) cut() (proto.WorkComment, error) {
	comment, err := raw.comment("api graphql")
	chars := 0
	for at := range comment.Body {
		if chars++; chars > proto.MaxCommentChars {
			comment.Body = comment.Body[:at]
			break
		}
	}
	return comment, err
}
