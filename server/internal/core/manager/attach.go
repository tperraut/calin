package manager

import (
	"log/slog"

	"calin/internal/core/briefing"
	"calin/internal/proto"
)

// attachRequest is a repo asked for while the session is at work, and who waits for it.
type attachRequest struct {
	request proto.AttachRepoRequest
	// agentID is the agent that asked through Calin's tools; nil for the user.
	agentID *string
	reply   *reply[proto.SessionRepo]
}

// attachState is the repo being attached mid-session, and the requests behind it: one at a time, so
// two never fight over a worktree or a name.
type attachState struct {
	current *attaching
	queue   []*attachRequest
}

type attaching struct {
	job    *job[prepared]
	wanted *attachRequest
	// attached is set once the repo is on record; its setup may still be running.
	attached *proto.SessionRepo
	repos    reservation
}

func (s *attachState) out() <-chan prepared {
	if s.current == nil {
		return nil
	}
	return s.current.job.out()
}

// end lets go of the work and answers the caller: with the repo when it is on record.
func (a *attaching) end() {
	a.job.leave()
	a.repos.release()
	if a.attached != nil {
		a.wanted.reply.send(*a.attached, nil)
	}
	a.wanted.reply.drop()
}

// attachOrQueue takes up an attach request, or queues it behind the one in progress.
func (d *driver) attachOrQueue(wanted *attachRequest) error {
	if d.attach.current != nil {
		d.attach.queue = append(d.attach.queue, wanted)
		return nil
	}
	return d.beginAttach(wanted)
}

// beginAttach starts making a repo ready for a session that is already at work. The caller is
// answered when the repo is ready, or at once when the request cannot be met.
func (d *driver) beginAttach(wanted *attachRequest) error {
	begun := false
	defer func() {
		if !begun {
			wanted.reply.drop()
		}
	}()
	plan, repos, err := d.planAttach(&wanted.request)
	if err != nil {
		wanted.reply.send(proto.SessionRepo{}, err)
		if isRefusal(err) {
			return nil
		}
		return err
	}
	begun = true
	d.attach.current = &attaching{job: d.m.prepareRepos([]attachPlan{plan}), wanted: wanted, repos: repos}
	return nil
}

func (d *driver) planAttach(request *proto.AttachRepoRequest) (attachPlan, reservation, error) {
	if err := refuseRepos(d.status, d.archived); err != nil {
		return attachPlan{}, nil, err
	}
	repo := d.m.repos.Get(request.RepoID)
	if repo == nil {
		return attachPlan{}, nil, missing("unknown repo %s", request.RepoID)
	}
	mode := repoMode(request.Mode)
	if known := attachedAs(d.repos, repo.ID); known != nil {
		if known.Mode != proto.RepoModeRead || mode != proto.RepoModeWrite {
			return attachPlan{}, nil, conflict("%s is already attached to this session, at %s", known.Name, known.Path)
		}
		// The agent's working directory, where its conversation lives, must not move to a new
		// worktree.
		if known.Primary {
			return attachPlan{}, nil, conflict("%s is the primary repo of this session, attached read-only at %s: its mode cannot change", known.Name, known.Path)
		}
	}
	// The name is the repo's folder in the session.
	for _, other := range d.repos {
		if other.Name == repo.Name && other.RepoID != repo.ID {
			return attachPlan{}, nil, conflict("another repo named %s is attached to this session", repo.Name)
		}
	}
	// Refuses a repo without a clone, and holds the others in place.
	repos, err := d.m.repos.Reserve([]string{repo.ID})
	if err != nil {
		return attachPlan{}, nil, err
	}
	// Never the primary: the agent already works somewhere.
	return d.plan(*repo, mode, false), repos, nil
}

// onAttached records a step of the attach in progress.
func (d *driver) onAttached(step prepared) error {
	current := d.attach.current
	switch step := step.(type) {
	case reposReady:
		d.attachEnded()
		return d.nextAttach()
	case repoFailed:
		slog.Warn("could not attach a repo", "session", d.id, "repo", step.repo, "err", step.err)
		d.attach.current = nil
		current.wanted.reply.send(proto.SessionRepo{}, step.err)
		current.end()
		return d.nextAttach()
	case repoReady:
		if err := d.recordPrepared(step, current.wanted.agentID); err != nil {
			return err
		}
		current.attached = &step.repo
		return nil
	case setupStarted, setupEnded:
		return d.recordPrepared(step, nil)
	}
	return nil
}

// attachEnded ends the attach in progress: its caller is answered with the repo, once the repo is
// tracked.
func (d *driver) attachEnded() {
	ended := d.attach.current
	d.attach.current = nil
	defer ended.end()
	if ended.attached == nil {
		return
	}
	// An agent that asked is told by its tool's result. One that did not is told with the next
	// message, unless it is not running: its next start names every repo.
	if ended.wanted.agentID == nil && d.agent.handle != nil {
		d.inbox.notes = append(d.inbox.notes, briefing.AttachNote(d.m.known(*ended.attached)))
	}
	// Tracked from now on, before anyone is told it is there.
	if tracker := d.m.trackers.find(d.id); tracker != nil {
		tracker.mu.Lock()
		defer tracker.mu.Unlock()
		tracker.baseline(d.ctx, d.id, []proto.SessionRepo{*ended.attached})
	}
}

// nextAttach takes up the next attach request that waited for the one that ended.
func (d *driver) nextAttach() error {
	for d.attach.current == nil && len(d.attach.queue) > 0 {
		wanted := d.attach.queue[0]
		d.attach.queue = d.attach.queue[1:]
		if err := d.beginAttach(wanted); err != nil {
			return err
		}
	}
	return nil
}

// abortAttaching ends the attach in progress, as far as it can be ended, and answers everyone who
// waits for one.
func (d *driver) abortAttaching() {
	if current := d.attach.current; current != nil {
		d.attach.current = nil
		current.end()
	}
	for _, waiting := range d.attach.queue {
		waiting.reply.drop()
	}
	d.attach.queue = nil
}
