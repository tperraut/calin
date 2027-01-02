package manager

import (
	"cmp"
	"reflect"
	"slices"
	"strings"
	"time"

	"calin/internal/proto"
)

// idleInput is a message that arrived while the lead rested, and what may become of the lead for
// it: after a long rest a fresh conversation, started on a checkpoint, costs less than the old one.
type idleInput struct {
	policy IdleHandoff
	// offer is true when the user is to choose first.
	offer  bool
	resume bool
}

func idlePolicy(configured *IdleHandoff, mode *proto.IdleMode) *IdleHandoff {
	if mode == nil {
		return configured
	}
	if *mode == proto.IdleModeOff {
		return nil
	}
	policy := DefaultIdleHandoff()
	if configured != nil {
		policy = *configured
	}
	policy.ObserveOnly = *mode == proto.IdleModeObserve
	return &policy
}

// resumeText is what follows `/resume ` in a message that asks for the old conversation.
func resumeText(message string) (string, bool) {
	body, asked := strings.CutPrefix(message, "/resume ")
	return body, asked && !isBlank(body)
}

// startModel is the model the next lead starts on.
func (d *driver) startModel() *string {
	if d.setup.Model == nil && d.previousLead != nil {
		return d.previousLead.model
	}
	return d.setup.Model
}

// atCleanBoundary is true when the lead rests and nothing is on its way.
func (d *driver) atCleanBoundary() bool {
	return d.id == d.rootSessionID && atRest(d.status) && d.isIdle() && !d.restartNeeded() &&
		len(d.inbox.notes) == 0 && d.commands.isEmpty()
}

// isIdle is true while the lead does nothing, nothing is about to make it, and no agent it started
// runs.
func (d *driver) isIdle() bool {
	return !d.defersInput() && !d.waitsOnUser() && !d.isTransitioning() && !d.hasWaitingInput() &&
		len(d.agent.subagents) == 0
}

func (d *driver) isTransitioning() bool {
	return d.compaction.pending() || d.overload.pending != nil || d.turn.limitHit != nil ||
		d.inbox.first(inputHeld) != nil || d.workflow.isRunning() || d.workflow.toStart() ||
		d.attach.current != nil
}

// hasWaitingInput does not count the input whose turn is about to begin.
func (d *driver) hasWaitingInput() bool {
	return len(d.requests) > 0 ||
		slices.ContainsFunc(d.inbox.inputs, func(one *input) bool { return !samePtr(&one.cause, d.turn.cause) })
}

// isAtCheckpoint is true while the session is as it was at that event, at rest and unarchived.
func (d *driver) isAtCheckpoint(seq uint64) bool {
	if d.headSeq != seq || !d.atCleanBoundary() {
		return false
	}
	detail, err := d.m.store.Session(d.ctx, d.id)
	return err == nil && detail.Session.HeadSeq == seq && !detail.Session.Archived &&
		detail.Session.Attention != nil &&
		(*detail.Session.Attention == proto.AttentionReview || *detail.Session.Attention == proto.AttentionDone) &&
		sameRepos(detail.Repos, d.repos)
}

func sameRepos(a, b []proto.SessionRepo) bool {
	return len(a) == len(b) && (len(a) == 0 || reflect.DeepEqual(a, b))
}

// arrival is the message as the idle hand-off sees it; nil when it does not apply.
func (d *driver) arrival(message string, choice proto.IdleChoice) (*idleInput, error) {
	fresh, isFresh := choice.(*proto.IdleFresh)
	resume, isResume := choice.(*proto.IdleResume)
	if isFresh && !d.isAtCheckpoint(fresh.Seq) || isResume && !d.isAtCheckpoint(resume.Seq) {
		return nil, conflict("The task changed. Send your message again.")
	}
	if d.id != d.rootSessionID {
		return nil, nil
	}
	mode := d.m.settings.TaskPreferences(d.setup.TaskPreferences).IdleHandoff
	policy := idlePolicy(d.m.config.IdleHandoff, mode)
	if policy == nil {
		return nil, nil
	}
	asks := mode != nil && *mode == proto.IdleModeAsk
	_, checks := choice.(*proto.IdleCheck)
	_, forced := resumeText(message)
	return &idleInput{
		policy: *policy,
		offer:  asks && checks && !forced && d.canOffer(policy),
		resume: isResume || asks && !isFresh,
	}, nil
}

func (d *driver) canOffer(policy *IdleHandoff) bool {
	if d.lead == nil || !d.atCleanBoundary() || !d.m.queue.available(d.id) {
		return false
	}
	now := nowMS()
	known := &d.lead.idleReadings
	if !known.missedEvents && known.idle != nil && !policy.isIdleEnough(now-*known.idle) {
		return false
	}
	history, err := d.readHistory(d.headSeq)
	if err != nil {
		return false
	}
	var gap *int64
	if history.readings.idle != nil {
		gap = new(now - *history.readings.idle)
	}
	if policy.refuses(gap, history.readings.tokens) != nil {
		return false
	}
	_, reason := history.finish(d.lead)
	return reason == nil && d.isAtCheckpoint(d.headSeq)
}

const (
	noHandoff    = "[Calin] No complete handoff is available. Review the current code and git history before continuing."
	originalTask = " Original task for context only: "
)

// recoverConversation notes, for a lead without a conversation in an unarchived session, where the
// work stood.
func (d *driver) recoverConversation() {
	if d.agent.handle != nil || d.lead != nil && d.lead.nativeSessionID != nil {
		return
	}
	history, err := d.readHistory(d.headSeq)
	if err != nil || !history.unarchived {
		return
	}
	budget := checkpointLimit - 2
	for _, note := range d.inbox.notes {
		budget -= len(note) + 1
	}
	budget = max(budget, 0)
	if d.lead != nil && !d.lead.lastTurnInterrupted {
		if checkpoint, reason := history.checkpoint(); reason == nil && len(checkpoint) <= budget {
			d.inbox.notes = append(d.inbox.notes, checkpoint)
			return
		}
	}
	if budget < len(noHandoff) {
		return
	}
	note := noHandoff
	if task, reason := quoteSafely(d.prompt, max(budget-len(noHandoff)-len(originalTask), 0)); reason == nil {
		note += originalTask + task
	}
	d.inbox.notes = append(d.inbox.notes, note)
}

func (d *driver) readHistory(through uint64) (*history, error) {
	leadID := orEmpty(d.leadID())
	read := newHistory()
	if d.setup.Context != nil {
		read.add("Task context", d.id, *d.setup.Context)
	}
	for _, repo := range d.repos {
		read.add("Repo", repo.ID, repo.Name)
	}
	err := d.m.store.FoldLog(d.id, d.headSeq, func(event *proto.Event) {
		read.readings.apply(event, leadID)
		if event.Seq <= through {
			read.apply(event, leadID)
		}
	})
	return read, err
}

// idleReturn is what the turn on that message starts with: the message alone, or after a
// checkpoint when a fresh conversation takes over.
func (d *driver) idleReturn(message string) (string, error) {
	arrived := d.idleInput
	d.idleInput = nil
	if arrived == nil || d.lead == nil || d.turn.cause == nil || !d.atCleanBoundary() {
		return message, nil
	}
	seq := d.headSeq
	readings := &d.lead.idleReadings
	var read *history
	if input := readings.returned(*d.turn.cause); input == nil || input.idleMS == nil || arrived.policy.isIdleEnough(*input.idleMS) {
		var err error
		if read, err = d.readHistory(max(seq, 1) - 1); err != nil {
			return message, nil
		}
		readings = &read.readings
	}
	input := readings.returned(*d.turn.cause)
	if input == nil {
		return message, nil
	}
	returned := &proto.EventIdleReturn{IdleMS: input.idleMS, UsedTokens: readings.tokens}
	checkpoint, reason := d.checkpointFor(&arrived.policy, input, readings.tokens, read)
	if reason == nil {
		returned.CheckpointBytes = new(uint32(len(checkpoint)))
		var err error
		if reason, err = d.startFresh(arrived, input, seq); err != nil {
			return "", err
		}
	}
	returned.Reason = reason
	returned.Fresh = reason == nil
	returned.Eligible = reason == nil || *reason == proto.IdleResumeReasonObserveOnly || *reason == proto.IdleResumeReasonResumeRequested
	if err := d.record(returned); err != nil {
		return "", err
	}
	if returned.Fresh {
		return checkpoint + message, nil
	}
	return message, nil
}

func (d *driver) checkpointFor(policy *IdleHandoff, input *arrived, tokens *uint64, read *history) (string, *proto.IdleResumeReason) {
	if reason := policy.refuses(input.idleMS, tokens); reason != nil {
		return "", reason
	}
	if read == nil {
		return "", new(proto.IdleResumeReasonIncompleteHistory)
	}
	return read.finish(d.lead)
}

// startFresh ends the lead's conversation, unless something speaks for keeping it: then it says
// what.
func (d *driver) startFresh(wanted *idleInput, input *arrived, seq uint64) (*proto.IdleResumeReason, error) {
	switch {
	case !d.isAtCheckpoint(seq):
		return new(proto.IdleResumeReasonStale), nil
	case wanted.policy.ObserveOnly:
		return new(proto.IdleResumeReasonObserveOnly), nil
	case input.forced || wanted.resume:
		return new(proto.IdleResumeReasonResumeRequested), nil
	}
	started, err := d.newLead(&seq)
	if err != nil || started {
		return nil, err
	}
	return new(proto.IdleResumeReasonStale), nil
}

// freshConversation follows the conversation the replacement of a rested lead started.
func (d *driver) freshConversation(id string, model *string) error {
	if isBlank(id) || samePtr(d.previousLead.nativeSessionID, &id) {
		return d.fail("The runner did not start a fresh conversation.")
	}
	if model == nil {
		model = d.startModel()
	}
	if err := d.recordLead(d.leadAgentID(), model, &id); err != nil {
		return err
	}
	d.previousLead = nil
	return d.say("Started a fresh conversation after idle time. The previous conversation stays in Flow.")
}

// message takes what the user sent: it is recorded and handed on. The offer, when there is one,
// asks the user to choose first; nothing is recorded then.
func (d *driver) message(said string, attachments []proto.Attachment, choice proto.IdleChoice) (*proto.IdleOffer, error) {
	if d.archived {
		return nil, archivedError()
	}
	if err := d.readBelowArchived(); err != nil || d.belowArchived {
		return nil, cmp.Or(err, belowArchivedError())
	}
	arrived, err := d.arrival(said, choice)
	if err != nil {
		return nil, err
	}
	if arrived != nil && arrived.offer {
		return &proto.IdleOffer{AfterSeq: d.headSeq}, nil
	}
	if len(attachments) > 0 {
		if err := d.m.attachments.Take(d.id, attachments); err != nil {
			return nil, err
		}
	}
	d.m.disarmAutoResume(d.id)
	// A worktree deleted by the clean-up comes back for the turn.
	if err := d.restoreMissing(); err != nil {
		return nil, err
	}
	d.recoverConversation()
	body := said
	if arrived != nil && !arrived.policy.ObserveOnly {
		if rest, asked := resumeText(said); asked {
			body = rest
		}
	}
	sent, err := d.append(byCalin(&proto.EventUserMessage{Text: said, Attachments: attachments}, nil))
	if err != nil {
		return nil, err
	}
	d.idleInput = arrived
	defer func() { d.idleInput = nil }()
	return nil, d.handOn(newInput(d.withAttachments(body, attachments), sent.ID))
}

// refuses says why a lead that rested that long, with that much in its context, keeps its
// conversation.
func (p *IdleHandoff) refuses(idleMS *int64, tokens *uint64) *proto.IdleResumeReason {
	switch {
	case idleMS == nil:
		return new(proto.IdleResumeReasonStale)
	case !p.isIdleEnough(*idleMS):
		return new(proto.IdleResumeReasonRecent)
	case tokens == nil:
		return new(proto.IdleResumeReasonMissingContext)
	case *tokens < p.MinTokens:
		return new(proto.IdleResumeReasonSmallContext)
	default:
		return nil
	}
}

func (p *IdleHandoff) isIdleEnough(ms int64) bool { return ms >= int64(p.MinIdle/time.Millisecond) }

// idleReadings are what the log says of the lead's rest: since when, how full its context is, and
// the message that ended it.
type idleReadings struct {
	missedEvents bool
	idle         *int64
	tokens       *uint64
	input        *arrived
}

type arrived struct {
	id     string
	idleMS *int64
	forced bool
}

func (r *idleReadings) returned(cause string) *arrived {
	if r.input == nil || r.missedEvents || r.input.id != cause {
		return nil
	}
	return r.input
}

func (r *idleReadings) observe(event *proto.Event, leadID string, head uint64) {
	r.missedEvents = r.missedEvents || event.Seq != head+1
	r.apply(event, leadID)
}

func (r *idleReadings) apply(event *proto.Event, leadID string) {
	r.input = nil
	switch body := event.Body.(type) {
	case *proto.EventUserMessage:
		var gap *int64
		if r.idle != nil && event.TS >= *r.idle {
			gap = new(event.TS - *r.idle)
		}
		r.idle = nil
		_, forced := resumeText(body.Text)
		r.input = &arrived{event.ID, gap, forced}
		return
	case *proto.EventCompaction:
		if emptiesContext(body.Action) {
			r.tokens = nil
			return
		}
	case *proto.EventModelChanged, *proto.EventEffortChanged, *proto.EventAdvisorChanged,
		*proto.EventWorkflowStarted, *proto.EventWorkflowFinished, *proto.EventWorkflowNode,
		*proto.EventRepoAttached, *proto.EventWorktreeRestored, *proto.EventWorktreeRemoved,
		*proto.EventTodoChanged, *proto.EventStepsSet, *proto.EventMessageReceived,
		*proto.EventQuestionAsked, *proto.EventQuestionAnswered, *proto.EventInputQueued:
		r.idle = nil
		return
	case *proto.EventFileChanged:
		if event.AgentID == nil {
			r.idle = nil
			return
		}
	case *proto.EventAgentSession, *proto.EventAgentSpawned, *proto.EventAgentStatus,
		*proto.EventAttachmentsDeleted, *proto.EventAutoResumeArmed, *proto.EventAutoResumeChanged,
		*proto.EventBranchDeleted, *proto.EventBuildFoldersFreed, *proto.EventContextUsage,
		*proto.EventError, *proto.EventIdleReturn, *proto.EventIgnored, *proto.EventInputHanded,
		*proto.EventInputWithdrawn, *proto.EventItemCompleted, *proto.EventItemDelta,
		*proto.EventItemStarted, *proto.EventLimits, *proto.EventMessageSent,
		*proto.EventPermissionRequested, *proto.EventPermissionResolved, *proto.EventPlanUpdated,
		*proto.EventRepoCommandsProposed, *proto.EventSessionArchived, *proto.EventSessionPinned,
		*proto.EventSessionRenamed, *proto.EventSessionStatus, *proto.EventToolOutputMeasured,
		*proto.EventUsage, *proto.EventWorkLinked, *proto.EventWorkUnlinked:
	}
	if event.AgentID != nil && *event.AgentID == leadID {
		r.leadEvent(event)
	}
}

func emptiesContext(action proto.CompactionAction) bool {
	switch action {
	case proto.CompactionActionCompleted, proto.CompactionActionObserved,
		proto.CompactionActionRequested, proto.CompactionActionFailed:
		return true
	case proto.CompactionActionSuggested, proto.CompactionActionDeferred, proto.CompactionActionDeclined:
	}
	return false
}

func (r *idleReadings) leadEvent(event *proto.Event) {
	switch body := event.Body.(type) {
	case *proto.EventAgentStatus:
		if body.Status == proto.AgentStatusIdle {
			r.idle = &event.TS
		} else if body.Status == proto.AgentStatusRunning {
			*r = idleReadings{}
		}
	case *proto.EventAgentSession:
		*r = idleReadings{}
	case *proto.EventContextUsage:
		r.tokens = nil
		if !body.Estimated && body.UsedTokens > 0 && body.MaxTokens > 0 {
			r.tokens = &body.UsedTokens
		}
	case *proto.EventItemCompleted:
		r.idle = nil
	case *proto.EventAdvisorChanged, *proto.EventAgentSpawned, *proto.EventAttachmentsDeleted,
		*proto.EventAutoResumeArmed, *proto.EventAutoResumeChanged, *proto.EventBranchDeleted,
		*proto.EventBuildFoldersFreed, *proto.EventCompaction, *proto.EventEffortChanged,
		*proto.EventError, *proto.EventFileChanged, *proto.EventIdleReturn, *proto.EventIgnored,
		*proto.EventInputHanded, *proto.EventInputQueued, *proto.EventInputWithdrawn,
		*proto.EventItemDelta, *proto.EventItemStarted, *proto.EventLimits,
		*proto.EventMessageReceived, *proto.EventMessageSent, *proto.EventModelChanged,
		*proto.EventPermissionRequested, *proto.EventPermissionResolved, *proto.EventPlanUpdated,
		*proto.EventQuestionAnswered,
		*proto.EventQuestionAsked, *proto.EventRepoAttached, *proto.EventRepoCommandsProposed,
		*proto.EventSessionArchived, *proto.EventSessionPinned, *proto.EventSessionRenamed,
		*proto.EventSessionStatus, *proto.EventStepsSet, *proto.EventTodoChanged,
		*proto.EventToolOutputMeasured, *proto.EventUsage, *proto.EventUserMessage,
		*proto.EventWorkLinked, *proto.EventWorkUnlinked, *proto.EventWorkflowFinished,
		*proto.EventWorkflowNode, *proto.EventWorkflowStarted, *proto.EventWorktreeRemoved,
		*proto.EventWorktreeRestored:
	}
}
