package manager

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"calin/internal/core"
	"calin/internal/core/workspace"
	"calin/internal/git"
	"calin/internal/proto"
	"calin/internal/workflow"
)

// worked is a step of a node's background work, for the driver to record.
//
//sumtype:decl
type worked interface{ worked() }

// checkStarted and checkEnded are a check command, as the tool item it shows as.
type (
	checkStarted struct{ item proto.Item }
	checkEnded   struct{ item proto.Item }
	checksDone   struct{ done *nodeDone }
)

// unexpectedEnd is why a node fails whose work died.
const unexpectedEnd = "the work ended unexpectedly"

// committed names the repos a commit was made in, or says why one failed.
type committed struct {
	repos   []string
	failure string
}

func (checkStarted) worked() {}
func (checkEnded) worked()   {}
func (checksDone) worked()   {}
func (committed) worked()    {}

// onWorked records a step of the active node's background work.
func (d *driver) onWorked(step worked) error {
	run := d.workflow.run
	switch step := step.(type) {
	case checkStarted, checkEnded:
		return d.checkStep(step, run.nodeEvent)
	case checksDone:
		run.done = step.done
	case committed:
		run.done = step.result(run.waits.nodeID())
	}
	return nil
}

// checkStep records what a check did: it shows in the transcript as a tool call nobody but the
// orchestrator made, like a setup command, under its node.
func (d *driver) checkStep(step worked, node *string) error {
	var body proto.EventBody
	switch step := step.(type) {
	case checkStarted:
		body = &proto.EventItemStarted{Item: step.item}
	case checkEnded:
		body = &proto.EventItemCompleted{Item: step.item}
	case checksDone, committed:
		return nil
	}
	_, err := d.append(byCalin(body, node))
	return err
}

// drainCheck kills the command of a check; its tool item still gets its end.
func (d *driver) drainCheck(run *run) error {
	if run.work == nil {
		return nil
	}
	run.work.cancel()
	grace, cancel := context.WithTimeout(d.ctx, stopGrace)
	defer cancel()
	for {
		step, found := within(grace, run.work.results)
		if !found {
			return nil
		}
		switch step.(type) {
		case checksDone, committed:
			return nil
		case checkStarted, checkEnded:
			if err := d.checkStep(step, run.nodeEvent); err != nil {
				return err
			}
		}
	}
}

// checkJob is one command of a check node.
type checkJob struct {
	repo, dir, command string
	// changed is set for a repo's own checks, which only run when the repo differs from its base.
	changed *checkBase
}

type checkBase struct{ base, branch string }

// beginCheck is a `check` node: its commands run one after the other, beside the driver.
func (d *driver) beginCheck(node *workflow.RunCheck) error {
	line := "the checks of each changed repository"
	if node.Check.Command != nil {
		line = core.Excerpt(*node.Check.Command)
	}
	if err := d.nodeStarted(node.Node, line); err != nil {
		return err
	}
	run := d.workflow.run
	plan := checkPlan{m: d.m, node: node.Node, limit: time.Duration(node.TimeoutSeconds) * time.Second}
	if node.Check.Command == nil {
		plan.jobs = d.repoCheckJobs()
	} else {
		job, why := d.commandJob(*node.Check.Command, node.Check.Repo)
		if why != "" {
			run.done = nodeLeft(node.Node, "fail", why).with("output", why)
			return nil
		}
		plan.jobs = []checkJob{job}
	}
	if d.m.capturesChecks(&d.setup) {
		plan.session = d.m.store.Home().SessionDir(d.id)
	}
	run.waits = checkWait{node.Node}
	run.work = startJob(d.m.background, plan.run, plan.ended)
	return nil
}

// commandJob is the one command of a check node, in the repo it names, else in the agent's working
// directory; or why it cannot run.
func (d *driver) commandJob(command string, repo *string) (job checkJob, why string) {
	if repo != nil {
		for _, attached := range d.repos {
			if attached.Name == *repo {
				return checkJob{repo: attached.Name, dir: attached.Path, command: command}, ""
			}
		}
		return checkJob{}, "no repository named " + *repo + " is attached to this session"
	}
	dir, err := workspace.WorkingDirectory(d.m.store.Home().WorkDir(d.id), d.repos)
	if err != nil {
		return checkJob{}, "the session has no directory to run the command in"
	}
	job = checkJob{dir: dir, command: command}
	if main := workspace.Primary(d.repos); main != nil {
		job.repo = main.Name
	}
	return job, ""
}

// repoCheckJobs are the checks each `write` repo declares.
func (d *driver) repoCheckJobs() []checkJob {
	var jobs []checkJob
	for _, repo := range d.repos {
		if repo.BaseRef == nil || repo.Branch == nil || repo.Mode != proto.RepoModeWrite {
			continue
		}
		declared := d.m.repos.Get(repo.RepoID)
		if declared == nil {
			continue
		}
		for _, command := range declared.Checks {
			jobs = append(jobs, checkJob{repo.Name, repo.Path, command, &checkBase{*repo.BaseRef, *repo.Branch}})
		}
	}
	return jobs
}

// checkPlan is all the background work of a check node.
type checkPlan struct {
	m    *Manager
	node string
	jobs []checkJob
	// limit is for all the commands together.
	limit time.Duration
	// session is the folder that keeps long outputs; empty when none does.
	session string
	// done is how the node ends, once the commands ran.
	done *nodeDone
}

// ended is the last word of the work: without a result the node fails.
func (p *checkPlan) ended(err error) worked {
	if err != nil {
		return checksDone{nodeLeft(p.node, "fail", unexpectedEnd)}
	}
	return checksDone{p.done}
}

// run runs the commands and reports each step. It ends at the first command that fails; the node's
// `output` is the last command's (workflows spec, section 3).
func (p *checkPlan) run(stop context.Context, report func(worked) bool) error {
	deadline := time.Now().Add(p.limit)
	differs := map[string]bool{}
	var last *checked
	ran := 0
	for _, job := range p.jobs {
		if job.changed != nil {
			if _, known := differs[job.repo]; !known {
				differs[job.repo] = job.differs(stop)
			}
			if !differs[job.repo] {
				continue
			}
		}
		if err := stop.Err(); err != nil {
			return err
		}
		last = p.check(stop, &job, time.Until(deadline), report)
		if last == nil {
			return errUnfinished
		}
		ran++
		if last.failure != "" {
			break
		}
	}
	p.done = last.result(p.node, ran)
	return nil
}

// differs is true when the repo of the job differs from its base. One git cannot answer for is
// checked rather than skipped.
func (j *checkJob) differs(ctx context.Context) bool {
	changes, err := git.Changes(ctx, j.dir, j.changed.base)
	if err != nil || len(changes) > 0 {
		return true
	}
	ahead, err := git.CommitsAhead(ctx, j.dir, j.changed.base, j.changed.branch)
	return err != nil || ahead > 0
}

// checked is what one command of a check left.
type checked struct {
	output   string
	exitCode *int
	// failure is why the node fails; empty when it does not.
	failure string
	// preview is what an agent is shown in place of a long output.
	preview *string
}

// check runs one command, its tool item started then ended. Nil once nobody listens any more or the
// check was called off.
func (p *checkPlan) check(stop context.Context, job *checkJob, left time.Duration, report func(worked) bool) *checked {
	item := p.m.toolItem("check", job.repo, job.command)
	if !report(checkStarted{item}) {
		return nil
	}
	run, preview, err := runCheck(stop, job.dir, job.command, left, p.session, item.ID)
	outcome := job.outcome(&run, err, p.limit)
	outcome.preview = preview
	// A broken byte is three once it is text: the end is cut again.
	outcome.output = tailOf(outcome.output, git.CheckOutputLimit)
	if !report(checkEnded{finished(item, outcome.output, outcome.failure != "")}) || stop.Err() != nil {
		return nil
	}
	return outcome
}

// outcome is what a command's run means for the node.
func (j *checkJob) outcome(run *git.CheckRun, err error, limit time.Duration) *checked {
	place := ""
	if j.repo != "" {
		place = " in " + j.repo
	}
	if err != nil {
		why := fmt.Sprintf("could not be run%s: %v (`%s`)", place, core.GitFailure(err), j.command)
		return &checked{output: why + "\n", failure: why}
	}
	switch run.End {
	case git.TimedOut:
		return timedOut(run.Output, place, j.command, limit)
	case git.Cancelled:
		return &checked{output: run.Output, failure: "was cancelled"}
	case git.Exited:
	}
	ended := &checked{output: run.Output}
	if code, exited := run.Status.Code(); exited {
		ended.exitCode = &code
	}
	if !run.Passed() {
		ended.failure = fmt.Sprintf("failed%s (%s): `%s`", place, exitHow(run), j.command)
	}
	return ended
}

// timedOut is a command stopped at the time limit: its output says so at its end.
func timedOut(output, place, command string, limit time.Duration) *checked {
	seconds := int(limit / time.Second)
	if output != "" && !strings.HasSuffix(output, "\n") {
		output += "\n"
	}
	return &checked{
		output:  output + fmt.Sprintf("[stopped: the check ran longer than %d s]\n", seconds),
		failure: fmt.Sprintf("timed out%s after %d s: `%s`", place, seconds, command),
	}
}

// result is that of the node whose last command this was, after that many; nil is a node that ran
// none.
func (c *checked) result(node string, ran int) *nodeDone {
	var done *nodeDone
	switch {
	case c == nil:
		return nodeLeft(node, "pass", "nothing to check")
	case c.failure != "":
		done = nodeLeft(node, "fail", core.Excerpt(c.failure))
	case ran == 1:
		done = nodeLeft(node, "pass", "passed")
	default:
		done = nodeLeft(node, "pass", fmt.Sprintf("%d commands passed", ran))
	}
	done.with("output", c.output)
	done.result.CheckPreview = c.preview
	if c.exitCode != nil {
		done.with("exit_code", strconv.Itoa(*c.exitCode))
	}
	return done
}
