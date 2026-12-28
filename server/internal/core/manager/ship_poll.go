package manager

import (
	"context"
	"log/slog"
	"slices"
	"time"

	"calin/internal/proto"
)

// startGitHubPoll looks at GitHub on one timer: first the pull requests of the sessions in
// `shipping`, each on its own, then what could not be read when a turn ended, then the rest of
// GitHub's state, repo by repo (GitHub work spec, section 4).
func (m *Manager) startGitHubPoll() {
	if m.registry.DryRun() || m.config.PullRequestPoll == 0 {
		return
	}
	m.background.start(func(ctx context.Context) {
		for ctx.Err() == nil {
			if err := m.pollShipping(ctx); err != nil {
				return
			}
			m.wakeOpened()
			m.watchWork(ctx)
			select {
			case <-ctx.Done():
				return
			case <-time.After(m.config.PullRequestPoll):
			}
		}
	})
}

func (m *Manager) pollShipping(ctx context.Context) error {
	sessions, err := m.List(ctx)
	if err != nil {
		return err
	}
	for _, s := range sessions {
		if s.Status == proto.SessionStatusShipping && (s.Imported == nil || !*s.Imported) {
			m.lookAtPullRequests(s.ID)
		}
	}
	return nil
}

func (m *Manager) RefreshPullRequests(ctx context.Context, id string) error {
	if err := m.refuseImported(id); err != nil {
		return err
	}
	detail, err := m.Get(ctx, id)
	if err != nil {
		return err
	}
	if detail.Session.Status != proto.SessionStatusShipping {
		return conflict("pull requests are only watched while the session is shipping; it is %s", detail.Session.Status)
	}
	m.lookAtPullRequests(id)
	return nil
}

func (m *Manager) lookAtPullRequests(id string) {
	m.background.start(func(ctx context.Context) {
		if err := m.pollPullRequests(ctx, id); err != nil && ctx.Err() == nil {
			slog.Warn("could not look at the session's pull requests", "session", id, "err", err)
		}
	})
}

func (m *Manager) pollPullRequests(ctx context.Context, id string) error {
	waiting, err := ask(ctx, m, id, func(d *driver) (*reply[struct{}], error) { return d.beginPoll() })
	if err != nil || waiting == nil {
		return err
	}
	_, err = waiting.wait(ctx)
	return err
}

func (d *driver) beginPoll() (*reply[struct{}], error) {
	s := &d.shipping
	if s.poll != nil {
		return s.waiting, nil
	}
	if d.status != proto.SessionStatusShipping || s.isShipping() || d.m.registry.DryRun() {
		return nil, nil
	}
	targets := d.pollTargets()
	if len(targets) == 0 {
		return nil, d.finishWhenDelivered()
	}
	waiting := newReply[struct{}]()
	s.waiting = waiting
	github, id := d.m.github, d.id
	var observed []proto.PullRequest
	s.poll = startJob(d.m.background, func(ctx context.Context, _ func([]proto.PullRequest) bool) error {
		for _, t := range targets {
			if err := ctx.Err(); err != nil {
				return err
			}
			info, err := github.View(ctx, t.repo.Path, t.number)
			if err != nil {
				slog.Warn("could not read the pull request; trying again later", "session", id, "repo", t.repo.Name, "number", t.number, "err", err)
				continue
			}
			observed = append(observed, onGitHub(t.repo.ID, info))
		}
		return nil
	}, func(error) []proto.PullRequest { return observed })
	return waiting, nil
}

type pollTarget struct {
	repo   proto.SessionRepo
	number uint32
}

func (d *driver) pollTargets() []pollTarget {
	var targets []pollTarget
	for _, p := range d.pullRequests {
		if p.State == proto.PullRequestStateMerged {
			continue
		}
		for _, repo := range d.repos {
			if repo.ID == p.SessionRepoID {
				targets = append(targets, pollTarget{repo, p.Number})
				break
			}
		}
	}
	return targets
}

func (s *shippingState) endPolling(err error) {
	if s.poll != nil {
		s.poll.leave()
		s.poll = nil
	}
	if s.waiting != nil {
		s.waiting.send(struct{}{}, err)
	}
	s.waiting = nil
}

func (d *driver) onPolled(observed []proto.PullRequest) error {
	if err := d.recordObserved(observed); err != nil {
		return err
	}
	err := d.finishWhenDelivered()
	d.shipping.endPolling(nil)
	return err
}

func (d *driver) recordObserved(observed []proto.PullRequest) error {
	for _, now := range observed {
		at := slices.IndexFunc(d.pullRequests, func(p proto.PullRequest) bool { return p.SessionRepoID == now.SessionRepoID && p.Number == now.Number })
		if at < 0 {
			continue
		}
		known := d.pullRequests[at]
		if known.State == proto.PullRequestStateMerged && now.State != proto.PullRequestStateMerged || samePullRequest(known, now) {
			continue
		}
		if _, err := d.append(byCalin(&proto.EventPullRequestUpdated{PullRequest: now}, nil)); err != nil {
			return err
		}
	}
	return nil
}

func (d *driver) finishWhenDelivered() error {
	if d.status != proto.SessionStatusShipping || d.shipping.isShipping() || len(d.pullRequests) == 0 {
		return nil
	}
	for _, pull := range d.pullRequests {
		if pull.State.IsOpen() {
			return nil
		}
	}
	if err := d.dropAgent(); err != nil {
		return err
	}
	if _, err := d.setAgentStatus(proto.AgentStatusDone); err != nil {
		return err
	}
	return d.settle(proto.SessionStatusDone)
}
