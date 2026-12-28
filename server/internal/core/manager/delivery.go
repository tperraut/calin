package manager

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"calin/internal/git"
	"calin/internal/proto"
)

const madeUpRoot = "https://example.invalid/"

type shipPlan struct {
	m         *Manager
	id, title string
	body      *string
	draft     bool
	issue     *proto.IssueRef
	repos     []proto.SessionRepo
	known     map[string]proto.PullRequest
}

type delivered struct {
	repo            proto.SessionRepo
	pull            proto.PullRequest
	body            *string
	opened, changed bool
}

func (p shipPlan) run(stop context.Context, report func(shipStep) bool) error {
	ctx := context.WithoutCancel(stop)
	var sent []delivered
	failed := false
	for _, repo := range p.repos {
		if stop.Err() != nil {
			return nil
		}
		if repo.Mode != proto.RepoModeWrite || repo.Branch == nil || repo.BaseRef == nil {
			continue
		}
		one, err := p.deliver(ctx, repo)
		if err != nil {
			failed = true
			if !report(shipFailure(repo.Name, err)) {
				return nil
			}
			continue
		}
		if one == nil {
			continue
		}
		if one.opened && !report(shipStep{body: &proto.EventPullRequestOpened{PullRequest: one.pull}}) {
			return nil
		}
		p.known[repo.ID] = one.pull
		sent = append(sent, *one)
	}
	if len(sent) == 0 && !failed {
		report(shipStep{body: &proto.EventError{Message: "nothing to ship: no repository attached for writing differs from its base"}})
		return nil
	}
	p.linkAll(stop, sent, report)
	return nil
}

func (p shipPlan) linkAll(stop context.Context, sent []delivered, report func(shipStep) bool) {
	ctx := context.WithoutCancel(stop)
	anyNew := slices.ContainsFunc(sent, func(one delivered) bool { return one.opened })
	for _, one := range sent {
		if stop.Err() != nil {
			return
		}
		if !p.describePull(ctx, one, anyNew, report) {
			return
		}
	}
}

func (p shipPlan) describePull(ctx context.Context, one delivered, anyNew bool, report func(shipStep) bool) bool {
	described, err := p.link(ctx, one, anyNew)
	if err != nil && !report(shipFailure(one.repo.Name, fmt.Errorf("description failed: %w", err))) {
		return false
	}
	if described || one.changed {
		one.pull.UpdatedAt = nowMS()
		return report(shipStep{body: &proto.EventPullRequestUpdated{PullRequest: one.pull}})
	}
	return one.opened || report(shipStep{})
}

func shipFailure(repo string, err error) shipStep {
	return shipStep{body: &proto.EventError{Message: fmt.Sprintf("could not ship %s: %v", repo, err)}}
}

func (p shipPlan) link(ctx context.Context, one delivered, anyNew bool) (bool, error) {
	var related []relatedPull
	for _, repo := range p.repos {
		if known, ok := p.known[repo.ID]; ok && repo.ID != one.repo.ID {
			related = append(related, relatedPull{repo.Name, known.URL})
		}
	}
	if one.body == nil {
		return anyNew && len(related) > 0, nil
	}
	wanted := describe(*one.body, p.body, issueLine(p.issue, one.repo.RepoID), related)
	if sameDescription(wanted, *one.body) {
		return false, nil
	}
	err := p.m.github.EditBody(ctx, one.repo.Path, one.pull.Number, wanted)
	return err == nil, err
}

func (p shipPlan) deliver(ctx context.Context, repo proto.SessionRepo) (result *delivered, err error) {
	defer func() {
		if failure := recover(); failure != nil {
			result = nil
			err = fmt.Errorf("delivery failed: %v", failure)
		}
	}()
	dir, branch, base := repo.Path, *repo.Branch, *repo.BaseRef
	differs, err := differsFromBase(ctx, dir, base, branch)
	if err != nil {
		return nil, fmt.Errorf("changes failed: %w", err)
	}
	if !differs {
		return nil, nil
	}
	committed, err := p.commit(ctx, dir, branch)
	if err != nil {
		return nil, fmt.Errorf("commit failed: %w", err)
	}
	ahead, err := git.CommitsAhead(ctx, dir, base, branch)
	if err != nil {
		return nil, fmt.Errorf("changes failed: %w", err)
	}
	if ahead == 0 {
		return nil, nil
	}
	return p.publish(ctx, repo, committed)
}

func differsFromBase(ctx context.Context, dir, base, branch string) (bool, error) {
	changes, err := git.Changes(ctx, dir, base)
	if err != nil || len(changes) != 0 {
		return len(changes) != 0, err
	}
	ahead, err := git.CommitsAhead(ctx, dir, base, branch)
	return ahead > 0, err
}

func (p shipPlan) publish(ctx context.Context, repo proto.SessionRepo, committed bool) (*delivered, error) {
	var err error
	dir, branch := repo.Path, *repo.Branch
	d := &delivered{repo: repo}
	previous, known := p.known[repo.ID]
	if p.m.registry.DryRun() {
		d.pull, err = p.madeUp(ctx, repo, previous)
	} else {
		var target string
		target, committed, err = p.push(ctx, dir, branch)
		if err != nil {
			return nil, fmt.Errorf("push failed: %w", err)
		}
		var info git.PullRequestInfo
		info, err = p.pullRequest(ctx, repo, branch, target)
		d.pull = onGitHub(repo.ID, info)
		d.body = &info.Body
	}
	if err != nil {
		return nil, fmt.Errorf("pull request failed: %w", err)
	}
	d.opened = !known || previous.Number != d.pull.Number || previous.URL != d.pull.URL
	d.changed = !d.opened && (committed || !samePullRequest(previous, d.pull))
	return d, nil
}

func (p shipPlan) commit(ctx context.Context, dir, branch string) (bool, error) {
	dirty, err := git.IsDirty(ctx, dir)
	if err != nil || !dirty {
		return false, err
	}
	on, err := git.CurrentBranch(ctx, dir)
	if err != nil {
		return false, err
	}
	if on != branch {
		if on == "" {
			on = "a detached HEAD"
		}
		return false, fmt.Errorf("the worktree is on %s, not on the session's branch %s", on, branch)
	}
	made, err := git.CommitAll(ctx, dir, commitMessage(p.title, p.id), p.m.config.CommitTimeout)
	return made != "", err
}

func (p shipPlan) push(ctx context.Context, dir, branch string) (string, bool, error) {
	has, err := git.HasRemote(ctx, dir, remote)
	if err != nil {
		return "", false, err
	}
	if !has {
		return "", false, fmt.Errorf("the repository has no `%s` remote to push to", remote)
	}
	target, err := git.DefaultBranch(ctx, dir, remote)
	if err != nil {
		return "", false, err
	}
	if target == "" {
		return "", false, fmt.Errorf("the repository's default branch is not known")
	}
	ahead, err := git.HasUnpushedCommits(ctx, dir, remote, branch)
	if err != nil {
		return "", false, err
	}
	return target, ahead, git.PushBranch(ctx, dir, remote, branch, p.m.config.PushTimeout)
}

func (p shipPlan) pullRequest(ctx context.Context, repo proto.SessionRepo, branch, target string) (git.PullRequestInfo, error) {
	open, err := p.m.github.FindOpenPullRequest(ctx, repo.Path, branch)
	if err != nil {
		return git.PullRequestInfo{}, err
	}
	if open != nil {
		return *open, nil
	}
	body := describe("", p.body, issueLine(p.issue, repo.RepoID), nil)
	return p.m.github.CreatePullRequest(ctx, repo.Path, git.NewPullRequest{Base: target, Head: branch, Title: p.title, Body: body, Draft: p.draft})
}

func (p shipPlan) madeUp(ctx context.Context, repo proto.SessionRepo, previous proto.PullRequest) (proto.PullRequest, error) {
	if strings.HasPrefix(previous.URL, madeUpRoot) {
		return previous, nil
	}
	last, err := p.m.store.LastPullRequestNumber(ctx, repo.RepoID, madeUpRoot)
	if err != nil {
		return proto.PullRequest{}, err
	}
	return proto.PullRequest{SessionRepoID: repo.ID, Number: last + 1, URL: fmt.Sprintf("%s%s/pull/%d", madeUpRoot, repo.Name, last+1), Title: p.title, State: proto.PullRequestStateDraft, Checks: proto.CheckStateNone, Review: proto.ReviewStateNone, UpdatedAt: nowMS()}, nil
}

func onGitHub(repoID string, info git.PullRequestInfo) proto.PullRequest {
	return proto.PullRequest{SessionRepoID: repoID, Number: info.Number, URL: info.URL, Title: info.Title, State: info.State, Checks: info.Checks, Review: info.Review, UpdatedAt: nowMS()}
}
