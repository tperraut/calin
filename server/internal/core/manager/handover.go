package manager

import (
	"fmt"

	"calin/internal/agents"
	"calin/internal/core"
	"calin/internal/core/settings"
	"calin/internal/proto"
)

// leadMove is the runner and model a session's lead moves to between turns.
type leadMove struct {
	runner, model *string
	// why the lead moves is said in the transcript after "Handed over to …:".
	why string
	// said is the transcript's line in place of that, when the move says it in its own words.
	said string
}

func (m *leadMove) line(runner string) string {
	if m.said != "" {
		return m.said
	}
	return fmt.Sprintf("Handed over to `%s`%s: %s.", runner, modelSuffix(m.model), m.why)
}

func modelSuffix(model *string) string {
	if model == nil {
		return ""
	}
	return fmt.Sprintf(" · `%s`", *model)
}

// leadRunnerName is the runner name the lead runs under: the one a move named, else the session's
// runner. The two can differ: in dry run every name is the mock.
func (d *driver) leadRunnerName() string {
	if d.leadRunner != nil {
		return *d.leadRunner
	}
	return d.runnerID
}

// handOver puts the lead on the runner and model named before the turn that starts with text, and
// gives what that turn starts with. The same runner with another model keeps the conversation;
// another runner starts a new lead in the same worktrees, handed a summary.
func (d *driver) handOver(move *leadMove, text string) (string, error) {
	if move.model != nil {
		if err := settings.CheckModel(*move.model); err != nil {
			return "", conflict("%s", err)
		}
	}
	named := d.leadRunnerName()
	if move.runner != nil && *move.runner != named {
		runner := d.m.registry.Resolve(move.runner)
		if runner == nil {
			return "", conflict("runner %s is not available", *move.runner)
		}
		return d.changeRunner(runner, move, text)
	}
	if move.model == nil || samePtr(move.model, d.setup.Model) {
		return text, nil
	}
	if err := d.setModel(move.model); err != nil {
		return "", err
	}
	return text, d.say(move.line(named))
}

func (d *driver) changeRunner(runner agents.Runner, move *leadMove, text string) (string, error) {
	before := d.leadRunnerName()
	if d.setup.Model != nil {
		before += " · " + *d.setup.Model
	}
	first := d.lead == nil
	if _, err := d.newLead(nil); err != nil {
		return "", err
	}
	d.runnerID, d.runner, d.leadRunner = runner.ID(), runner, move.runner
	if err := d.setModel(move.model); err != nil {
		return "", err
	}
	if first {
		return text, nil
	}
	if err := d.say(move.line(*move.runner)); err != nil {
		return "", err
	}
	return handoff(d.task(), before, d.child.lastText, text), nil
}

// newLead ends the lead, so that the next start is a new one. With a checkpoint it is false, and
// the lead stays, when the session is no longer at that checkpoint.
func (d *driver) newLead(checkpoint *uint64) (bool, error) {
	if err := d.stopAgent(); err != nil {
		return false, err
	}
	if err := d.dropAgent(); err != nil {
		return false, err
	}
	if checkpoint != nil && !d.isAtCheckpoint(*checkpoint) {
		return false, nil
	}
	if _, err := d.setAgentStatus(proto.AgentStatusDone); err != nil {
		return false, err
	}
	if checkpoint != nil {
		d.previousLead = d.lead
	}
	d.lead = nil
	d.workflow.forgetReservedLead()
	return true, nil
}

// handoff is what a new lead is told first: what the session is about and where the work stands,
// then what to do now.
func handoff(task, before string, last *string, text string) string {
	said := ""
	if last != nil {
		said = "\n\nIts last message:\n\n" + *last
	}
	return fmt.Sprintf("You take over this session from another agent (%s). The work so far is in your working directory, on the session branch: read `git status` and `git log` before you change anything.\n\nThe session's task:\n\n%s%s\n\nNow:\n\n%s", before, task, said, text)
}

// setModel is the lead's model from its next turn on.
func (d *driver) setModel(model *string) error {
	if samePtr(d.setup.Model, model) {
		return nil
	}
	if _, err := d.append(d.byLead(&proto.EventModelChanged{Model: core.ClonePtr(model)}, nil)); err != nil {
		return err
	}
	if err := d.expireCompaction(); err != nil {
		return err
	}
	d.setup.Model = model
	if !d.turn.running || !d.agent.takesInput || len(d.inbox.pending) == 0 {
		return nil
	}
	if until, waits := d.inputWait(); waits {
		return d.notePending(until)
	}
	return d.handWaiting()
}

func (d *driver) setEffort(effort *proto.Effort) error {
	if samePtr(d.setup.Effort, effort) {
		return nil
	}
	_, err := d.append(d.byLead(&proto.EventEffortChanged{Effort: effort}, nil))
	if err == nil {
		d.setup.Effort = effort
	}
	return err
}

// setAdvisor is the lead's advisor from its next start on: a running agent keeps what it started
// with.
func (d *driver) setAdvisor(enabled bool) error {
	if d.advisor == enabled {
		return nil
	}
	_, err := d.append(byCalin(&proto.EventAdvisorChanged{Enabled: enabled}, nil))
	if err == nil {
		d.advisor = enabled
	}
	return err
}
