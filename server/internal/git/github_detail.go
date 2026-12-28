package git

import (
	"cmp"
	"context"

	"calin/internal/proto"
)

// PullRequestDetail is pull request number in full: body, comments, reviews, each check and the
// changed paths. A [NotFoundError] when there is none. ReviewThreads and AllowedMergeMethods are
// read with their own calls.
func (g GitHub) PullRequestDetail(ctx context.Context, dir string, number uint32) (proto.PullRequestDetail, error) {
	raw, err := viewItem[rawDetail](ctx, g, dir, "pr", number, workFields+",comments,reviews,reviewRequests,files")
	if err != nil {
		return proto.PullRequestDetail{}, err
	}
	detail, err := raw.detail()
	if err == nil && detail.PullRequest.Number != number {
		err = noSuchItem("pr", number)
	}
	return detail, err
}

type rawDetail struct {
	rawWorkPullRequest

	// Rollup is the summary's, whole, for each check's name.
	Rollup         *[]rawRollupEntry  `json:"statusCheckRollup"`
	Comments       []rawComment       `json:"comments" absent:"ok"`
	Reviews        []rawReview        `json:"reviews" absent:"ok"`
	ReviewRequests []rawReviewRequest `json:"reviewRequests" absent:"ok"`
	Files          []rawFile          `json:"files" absent:"ok"`
}

func (raw rawDetail) detail() (proto.PullRequestDetail, error) {
	comments, errComments := workComments("pr view", raw.Comments)
	reviews, errReviews := tryMapped(raw.Reviews, rawReview.review)
	pull, errPull := raw.work("pr view")
	if err := cmp.Or(errComments, errReviews, errPull); err != nil {
		return proto.PullRequestDetail{}, err
	}
	rollup := orZero(raw.Rollup)
	pull.Checks = checkState(mapped(rollup, func(entry rawRollupEntry) rawCheck { return entry.rawCheck }))
	requests := []string{}
	for _, request := range raw.ReviewRequests {
		if asked := cmp.Or(request.Login, request.Name); asked != nil {
			requests = append(requests, *asked)
		}
	}
	return proto.PullRequestDetail{
		PullRequest:         pull,
		Body:                orZero(raw.Body),
		Comments:            comments,
		Reviews:             reviews,
		ReviewRequests:      requests,
		ReviewThreads:       []proto.ReviewThread{},
		Checks:              mapped(rollup, rawRollupEntry.ciCheck),
		Files:               mapped(raw.Files, func(file rawFile) proto.ChangedPath { return proto.ChangedPath(file) }),
		Additions:           orZero(pull.Additions),
		Deletions:           orZero(pull.Deletions),
		HeadSHA:             pull.HeadSHA,
		AllowedMergeMethods: []proto.MergeMethod{},
	}, nil
}

// rawRollupEntry is an entry of the rollup with the fields that name it and lead to it.
type rawRollupEntry struct {
	rawCheck
	Name         *string `json:"name"`
	Context      *string `json:"context"`
	WorkflowName *string `json:"workflowName"`
	DetailsURL   *string `json:"detailsUrl"`
	TargetURL    *string `json:"targetUrl"`
}

func (raw rawRollupEntry) ciCheck() proto.CiCheck {
	state := runState(orZero(raw.Status), raw.Conclusion)
	if status := filled(raw.State); status != nil {
		state = runState(*status, nil)
	}
	return proto.CiCheck{
		Name:     orZero(cmp.Or(raw.Name, raw.Context)),
		Workflow: filled(raw.WorkflowName),
		State:    state,
		URL:      secureLink(cmp.Or(raw.DetailsURL, raw.TargetURL)),
	}
}

type rawComment struct {
	Author    *rawAuthor `json:"author"`
	Body      string     `json:"body" absent:"ok"`
	CreatedAt string     `json:"createdAt"`
	URL       *string    `json:"url"`
}

func (raw rawComment) comment(what string) (proto.WorkComment, error) {
	createdAt, err := timestamp(what, raw.CreatedAt)
	return proto.WorkComment{Author: raw.Author.login(), Body: raw.Body, CreatedAt: createdAt, URL: secureLink(raw.URL)}, err
}

func workComments(what string, raw []rawComment) ([]proto.WorkComment, error) {
	return tryMapped(raw, func(one rawComment) (proto.WorkComment, error) { return one.comment(what) })
}

type rawReview struct {
	ID          *string    `json:"id"`
	Author      *rawAuthor `json:"author"`
	State       string     `json:"state" absent:"ok"`
	Body        string     `json:"body" absent:"ok"`
	SubmittedAt *string    `json:"submittedAt"`
}

func (raw rawReview) review() (proto.WorkReview, error) {
	submittedAt, err := optionalTimestamp("pr view", filled(raw.SubmittedAt))
	review := proto.WorkReview{
		Author:      raw.Author.login(),
		State:       proto.WorkReviewStateCommented,
		Body:        raw.Body,
		SubmittedAt: submittedAt,
		ID:          filled(raw.ID),
	}
	switch raw.State {
	case "APPROVED":
		review.State = proto.WorkReviewStateApproved
	case "CHANGES_REQUESTED":
		review.State = proto.WorkReviewStateChangesRequested
	case "DISMISSED":
		review.State = proto.WorkReviewStateDismissed
	case "PENDING":
		review.State = proto.WorkReviewStatePending
	}
	return review, err
}

// rawReviewRequest is a user (`login`) or a team (`name`).
type rawReviewRequest struct {
	Login *string `json:"login"`
	Name  *string `json:"name"`
}

type rawFile struct {
	Path      string `json:"path"`
	Additions uint32 `json:"additions" absent:"ok"`
	Deletions uint32 `json:"deletions" absent:"ok"`
}
