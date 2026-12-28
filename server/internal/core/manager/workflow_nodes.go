package manager

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"calin/internal/core"
	"calin/internal/core/briefing"
	"calin/internal/core/store"
	"calin/internal/git"
	"calin/internal/proto"
	"calin/internal/workflow"
)

// The two answers a gate takes (the "gate" semantics in `calin-proto/src/api.rs`).
const (
	gateApprove = "approve"
	gateReject  = "reject"
)

// beginLead is an `agent` node: a turn of the lead on the node's prompt.
func (d *driver) beginLead(node *workflow.RunAgent) error {
	if err := d.nodeStarted(node.Node, core.Excerpt(node.Prompt)); err != nil {
		return err
	}
	run := d.workflow.run
	if isBlank(node.Prompt) {
		run.done = nodeLeft(node.Node, "failed", "the prompt is empty")
		return nil
	}
	// The text that starts this turn is the workflow's, not the user's: it is on record as text
	// nobody said, under the node that says it.
	shown := &proto.EventItemCompleted{Item: proto.Item{
		ID:      "workflow-" + d.m.ids.Next(),
		Status:  proto.ItemStatusCompleted,
		Content: &proto.ContentText{Text: node.Prompt},
	}}
	if _, err := d.append(byCalin(shown, run.nodeEvent)); err != nil {
		return err
	}
	// Only the agent is told about the branches: the transcript keeps the node's own prompt.
	text := briefing.WithNotes(run.notes, node.Prompt)
	run.notes = nil
	text, err := d.handOver(&leadMove{runner: node.Runner, model: node.Model, why: "workflow step `" + node.Node + "`"}, text)
	if core.IsKind(err, core.Conflict) {
		run.done = nodeLeft(node.Node, "failed", err.Error())
		return nil
	}
	if err != nil {
		return err
	}
	run.waits = &leadWait{node: node.Node, verdicts: node.Verdicts}
	return d.beginTurn(input{text, *run.nodeEvent})
}

// openLeadNode is the node the lead works on while its result is open.
func (w *workflowState) openLeadNode() *leadWait {
	if w.run == nil {
		return nil
	}
	if waits, ok := w.run.waits.(*leadWait); ok && waits.captured == nil {
		return waits
	}
	return nil
}

// leadSaid keeps the lead's newest text while its node's result is open.
func (w *workflowState) leadSaid(text string) {
	if waits := w.openLeadNode(); waits != nil {
		waits.said = text
	}
}

// captureLead follows the end of the lead's turn: it fixes the result of the node the lead works on,
// unless that is fixed already. A turn that ends on a question of the agent's own goes on with the
// answer, so it fixes nothing.
func (d *driver) captureLead(interrupted bool) {
	waits := d.workflow.openLeadNode()
	switch {
	case waits == nil:
	case interrupted:
		waits.captured = nodeLeft(waits.node, "failed", "interrupted")
	case d.question == nil:
		waits.captured = agentResult(waits.node, waits.verdicts, waits.said)
	}
}

// leadRested is for a lead with nothing left to do: the node it worked on is over.
func (d *driver) leadRested() {
	d.captureLead(false)
	if waits, ok := d.workflow.run.waits.(*leadWait); ok && waits.captured != nil {
		d.workflow.run.done = waits.captured
	}
}

// leadLost is for a lead that failed during a run: the agent is closed as failed, and the node it
// worked on leaves through `failed` (workflows spec, section 3). The session goes on; the next lead
// turn starts the agent again.
func (d *driver) leadLost(message string) error {
	followed := d.turnTracker()
	defer followed.release()
	if err := d.dropAgent(); err != nil {
		return err
	}
	d.abortAttaching()
	d.forgetTurn()
	if err := d.expirePermissions(); err != nil {
		return err
	}
	// Its own question goes with it; a gate is the workflow's and stays.
	if d.question != nil && d.question.AgentID != nil {
		if err := d.expireQuestion(); err != nil {
			return err
		}
	}
	if err := d.recordError(message); err != nil {
		return err
	}
	if err := d.closeAgents(&followed, proto.AgentStatusFailed, proto.AgentStatusFailed); err != nil {
		return err
	}
	if waits, ok := d.workflow.run.waits.(*leadWait); ok {
		// A result fixed before the agent died stands: it died on a later turn, on something the user
		// sent.
		if waits.captured == nil {
			waits.captured = nodeLeft(waits.node, "failed", core.Excerpt(message))
		}
		d.workflow.run.done = waits.captured
	}
	return nil
}

// childBrief is what a node asks a child session to do.
type childBrief struct {
	label, title, prompt string
	repos                []string
	runner, model        *string
}

// beginFresh is an `agent` node with `fresh: true`: one child session on its prompt.
func (d *driver) beginFresh(node *workflow.RunAgent) error {
	one := childBrief{label: node.Node, title: node.Node, prompt: node.Prompt, runner: node.Runner, model: node.Model}
	return d.beginChildren(&childrenWait{node: node.Node, verdicts: node.Verdicts}, core.Excerpt(node.Prompt), []childBrief{one})
}

// beginParallel is a `parallel` node: one child session per branch.
func (d *driver) beginParallel(node *workflow.StartParallel) error {
	briefs := make([]childBrief, len(node.Branches))
	for i, branch := range node.Branches {
		briefs[i] = childBrief{label: branch.ID, title: node.Node + ": " + branch.ID, prompt: branch.Prompt, repos: branch.Repos}
	}
	return d.beginChildren(&childrenWait{node: node.Node, parallel: true}, fmt.Sprintf("%d branches", len(briefs)), briefs)
}

// beginChildren starts one child session per brief, through the same dispatch an agent's tool uses.
func (d *driver) beginChildren(waits *childrenWait, line string, briefs []childBrief) error {
	if err := d.nodeStarted(waits.node, line); err != nil {
		return err
	}
	run := d.workflow.run
	agentID := d.leadAgentID()
	for _, one := range briefs {
		child, err := d.dispatchBrief(agentID, &one, run.nodeEvent)
		if isRefusal(err) {
			// The node fails as a whole: what it already started has nobody left to report to.
			started := make([]string, len(waits.children))
			for i, child := range waits.children {
				started[i] = child.sessionID
			}
			d.stopChildren(started)
			why := fmt.Sprintf("could not dispatch %s: %v", one.label, err)
			run.done = nodeLeft(waits.node, "failed", core.Excerpt(why)).with("summary", why)
			return nil
		}
		if err != nil {
			return err
		}
		if d.workflow.children == nil {
			d.workflow.children = map[string]bool{}
		}
		d.workflow.children[child] = true
		waits.children = append(waits.children, childWait{sessionID: child, label: one.label})
	}
	run.waits = waits
	return nil
}

func (d *driver) dispatchBrief(agentID string, one *childBrief, cause *string) (string, error) {
	if isBlank(one.prompt) {
		return "", invalid("the prompt is empty")
	}
	child, err := d.dispatch(agentID, &childOrder{
		title:  one.title,
		brief:  strings.TrimSpace(one.prompt),
		repos:  one.repos,
		choice: choice{runner: one.runner, model: one.model},
		cause:  cause,
	})
	if err != nil {
		return "", err
	}
	return child.Session.ID, nil
}

// stopChildren stops child sessions nobody waits for any more, without waiting for them: a child
// being stopped may be writing to this session.
func (d *driver) stopChildren(children []string) {
	for _, child := range children {
		d.m.background.start(func(ctx context.Context) {
			err := d.m.Stop(ctx, child)
			// A conflict: it ended on its own meanwhile.
			if err != nil && !core.IsKind(err, core.Conflict) && !errors.Is(err, context.Canceled) {
				slog.Warn("could not stop a workflow's child session", "session", child, "err", err)
			}
		})
	}
}

// childEnded takes the report of a child session a node dispatched: it rested, failed or was
// stopped. Once every child of the node has reported, the node is over.
func (d *driver) childEnded(sessionID, body string, ended childEnd) {
	run := d.workflow.run
	if run == nil {
		return
	}
	waits, ok := run.waits.(*childrenWait)
	if !ok || !waits.keep(sessionID, childReport{body, ended}) {
		return
	}
	run.waits = nil
	if note := briefing.WorkflowChildrenNote(waits.node, d.childrenWorked(waits.children)); note != nil {
		run.notes = append(run.notes, *note)
	}
	run.done = waits.result()
}

// childrenWorked is what the lead is told of the children's work: it stays on their own branches.
func (d *driver) childrenWorked(children []childWait) []briefing.WorkflowChild {
	worked := make([]briefing.WorkflowChild, len(children))
	for i, child := range children {
		worked[i] = briefing.WorkflowChild{Label: child.label, Failed: child.report.ended == childFailed}
		detail, err := d.m.store.Session(d.ctx, child.sessionID)
		if err != nil {
			continue
		}
		for _, repo := range detail.Repos {
			if repo.Branch != nil {
				worked[i].Branches = append(worked[i].Branches, [2]string{repo.Name, *repo.Branch})
			}
		}
	}
	return worked
}

// beginCommit is a `commit` node: what is uncommitted in every `write` repo.
func (d *driver) beginCommit(node *workflow.Commit) error {
	if err := d.nodeStarted(node.Node, core.Excerpt(node.Message)); err != nil {
		return err
	}
	var repos []proto.SessionRepo
	for _, repo := range d.repos {
		if repo.Mode == proto.RepoModeWrite {
			repos = append(repos, repo)
		}
	}
	limit := d.m.config.CommitTimeout
	d.workflow.run.waits = commitWait{node.Node}
	var made []string
	d.workflow.run.work = startJob(d.m.background, func(stop context.Context, _ func(worked) bool) error {
		// Nothing stops halfway through a change of the user's repos.
		kept := context.WithoutCancel(stop)
		for _, repo := range repos {
			commit, err := git.CommitAll(kept, repo.Path, node.Message, limit)
			if err != nil {
				return commitFailure{repo.Name, err}
			}
			if commit != "" {
				made = append(made, repo.Name)
			}
		}
		return nil
	}, func(err error) worked {
		if failed, ok := errors.AsType[commitFailure](err); ok {
			return committed{failure: failed.Error()}
		}
		if err != nil {
			return committed{failure: unexpectedEnd}
		}
		return committed{repos: made}
	})
	return nil
}

// commitFailure is a repo git could not commit in.
type commitFailure struct {
	repo string
	err  error
}

func (f commitFailure) Error() string { return fmt.Sprintf("%s: %v", f.repo, f.err) }

func (c committed) result(node string) *nodeDone {
	switch {
	case c.failure != "":
		return nodeLeft(node, "failed", core.Excerpt(c.failure))
	case len(c.repos) == 0:
		return nodeLeft(node, "nothing", "nothing to commit")
	default:
		return nodeLeft(node, "done", "committed in "+strings.Join(c.repos, ", "))
	}
}

// beginShipNode is a `ship` node: the session's pull requests, as the Ship action opens them.
func (d *driver) beginShipNode(node *workflow.Ship) error {
	// It names a commit and a pull request: one line, whatever the template made of it.
	var title *string
	line := "Open pull requests"
	if node.Title != nil {
		line = firstLine(*node.Title)
		title = &line
	}
	if err := d.nodeStarted(node.Node, line); err != nil {
		return err
	}
	run := d.workflow.run
	if problem := d.m.githubProblem(d.ctx, true); problem != "" {
		run.done = nodeLeft(node.Node, "failed", "pull requests cannot be opened: "+problem)
		return nil
	}
	if d.shipping.isShipping() {
		run.done = nodeLeft(node.Node, "failed", "the session is already being shipped")
		return nil
	}
	d.startShip(title, nil, node.Draft)
	run.waits = shipWait{node.Node}
	return nil
}

// firstLine is the first line that says something, or what a pull request is called without one.
func firstLine(title string) string {
	for line := range strings.Lines(title) {
		if line = strings.TrimSpace(line); line != "" {
			return line
		}
	}
	return "Calin session"
}

// runShipped follows the end of a ship, which has attempted every repo. True when a node had started
// it, and took the result.
func (d *driver) runShipped() bool {
	run := d.workflow.run
	if run == nil {
		return false
	}
	waits, ok := run.waits.(shipWait)
	if !ok {
		return false
	}
	if len(d.pullRequests) == 0 {
		run.done = nodeLeft(waits.node, "failed", "no pull request was opened")
		return true
	}
	run.shipped = true
	urls := make([]string, len(d.pullRequests))
	for i, pull := range d.pullRequests {
		urls[i] = pull.URL
	}
	count := "1 pull request"
	if len(urls) != 1 {
		count = fmt.Sprintf("%d pull requests", len(urls))
	}
	run.done = nodeLeft(waits.node, "done", count).with("urls", strings.Join(urls, "\n"))
	return true
}

// beginQuestion is a `gate` or an `ask` node: a question of the workflow's own, through what an
// agent's question goes through. The session waits.
func (d *driver) beginQuestion(node string, question proto.Question) error {
	if err := d.nodeStarted(node, core.Excerpt(question.Text)); err != nil {
		return err
	}
	run := d.workflow.run
	question.ID = d.m.ids.Next()
	asked, err := d.append(byCalin(&proto.EventQuestionAsked{Question: question}, run.nodeEvent))
	if err != nil {
		return err
	}
	d.question = &store.OpenQuestion{SessionID: d.id, QuestionID: question.ID, EventID: asked.ID}
	run.waits = answerWait{node, question.ID, question.Gate}
	if question.Gate {
		return d.waitForUser(store.WaitingAtGate)
	}
	return d.waitForUser(store.WaitingForAnswer)
}

// asked is the question of the active node, when it is that one.
func (w *workflowState) asked(questionID string) (answerWait, bool) {
	if w.run == nil {
		return answerWait{}, false
	}
	waits, ok := w.run.waits.(answerWait)
	return waits, ok && waits.questionID == questionID
}

// checkAnswer refuses an answer a gate cannot take (the "gate" semantics in
// `calin-proto/src/api.rs`). Any other question takes any answer.
func (w *workflowState) checkAnswer(questionID, answer string) error {
	if waits, ok := w.asked(questionID); !ok || !waits.gate || answer == gateApprove || answer == gateReject {
		return nil
	}
	return invalid("a gate is answered with `%s` or `%s`, not with `%s`", gateApprove, gateReject, answer)
}

// answered takes the user's answer to a question of the run's own, and is true then: the answer is
// the node's result, and nothing for the lead agent.
func (w *workflowState) answered(questionID, answer string, comment *string) bool {
	waits, ok := w.asked(questionID)
	if !ok {
		return false
	}
	if !waits.gate {
		w.run.done = nodeLeft(waits.node, "answered", core.Excerpt(answer)).with("answer", answer)
		return true
	}
	said, line := strings.TrimSpace(orEmpty(comment)), answer
	if said != "" {
		line += ": " + core.Excerpt(said)
	}
	w.run.done = nodeLeft(waits.node, answer, line).with("comment", said)
	return true
}
