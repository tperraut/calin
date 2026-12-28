package manager

import "calin/internal/proto"

// workflowState is the workflow run of a session. CreateSession refuses a workflow until runs are
// ported, so no session has one: every answer here is that of a session without a run. The port of
// `driver/run.rs` and `work_budget.rs` replaces this file.
type workflowState struct {
	// reservedLead is the id kept for the next lead; empty when none is.
	reservedLead string
}

// results are the steps the run's background work reports, each to be recorded by the driver.
func (workflowState) results() <-chan func(*driver) error { return nil }

func (workflowState) idle() bool { return true }

func (workflowState) abort() {}

func (workflowState) isRunning() bool { return false }

// toStart is true for a session whose workflow did not start yet.
func (workflowState) toStart() bool { return false }

// holdsLead is true while a node that is not the lead's holds what waits for it.
func (workflowState) holdsLead() bool { return false }

// takeFlush is true once after a run ended with messages waiting behind it.
func (workflowState) takeFlush() bool { return false }

// reserveLead is the id the next lead gets: a run may have fixed it before that agent starts.
func (w *workflowState) reserveLead(next func() string) string {
	if w.reservedLead == "" {
		w.reservedLead = next()
	}
	return w.reservedLead
}

func (w *workflowState) forgetReservedLead() { w.reservedLead = "" }

// leadSaid and captureLead keep the lead's result for its node.
func (workflowState) leadSaid(string) {}

func (workflowState) captureLead(bool) {}

// awaits is true for a child that a node dispatched, whose report is that node's result.
func (workflowState) awaits(string) bool { return false }

// checkAnswer refuses an answer a gate cannot take.
func (workflowState) checkAnswer(_, _ string) error { return nil }

// answered is true when the question was a node's, which took the answer.
func (workflowState) answered(_, _ string, _ *string) bool { return false }

// startRun starts the session's workflow with the input.
func (d *driver) startRun(input) error { return d.fail(notPorted("running a workflow").Error()) }

// leadRested ends the lead's node.
func (d *driver) leadRested() error { return d.fail(notPorted("running a workflow").Error()) }

// childEnded gives a node the result of the child it dispatched.
func (d *driver) childEnded(_, _ string, _ childEnd) error { return notPorted("running a workflow") }

// advanceRun goes on from whatever the last step ended of the run.
func (d *driver) advanceRun() error { return nil }

// spent checks the budget of the run, here and in the session that dispatched this one.
func (d *driver) spent(*proto.EventUsage) error { return nil }

// runShipped gives the run the end of the ship its node started. True when a run took it.
//
//lint:ignore U1000 the port of `delivery.rs` calls it
func (d *driver) runShipped() bool { return false }
