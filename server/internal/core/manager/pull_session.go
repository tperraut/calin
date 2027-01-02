package manager

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strings"

	"calin/internal/git"
	"calin/internal/proto"
)

func (m *Manager) SessionFromPullRequest(ctx context.Context, id string, n uint32, request proto.PullRequestSessionRequest) (*proto.SessionDetail, error) {
	detail, err := m.PullRequestDetail(ctx, id, n)
	if err != nil {
		return nil, err
	}
	return m.startOnPullRequest(ctx, detail, request, "")
}

func sharedBranch(branch string, base *string, repo *proto.Repo) error {
	for _, shared := range []*string{base, repo.DefaultBranch, repo.DevBranch, repo.ProdBranch} {
		if shared != nil && *shared == branch {
			return conflict("the pull request's branch is %s, which a session never works on: it is the base, the default branch, or the branch of the test or production environment", branch)
		}
	}
	return nil
}

func (m *Manager) startOnPullRequest(ctx context.Context, detail proto.PullRequestDetail, request proto.PullRequestSessionRequest, extra string) (*proto.SessionDetail, error) {
	p := detail.PullRequest
	if p.Branch == nil {
		return nil, conflict("pull request #%d comes from a fork: its branch is not one of the repo's", p.Number)
	}
	repo, err := m.issueRepo(p.RepoID)
	if err != nil {
		return nil, err
	}
	if err := sharedBranch(*p.Branch, p.Base, repo); err != nil {
		return nil, err
	}
	if !p.State.IsOpen() {
		return nil, conflict("pull request #%d is merged or closed", p.Number)
	}
	prompt := presetPrompt(detail, request.Preset)
	if extra != "" {
		prompt += "\n\n" + extra
	}
	verb := "Review"
	if request.Preset == proto.PullRequestPresetFix {
		verb = "Fix"
	}
	wanted := proto.CreateSessionRequest{Prompt: prompt, Title: new(fmt.Sprintf("%s #%d: %s", verb, p.Number, p.Title)), PermissionMode: request.PermissionMode, Repos: []proto.AttachRepoRequest{{RepoID: p.RepoID, Mode: new(proto.RepoModeWrite)}}}
	ctx = context.WithoutCancel(ctx)
	created, err := m.create(ctx, wanted, nil, map[string]string{p.RepoID: *p.Branch})
	if err != nil {
		return nil, err
	}
	id := created.Session.ID
	if _, err := m.Link(ctx, id, proto.WorkRef{RepoID: p.RepoID, Kind: proto.WorkKindPullRequest, Number: p.Number}); err != nil {
		slog.Warn("could not link the session to its pull request", "session", id, "err", err)
	}
	return m.Get(ctx, id)
}

func presetPrompt(detail proto.PullRequestDetail, preset proto.PullRequestPreset) string {
	p := detail.PullRequest
	head := fmt.Sprintf("Pull request #%d: %s\n%s\n\nYou are on its branch, `%s`.", p.Number, p.Title, p.URL, orEmpty(p.Branch))
	if preset == proto.PullRequestPresetReview {
		base := "its base branch"
		if p.Base != nil {
			base = *p.Base
		}
		return "Review this pull request. " + head + " Read its changes against `" + base + "`, run the tests you can, and report what it changes, what is risky and what is missing. Do not change any file."
	}
	var failures []string
	for _, c := range detail.Checks {
		if c.State == proto.RunStateFailure {
			failures = append(failures, c.Name)
		}
	}
	if len(failures) > 0 {
		head += " These checks fail: " + strings.Join(failures, ", ") + "."
	}
	if slices.ContainsFunc(detail.Reviews, func(r proto.WorkReview) bool { return r.State == proto.WorkReviewStateChangesRequested }) {
		head += " A reviewer asked for changes; their reviews are on the pull request."
	}
	return "Fix this pull request. " + head + " Make its checks pass and answer what was asked, on this branch: pushing it updates this same pull request."
}

func (m *Manager) SendFailingCI(ctx context.Context, id string, n uint32, target *string) (proto.SentCi, error) {
	var sent proto.SentCi
	if target != nil {
		if err := m.refuseImported(*target); err != nil {
			return sent, err
		}
	}
	repo, err := m.issueRepo(id)
	if err != nil {
		return sent, err
	}
	detail, err := m.PullRequestDetail(ctx, repo.ID, n)
	if err != nil {
		return sent, err
	}
	runs, err := m.WorkRuns(ctx, &repo.ID, true)
	if err != nil {
		return sent, err
	}
	var failed *proto.CiRun
	for _, run := range runs.Items {
		if run.PullRequest != nil && *run.PullRequest == n && run.State == proto.RunStateFailure && (failed == nil || run.UpdatedAt >= failed.UpdatedAt) {
			failed = &run
		}
	}
	if failed == nil {
		return sent, conflict("no CI run of pull request #%d failed", n)
	}
	jobs, log, err := m.failureOf(ctx, repo, failed.ID)
	if err != nil {
		return sent, err
	}
	p := detail.PullRequest
	message := failingCIText(p, *failed, jobs, log)
	if target != nil {
		if !slices.ContainsFunc(p.Sessions, func(s proto.LinkedSession) bool { return s.SessionID == *target }) {
			return sent, invalid("session %s is not linked to pull request #%d", *target, n)
		}
	} else {
		for _, one := range slices.Backward(p.Sessions) {
			if m.refuseImported(one.SessionID) != nil {
				continue
			}
			if d, err := m.Get(ctx, one.SessionID); err == nil && !d.Session.Archived {
				target = &one.SessionID
				break
			}
		}
	}
	if target != nil {
		_, err := m.SendMessage(ctx, *target, message, nil, nil)
		return proto.SentCi{SessionID: *target, RunID: failed.ID}, err
	}
	started, err := m.startOnPullRequest(ctx, detail, proto.PullRequestSessionRequest{Preset: proto.PullRequestPresetFix}, message)
	if err != nil {
		return sent, err
	}
	return proto.SentCi{SessionID: started.Session.ID, RunID: failed.ID, Started: true}, nil
}

func (m *Manager) failureOf(ctx context.Context, repo *proto.Repo, run uint64) ([]git.FailedJob, string, error) {
	if m.registry.DryRun() {
		return []git.FailedJob{{Name: "ci / test", URL: new(sampleRunURL(*repo, run))}}, "ci / test\tRun tests\t2026-01-20T09:00:00Z test parser::tests::bumps ... FAILED\nci / test\tRun tests\t2026-01-20T09:00:01Z thread 'parser::tests::bumps' panicked: expected 2, got 3\nci / test\tRun tests\t2026-01-20T09:00:01Z error: test failed", nil
	}
	if err := m.checkGitHub(ctx, repo); err != nil {
		return nil, "", err
	}
	jobs, err := m.github.FailedJobs(ctx, repo.Path, run)
	if err != nil {
		return nil, "", named(fromGitHub(err), repo)
	}
	tail, err := m.github.FailedLogTail(ctx, repo.Path, run)
	return jobs, tail, named(fromGitHub(err), repo)
}

func failingCIText(p proto.WorkPullRequest, run proto.CiRun, jobs []git.FailedJob, log string) string {
	var names []string
	for _, job := range jobs {
		names = append(names, "- "+job.Name)
	}
	if len(names) == 0 {
		names = append(names, "- (GitHub named no failed job)")
	}
	return fmt.Sprintf("CI failed on pull request #%d (%s): run of %s, %s\n\nFailed jobs:\n%s\n\nThe end of their log:\n```\n%s\n```\n\nFind why it fails, fix it on this branch, and say what you changed.", p.Number, p.Title, run.Workflow, run.URL, strings.Join(names, "\n"), strings.ReplaceAll(log, "```", "'''"))
}
