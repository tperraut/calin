package manager

import (
	"context"
	"fmt"
	"slices"

	"calin/internal/core"
	"calin/internal/core/settings"
	"calin/internal/proto"
)

type shippingState struct {
	ship      *job[shipStep]
	delivered bool
	poll      *job[[]proto.PullRequest]
	waiting   *reply[struct{}]
}

func (s *shippingState) idle() bool       { return s.ship == nil && s.poll == nil }
func (s *shippingState) isShipping() bool { return s.ship != nil }

func (s *shippingState) abort() {
	if s.ship != nil {
		s.ship.leave()
		s.ship = nil
	}
}

func canShip(status proto.SessionStatus) bool {
	return status == proto.SessionStatusReview || status == proto.SessionStatusShipping
}

func noShipping(status proto.SessionStatus) error {
	return conflict("a session can only be shipped while it is in review or shipping; it is %s", status)
}

func (m *Manager) Ship(ctx context.Context, id string, request proto.ShipRequest) error {
	if err := m.refuseImported(id); err != nil {
		return err
	}
	detail, err := m.Get(ctx, id)
	if err != nil {
		return err
	}
	title := settings.Filled(request.Title)
	if title != nil && !isOneLine(*title) {
		return invalid("the title must be a single line")
	}
	if !canShip(detail.Session.Status) {
		return noShipping(detail.Session.Status)
	}
	if problem := m.githubProblem(ctx, true); problem != "" {
		return conflict("pull requests cannot be opened: %s", problem)
	}
	draft := request.Draft == nil || *request.Draft
	body := core.ClonePtr(request.Body)
	return m.tell(ctx, id, func(d *driver) error { return d.beginShip(title, body, draft) })
}

func (d *driver) beginShip(title, body *string, draft bool) error {
	if !canShip(d.status) || d.turn.running || d.preparation != nil {
		return noShipping(d.status)
	}
	if d.shipping.isShipping() {
		return conflict("the session is already being shipped; wait for that to finish")
	}
	d.startShip(title, body, draft)
	return nil
}

func (d *driver) startShip(title, body *string, draft bool) {
	subject := orEmpty(title)
	if isBlank(subject) {
		subject = firstLine(d.title)
	}
	plan := shipPlan{m: d.m, id: d.id, title: subject, body: core.ClonePtr(body), draft: draft, issue: core.ClonePtr(d.issue), repos: slices.Clone(d.repos), known: map[string]proto.PullRequest{}}
	for _, pull := range d.pullRequests {
		plan.known[pull.SessionRepoID] = pull
	}
	d.shipping.delivered = false
	d.shipping.ship = startJob(d.m.background, plan.run, shipOver)
}

func (d *driver) stopShipping() error {
	defer d.shipping.endPolling(nil)
	ship := d.shipping.ship
	if ship == nil {
		return nil
	}
	d.shipping.ship = nil
	defer ship.leave()
	ship.cancel()
	grace, cancel := context.WithTimeout(d.ctx, stopGrace)
	defer cancel()
	for {
		step, ok := within(grace, ship.results)
		if !ok {
			return nil
		}
		if err := d.recordShipped(step); err != nil || step.over {
			return err
		}
	}
}

func (d *driver) onShipped(step shipStep) error {
	if err := d.recordShipped(step); err != nil || !step.over {
		return err
	}
	d.shipping.ship.leave()
	d.shipping.ship = nil
	if d.runShipped() {
		return nil
	}
	if d.shipping.delivered && d.status == proto.SessionStatusReview {
		if err := d.settle(proto.SessionStatusShipping); err != nil {
			return err
		}
	}
	if d.defersInput() {
		return nil
	}
	return d.runPending()
}

// shipStep is what a ship did, over with its last one.
type shipStep struct {
	body proto.EventBody
	over bool
}

func shipOver(err error) shipStep {
	if err != nil {
		return shipStep{&proto.EventError{Message: fmt.Sprintf("could not ship: %v", err)}, true}
	}
	return shipStep{over: true}
}

func (d *driver) recordShipped(step shipStep) error {
	if _, failed := step.body.(*proto.EventError); !failed && !step.over {
		d.shipping.delivered = true
	}
	if step.body == nil {
		return nil
	}
	_, err := d.append(byCalin(step.body, nil))
	return err
}

// pullRequestRecorded keeps the pull request, and shows a merge on the Work page without waiting for
// its next read.
func (d *driver) pullRequestRecorded(pull proto.PullRequest) {
	d.keepPullRequest(pull)
	if pull.State != proto.PullRequestStateMerged {
		return
	}
	for _, repo := range d.repos {
		if repo.ID == pull.SessionRepoID && d.m.board.repo(repo.RepoID).recordMerge(pull) {
			d.m.store.WorkChanged(repo.RepoID)
		}
	}
}

// keepPullRequest keeps the pull request on record, one per repo.
func (d *driver) keepPullRequest(pull proto.PullRequest) {
	at := slices.IndexFunc(d.pullRequests, func(known proto.PullRequest) bool { return known.SessionRepoID == pull.SessionRepoID })
	if at < 0 {
		d.pullRequests = append(d.pullRequests, pull)
		return
	}
	d.pullRequests[at] = pull
}

// samePullRequest is true when two values describe the same pull request in the same state,
// whenever each was observed.
func samePullRequest(a, b proto.PullRequest) bool {
	a.UpdatedAt, b.UpdatedAt = 0, 0
	return a == b
}
