package git

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"calin/internal/proto"
)

// The most of a failed job's log that is kept: its end, where the error is.
const (
	logTailLines = 80
	logTailBytes = 12_000
)

// Each method below that changes something on GitHub is one explicit click of the user's
// (docs/specs/2026-11-29-github-work.md, section 3).

// Comment comments on issue or pull request number.
func (g GitHub) Comment(ctx context.Context, dir string, pullRequest bool, number uint32, body string) error {
	dir, err := OnGitHub(ctx, dir)
	if err != nil {
		return err
	}
	noun := "issue"
	if pullRequest {
		noun = "pr"
	}
	_, err = g.ghWithInput(ctx, dir, noun+" comment", []byte(body), noun, "comment", decimal(number), "--body-file=-")
	return err
}

// MarkReady marks draft pull request number ready for review.
func (g GitHub) MarkReady(ctx context.Context, dir string, number uint32) error {
	return g.act(ctx, dir, "pr", "ready", decimal(number))
}

// RequestReview asks reviewer (a login, or `org/team`) to review pull request number.
func (g GitHub) RequestReview(ctx context.Context, dir string, number uint32, reviewer string) error {
	return g.act(ctx, dir, "pr", "edit", decimal(number), "--add-reviewer="+reviewer)
}

// SetIssueState closes or reopens issue number.
func (g GitHub) SetIssueState(ctx context.Context, dir string, number uint32, state proto.IssueState) error {
	verb := "reopen"
	if state == proto.IssueStateClosed {
		verb = "close"
	}
	return g.act(ctx, dir, "issue", verb, decimal(number))
}

// RerunFailed runs the failed jobs of run again.
func (g GitHub) RerunFailed(ctx context.Context, dir string, run uint64) error {
	return g.act(ctx, dir, "run", "rerun", strconv.FormatUint(run, 10), "--failed")
}

// Merge merges pull request number with method, only while its head is still headSHA (GitHub
// checks it). The head branch is kept: no `--delete-branch`, no `--admin`, no `--auto`.
func (g GitHub) Merge(ctx context.Context, dir string, number uint32, method proto.MergeMethod, headSHA string) error {
	var flag string
	switch method {
	case proto.MergeMethodMerge:
		flag = "--merge"
	case proto.MergeMethodSquash:
		flag = "--squash"
	case proto.MergeMethodRebase:
		flag = "--rebase"
	}
	return g.act(ctx, dir, "pr", "merge", decimal(number), flag, "--match-head-commit="+headSHA)
}

// act runs `gh group verb …` in a clone of a GitHub repository.
func (g GitHub) act(ctx context.Context, dir, group, verb string, args ...string) error {
	dir, err := OnGitHub(ctx, dir)
	if err != nil {
		return err
	}
	_, err = g.gh(ctx, dir, group+" "+verb, slices.Concat([]string{group, verb}, args)...)
	return err
}

// FailedJob is a failed job of a CI run.
type FailedJob struct {
	Name string
	URL  *string
}

// FailedJobs are the jobs of run that failed.
func (g GitHub) FailedJobs(ctx context.Context, dir string, run uint64) ([]FailedJob, error) {
	viewed, err := askInClone[rawJobs](ctx, g, dir, "run", "view", strconv.FormatUint(run, 10), "--json=jobs")
	failed := []FailedJob{}
	for _, job := range viewed.Jobs {
		if runState(job.Status, job.Conclusion) == proto.RunStateFailure {
			failed = append(failed, FailedJob{job.Name, secureLink(job.URL)})
		}
	}
	return failed, err
}

// FailedLogTail is the end of the logs of the failed jobs of run: at most 80 lines and 12,000
// bytes.
func (g GitHub) FailedLogTail(ctx context.Context, dir string, run uint64) (string, error) {
	dir, err := OnGitHub(ctx, dir)
	if err != nil {
		return "", err
	}
	out, err := g.gh(ctx, dir, "run view", "run", "view", strconv.FormatUint(run, 10), "--log-failed")
	return tail(out, logTailLines, logTailBytes), err
}

// tail is the last lines of s, cut further to its last bytes at a character boundary.
func tail(s string, maxLines, maxBytes int) string {
	all := lines(s)
	joined := strings.Join(all[max(0, len(all)-maxLines):], "\n")
	start := max(0, len(joined)-maxBytes)
	for start < len(joined) && !utf8.RuneStart(joined[start]) {
		start++
	}
	return joined[start:]
}

type rawJobs struct {
	Jobs []rawJob `json:"jobs" absent:"ok"`
}

type rawJob struct {
	Name       string  `json:"name"`
	Status     string  `json:"status" absent:"ok"`
	Conclusion *string `json:"conclusion"`
	URL        *string `json:"url"`
}
