package git

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"calin/internal/proto"
	"calin/internal/text"
)

const (
	// pullRequestFields is what is asked of `gh` about a pull request, in its `--json` vocabulary.
	pullRequestFields = "number,url,title,state,isDraft,statusCheckRollup,reviewDecision,body," +
		"headRefName,isCrossRepository"

	// sameNameLimit is more open pull requests than one can share a head branch name (forks);
	// this many are looked at to find the repository's own.
	sameNameLimit = "--limit=20"
)

// PullRequestInfo is a pull request as GitHub describes it, in Calin's terms.
type PullRequestInfo struct {
	Number uint32
	URL    string
	Title  string
	State  proto.PullRequestState
	Checks proto.CheckState
	Review proto.ReviewState

	// Body is the description, as it is on GitHub.
	Body string
}

// NewPullRequest is what [GitHub.CreatePullRequest] opens: Head into Base, both branches of the
// same repository.
type NewPullRequest struct {
	Base  string
	Head  string
	Title string
	Body  string
	Draft bool
}

// FindOpenPullRequest is the open pull request of this repository whose head is branch, nil when
// there is none. One opened from a fork's branch of the same name is not it.
func (g GitHub) FindOpenPullRequest(ctx context.Context, dir, branch string) (*PullRequestInfo, error) {
	out, err := g.gh(ctx, dir, "pr list",
		"pr", "list", "--head="+branch, "--state=open", sameNameLimit, "--json="+pullRequestFields)
	if err != nil {
		return nil, err
	}
	listed, err := parseAnswer[[]rawPullRequest]("pr list", out)
	at := slices.IndexFunc(listed, func(pr rawPullRequest) bool {
		return pr.HeadRefName == branch && !pr.IsCrossRepository
	})
	if err != nil || at < 0 {
		return nil, err
	}
	return new(listed[at].info()), nil
}

// CreatePullRequest opens a pull request in the repository dir is a clone of, and gives it as
// GitHub then shows it. The head branch must already be pushed.
func (g GitHub) CreatePullRequest(ctx context.Context, dir string, wanted NewPullRequest) (PullRequestInfo, error) {
	// `--flag=value`: a title that starts with a hyphen stays a title.
	args := []string{
		"pr", "create", "--base=" + wanted.Base, "--head=" + wanted.Head, "--title=" + wanted.Title, "--body-file=-",
	}
	if wanted.Draft {
		args = append(args, "--draft")
	}
	out, err := g.ghWithInput(ctx, dir, "pr create", []byte(wanted.Body), args...)
	if err != nil {
		return PullRequestInfo{}, err
	}
	// All `gh` prints on success is the new pull request's URL.
	printed := strings.TrimSpace(out)
	url := strings.TrimSpace(printed[strings.LastIndexByte(printed, '\n')+1:])
	if !strings.HasPrefix(url, "https://") && !strings.HasPrefix(url, "http://") {
		return PullRequestInfo{}, unexpected("pr create",
			fmt.Sprintf("expected the pull request's URL, got %s", text.Quote(out)))
	}
	return g.viewReference(ctx, dir, url)
}

// EditBody replaces the description of pull request number.
func (g GitHub) EditBody(ctx context.Context, dir string, number uint32, body string) error {
	_, err := g.ghWithInput(ctx, dir, "pr edit", []byte(body), "pr", "edit", decimal(number), "--body-file=-")
	return err
}

// View is pull request number of the repository dir is a clone of.
func (g GitHub) View(ctx context.Context, dir string, number uint32) (PullRequestInfo, error) {
	return g.viewReference(ctx, dir, decimal(number))
}

// viewReference takes a number or a URL.
func (g GitHub) viewReference(ctx context.Context, dir, reference string) (PullRequestInfo, error) {
	out, err := g.gh(ctx, dir, "pr view", "pr", "view", reference, "--json="+pullRequestFields)
	if err != nil {
		return PullRequestInfo{}, err
	}
	raw, err := parseAnswer[rawPullRequest]("pr view", out)
	return raw.info(), err
}

func decimal(number uint32) string { return strconv.FormatUint(uint64(number), 10) }

// rawPullRequest is a pull request in `gh`'s JSON.
type rawPullRequest struct {
	Number  uint32   `json:"number"`
	URL     string   `json:"url"`
	Title   string   `json:"title"`
	State   rawState `json:"state"`
	IsDraft bool     `json:"isDraft"`

	// StatusCheckRollup is null or absent when the head commit has no checks.
	StatusCheckRollup *[]rawCheck `json:"statusCheckRollup"`

	// ReviewDecision is empty or null when no review decides anything.
	ReviewDecision    *string `json:"reviewDecision"`
	Body              *string `json:"body"`
	HeadRefName       string  `json:"headRefName"`
	IsCrossRepository bool    `json:"isCrossRepository"`
}

func (raw rawPullRequest) info() PullRequestInfo {
	return PullRequestInfo{
		Number: raw.Number,
		URL:    raw.URL,
		Title:  raw.Title,
		State:  raw.State.withDraft(raw.IsDraft),
		Checks: checkState(orZero(raw.StatusCheckRollup)),
		Review: reviewState(raw.ReviewDecision),
		Body:   orZero(raw.Body),
	}
}

type rawState proto.PullRequestState

func (s *rawState) UnmarshalText(word []byte) error {
	switch string(word) {
	case "OPEN":
		*s = rawState(proto.PullRequestStateOpen)
	case "CLOSED":
		*s = rawState(proto.PullRequestStateClosed)
	case "MERGED":
		*s = rawState(proto.PullRequestStateMerged)
	default:
		return fmt.Errorf("unknown variant `%s`, expected one of `OPEN`, `CLOSED`, `MERGED`", word)
	}
	return nil
}

// withDraft: a draft that was closed or merged is closed or merged.
func (s rawState) withDraft(draft bool) proto.PullRequestState {
	state := proto.PullRequestState(s)
	if draft && state == proto.PullRequestStateOpen {
		return proto.PullRequestStateDraft
	}
	return state
}

// reviewState reads a `reviewDecision`: empty, null or `REVIEW_REQUIRED` decides nothing.
func reviewState(decision *string) proto.ReviewState {
	switch orZero(decision) {
	case "APPROVED":
		return proto.ReviewStateApproved
	case "CHANGES_REQUESTED":
		return proto.ReviewStateChangesRequested
	}
	return proto.ReviewStateNone
}

// rawCheck is one entry of the rollup: a check run (`status`, then `conclusion` once it is
// completed) or a commit status (`state` only).
type rawCheck struct {
	Status     *string `json:"status"`
	Conclusion *string `json:"conclusion"`
	State      *string `json:"state"`
}

// checkState is the combined result, sorted the way `gh pr checks` sorts: one failure makes the
// whole failing, else one check still to finish makes it pending.
func checkState(checks []rawCheck) proto.CheckState {
	combined := proto.CheckStateNone
	for _, check := range checks {
		outcome := orZero(check.State)
		if outcome == "" {
			outcome = orZero(check.Status)
			if outcome == "COMPLETED" {
				outcome = orZero(check.Conclusion)
			}
		}
		switch outcome {
		case "FAILURE", "ERROR", "CANCELLED", "TIMED_OUT", "ACTION_REQUIRED", "STARTUP_FAILURE":
			return proto.CheckStateFailing
		case "SUCCESS", "NEUTRAL", "SKIPPED":
			if combined == proto.CheckStateNone {
				combined = proto.CheckStatePassing
			}
		default:
			// Queued, in progress, pending, waiting, expected, and whatever GitHub adds next:
			// not known to be over.
			combined = proto.CheckStatePending
		}
	}
	return combined
}
