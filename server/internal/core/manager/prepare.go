package manager

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"time"

	"calin/internal/core"
	"calin/internal/git"
	"calin/internal/proto"
)

// attachPlan is one repo to make ready for a session.
type attachPlan struct {
	sessionID string
	repo      proto.Repo
	mode      proto.RepoMode
	// folder is that of the worktree of a `write` repo, in the repo's own `.worktrees/` (workspace
	// spec, section 2).
	folder  string
	branch  string
	primary bool
	start   startPoint
	// fetchLimit is set when branch is another's (a pull request's head branch) and may have to
	// come from `origin` first: how long that fetch may take. Never in dry run, which reaches no
	// network.
	fetchLimit time.Duration
	setupLimit time.Duration
}

// startPoint is where the branch of a new worktree starts (workspace spec, section 2, "Where a task
// starts").
type startPoint struct {
	// commit is the parent's commit when it dispatched this session.
	commit string
	// cloneHead is true when the branch is another's and has its own commits.
	cloneHead bool
}

func (s startPoint) commitIn(ctx context.Context, clone, branch string) (*string, error) {
	commit := s.commit
	if commit == "" && !s.cloneHead {
		var err error
		if commit, err = git.TaskStartPoint(ctx, clone, "origin", branch); err != nil {
			return nil, err
		}
	}
	if commit == "" {
		return nil, nil
	}
	return &commit, nil
}

// prepared is a step of making repos ready, reported to the driver, which is the one that writes to
// the log.
//
//sumtype:decl
type prepared interface{ prepared() }

type repoReady struct{ repo proto.SessionRepo }

// setupStarted is the setup command of a new worktree: the tool item as it starts.
type setupStarted struct{ item proto.Item }

// setupEnded is that item as it ended, with what to tell the user when the command failed.
type setupEnded struct {
	item    proto.Item
	failure string
}

// reposReady ends a preparation in which every repo was made ready.
type reposReady struct{}

// repoFailed ends one that stopped at that repo.
type repoFailed struct {
	repo string
	err  error
}

func (repoReady) prepared()    {}
func (setupStarted) prepared() {}
func (setupEnded) prepared()   {}
func (reposReady) prepared()   {}
func (repoFailed) prepared()   {}

// preparation is repos being made ready in the background, and the turn that waits for them.
type preparation struct {
	job   *job[prepared]
	input *input
	repos reservation
}

func (p *preparation) out() <-chan prepared {
	if p == nil {
		return nil
	}
	return p.job.out()
}

// leave lets go of the work and of the repos it held.
func (p *preparation) leave() {
	p.job.leave()
	p.repos.release()
}

// launch runs a turn on an input, after making the session's repos ready if some are not yet. It
// takes over the reservation.
func (d *driver) launch(next *input, repos reservation) error {
	if !d.takeSlot() {
		return d.waitForSlot(next, repos)
	}
	kept := false
	defer func() {
		if !kept {
			repos.release()
		}
	}()
	d.turn.cause = &next.cause
	var plans []attachPlan
	for i, wanted := range d.setup.Repos {
		// By repo, not by count: repos attached later are in the list too.
		if attachedAs(d.repos, wanted.RepoID) != nil {
			continue
		}
		if plans == nil {
			if err := d.setStatus(proto.SessionStatusPreparing, nil); err != nil {
				return err
			}
		}
		repo := d.m.repos.Get(wanted.RepoID)
		if repo == nil {
			return d.fail(fmt.Sprintf("repo %s is no longer registered", wanted.RepoID))
		}
		// The first repo the session was created with is where its agent works.
		plans = append(plans, d.plan(*repo, repoMode(wanted.Mode), i == 0))
	}
	if len(plans) == 0 {
		return d.firstTurn(next)
	}
	kept = true
	d.preparation = &preparation{job: d.m.prepareRepos(plans), input: next, repos: repos}
	return nil
}

func repoMode(named *proto.RepoMode) proto.RepoMode {
	if named == nil {
		return proto.RepoModeWrite
	}
	return *named
}

// firstTurn follows the repos being ready: the session's workflow starts if it has one that did not
// start yet, else a turn on the input.
func (d *driver) firstTurn(next *input) error {
	if d.workflow.toStart() {
		return d.startRun(next)
	}
	return d.beginTurn(next)
}

// plan is how to make repo ready for this session.
func (d *driver) plan(repo proto.Repo, mode proto.RepoMode, primary bool) attachPlan {
	plan := attachPlan{
		sessionID:  d.id,
		repo:       repo,
		mode:       mode,
		folder:     git.SessionFolderName(d.title, d.id),
		branch:     git.SessionBranchName(d.title, d.id),
		primary:    primary,
		setupLimit: d.m.config.SetupLimit,
	}
	// A session started from a pull request works on its head branch.
	if given, ok := d.setup.Branches[repo.ID]; ok {
		plan.branch = given
		plan.start.cloneHead = true
		if !d.m.registry.DryRun() {
			plan.fetchLimit = d.m.config.PushTimeout
		}
	}
	if d.setup.Dispatch != nil {
		plan.start.commit = d.setup.Dispatch.StartPoints[repo.ID]
	}
	return plan
}

// onPrepared records a step of the preparation; the turn starts once it is over.
func (d *driver) onPrepared(step prepared) error {
	switch step := step.(type) {
	case reposReady:
		ready := d.preparation
		d.preparation = nil
		ready.leave()
		return d.firstTurn(ready.input)
	case repoFailed:
		d.preparation.leave()
		d.preparation = nil
		return d.fail(fmt.Sprintf("could not prepare repo %s: %v", step.repo, step.err))
	case repoReady, setupStarted, setupEnded:
		return d.recordPrepared(step, nil)
	}
	return nil
}

// recordPrepared puts a step on record. agentID is the agent that asked for the repo through
// Calin's tools, if one did.
func (d *driver) recordPrepared(step prepared, agentID *string) error {
	switch step := step.(type) {
	case repoReady:
		_, err := d.append(byAgent(agentID, &proto.EventRepoAttached{Repo: step.repo}, d.turn.cause))
		return err
	case setupStarted:
		return d.setupStarted(step.item)
	case setupEnded:
		return d.setupEnded(step)
	case reposReady:
	case repoFailed:
		return step.err
	}
	return nil
}

// setupStarted shows the setup command in the transcript as a tool call nobody but the orchestrator
// made.
func (d *driver) setupStarted(item proto.Item) error {
	return d.record(&proto.EventItemStarted{Item: item})
}

// setupEnded says a setup that failed, and the session goes on: the agent can often work without
// it, or run it again itself.
func (d *driver) setupEnded(ended setupEnded) error {
	if err := d.record(&proto.EventItemCompleted{Item: ended.item}); err != nil {
		return err
	}
	if ended.failure == "" {
		return nil
	}
	return d.record(&proto.EventError{Message: ended.failure})
}

// prepareRepos makes the repos ready one after the other and reports each step. It ends at the
// first failure, or early when cancelled.
func (m *Manager) prepareRepos(plans []attachPlan) *job[prepared] {
	current := plans[0].repo.Name
	return startJob(m.background, func(stop context.Context, report func(prepared) bool) error {
		for _, plan := range plans {
			current = plan.repo.Name
			if err := stop.Err(); err != nil {
				return err
			}
			if err := m.prepareRepo(stop, plan, report); err != nil {
				return err
			}
		}
		return nil
	}, func(err error) prepared {
		if err != nil {
			return repoFailed{current, err}
		}
		return reposReady{}
	})
}

// prepareRepo makes one repo ready, then runs the setup of a worktree that is new. An error ends the
// preparation there: the repo failed, or nobody listens any more.
func (m *Manager) prepareRepo(stop context.Context, plan attachPlan, report func(prepared) bool) error {
	// Nothing stops halfway through a change of the user's repo.
	repo, fresh, err := m.attachRepo(context.WithoutCancel(stop), plan)
	if err != nil {
		return err
	}
	if !report(repoReady{repo}) {
		return context.Canceled
	}
	// Setup is for a worktree that was just made (design spec, section 3): one that was already
	// there has had it.
	if plan.repo.Setup == nil || !fresh {
		return nil
	}
	item := m.toolItem("setup", plan.repo.Name, *plan.repo.Setup)
	report(setupStarted{item})
	if !report(runSetup(stop, item, plan.repo.Name, repo.Path, *plan.repo.Setup, plan.setupLimit, nil)) {
		return context.Canceled
	}
	return nil
}

// runSetup runs the setup command of a repo in dir and ends its started item. live hears what the
// command prints as it prints it.
func runSetup(stop context.Context, item proto.Item, repo, dir, command string, limit time.Duration, live git.Live) setupEnded {
	output, failure := "", ""
	var ran git.SetupRun
	err := caught(func() (err error) {
		ran, err = git.RunSetup(stop, dir, command, limit, live)
		return core.GitFailure(err)
	})
	if err != nil {
		failure = fmt.Sprintf("could not be run: %v", err)
	} else {
		output, failure = ran.Output, setupFailure(ran, limit)
	}
	if failure != "" {
		return setupEnded{finished(item, output, true), "the setup command of " + repo + " " + failure}
	}
	return setupEnded{item: finished(item, output, false)}
}

// setupFailure is how a setup command failed; empty when it did not.
func setupFailure(run git.SetupRun, limit time.Duration) string {
	switch run.End {
	case git.TimedOut:
		return "was stopped: it ran longer than " + durationWords(limit)
	case git.Cancelled:
		return "was cancelled"
	case git.Exited:
	}
	if run.Status.Success() {
		return ""
	}
	return fmt.Sprintf("failed (%s)", run.Status)
}

// durationWords is a duration in its largest unit, as `600s` or `1.5s`.
func durationWords(limit time.Duration) string {
	for _, unit := range []struct {
		size time.Duration
		name string
	}{{time.Second, "s"}, {time.Millisecond, "ms"}, {time.Microsecond, "µs"}} {
		if limit >= unit.size {
			return strconv.FormatFloat(float64(limit)/float64(unit.size), 'f', -1, 64) + unit.name
		}
	}
	return strconv.FormatInt(int64(limit), 10) + "ns"
}

// toolItem is the tool item a command the orchestrator runs shows as, nobody's tool call: name is
// `setup` or `check`. Its id is new for every run.
func (m *Manager) toolItem(name, repo, command string) proto.Item {
	input, err := json.Marshal(struct {
		Command string `json:"command"`
		Repo    string `json:"repo"`
	}{command, repo}, jsontext.AllowInvalidUTF8(true))
	if err != nil {
		input = []byte("{}")
	}
	return proto.Item{
		ID:     name + "-" + m.ids.Next(),
		Status: proto.ItemStatusRunning,
		Content: &proto.ContentTool{
			Name:      name,
			ToolKind:  proto.ToolKindExecute,
			Title:     command,
			Input:     input,
			Locations: []string{},
		},
	}
}

// finished is the tool item of such a command as it ended, with what it printed. The started item
// is in the log's hands already: its content is not touched.
func finished(item proto.Item, output string, failed bool) proto.Item {
	item.Status = proto.ItemStatusCompleted
	if failed {
		item.Status = proto.ItemStatusFailed
	}
	if tool, ok := item.Content.(*proto.ContentTool); ok {
		ended := *tool
		ended.Locations = slices.Clone(tool.Locations)
		ended.Output = &output
		item.Content = &ended
	}
	return item
}

// attachRepo makes a worktree on the session's branch for a `write` repo, and takes the clone as it
// is for the others (design spec, section 3, "Repo set"). fresh is true when a worktree was made
// that was not there before.
func (m *Manager) attachRepo(ctx context.Context, plan attachPlan) (repo proto.SessionRepo, fresh bool, err error) {
	if err := m.refuseHeld(ctx, &plan.repo, plan.mode, plan.branch); err != nil {
		return repo, false, err
	}
	repo = proto.SessionRepo{
		ID:        m.ids.Next(),
		SessionID: plan.sessionID,
		RepoID:    plan.repo.ID,
		Name:      plan.repo.Name,
		Mode:      plan.mode,
		Path:      plan.repo.Path,
		Primary:   plan.primary,
	}
	if plan.mode == proto.RepoModeWrite {
		made, err := makeWorktree(ctx, plan)
		if err != nil {
			return repo, false, core.GitFailure(err)
		}
		repo.Path, repo.Branch, repo.BaseRef = made.Path, &made.Branch, &made.BaseRef
		return repo, made.Outcome != git.WorktreeAlreadyPresent, nil
	}
	commit, err := git.HeadCommit(ctx, plan.repo.Path)
	switch {
	case err == nil:
		repo.BaseRef = &commit
	case !isConflict(err):
		return repo, false, core.GitFailure(err)
	}
	// A clone without commits has nothing to measure changes against.
	return repo, false, nil
}

func makeWorktree(ctx context.Context, plan attachPlan) (git.Worktree, error) {
	clone := plan.repo.Path
	if plan.fetchLimit > 0 {
		if err := git.FetchBranch(ctx, clone, "origin", plan.branch, plan.fetchLimit); err != nil {
			return git.Worktree{}, err
		}
	}
	start, err := plan.start.commitIn(ctx, clone, plan.branch)
	if err != nil {
		return git.Worktree{}, err
	}
	// Inside the repo, kept out of git (workspace spec, section 2).
	target, err := git.SessionWorktreePath(clone, plan.folder)
	if err != nil {
		return git.Worktree{}, err
	}
	if err := git.PrepareWorktreesDir(ctx, clone); err != nil {
		return git.Worktree{}, err
	}
	return git.CreateWorktree(ctx, clone, target, plan.branch, start)
}

func isConflict(err error) bool {
	_, ok := errors.AsType[*git.ConflictError](err)
	return ok
}
