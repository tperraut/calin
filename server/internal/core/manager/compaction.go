package manager

import (
	"context"
	"fmt"
	"maps"
	"math/bits"
	"slices"

	"calin/internal/agents"
	"calin/internal/core"
	"calin/internal/core/briefing"
	"calin/internal/proto"
)

// CompactionDecision is what the root planner says to a suggestion to compact a session's context.
type CompactionDecision int

const (
	CompactNow CompactionDecision = iota
	DeferCompaction
	DeclineCompaction
)

// compactionSuggestion waits for the root planner. It is kept with the root session's driver,
// under the lock of the drivers.
type compactionSuggestion struct {
	context proto.CompactionContext
	// pending is true until the planner was told.
	pending bool
}

func (s *compactionSuggestion) qualifies(percent uint32) bool {
	usedHigh, usedLow := bits.Mul64(s.context.UsedTokens, 100)
	maxHigh, maxLow := bits.Mul64(s.context.MaxTokens, uint64(percent))
	return s.context.MaxTokens > 0 && (usedHigh > maxHigh || usedHigh == maxHigh && usedLow > maxLow)
}

func (s *compactionSuggestion) takeNote(target string) (string, bool) {
	if !s.pending || !s.qualifies(s.context.ThresholdPercent) {
		return "", false
	}
	s.pending = false
	return fmt.Sprintf("[Calin] Session %s uses %d/%d context tokens, above %d%%. Optional: use decide_compaction to compact at a safe checkpoint, defer or decline.",
		target, s.context.UsedTokens, s.context.MaxTokens, s.context.ThresholdPercent), true
}

// IsRootPlanner is true for the running agent that decides on compaction in its team.
func (m *Manager) IsRootPlanner(agent core.AgentRef) bool {
	found := false
	m.withDriver(agent.SessionID, func(h *driverHandle) { found = samePtr(h.plannerID, &agent.AgentID) })
	return found
}

// TakeCompactionSuggestions gives the root planner what it was not told yet.
func (m *Manager) TakeCompactionSuggestions(agent core.AgentRef) []string {
	var notes []string
	m.withDriver(agent.SessionID, func(h *driverHandle) {
		if !samePtr(h.plannerID, &agent.AgentID) {
			return
		}
		for _, target := range slices.Sorted(maps.Keys(h.suggestions)) {
			if note, news := h.suggestions[target].takeNote(target); news {
				notes = append(notes, note)
			}
		}
	})
	return notes
}

// AgentDecideCompaction takes the root planner's word on the suggestion for a session of its team.
func (m *Manager) AgentDecideCompaction(ctx context.Context, agent core.AgentRef, target string, decision CompactionDecision) error {
	if !m.IsRootPlanner(agent) {
		return conflict("Only the root planner can decide on compaction.")
	}
	detail, err := m.Get(ctx, target)
	if err != nil {
		return err
	}
	if detail.Session.RootSessionID != agent.SessionID {
		return conflict("That session is outside your team.")
	}
	if !m.hasDriver(target) {
		return noLongerActive()
	}
	return m.tell(ctx, target, func(d *driver) error { return d.decideCompaction(agent.AgentID, decision) })
}

// retuneSuggestions applies a new threshold to the suggestions that wait.
func (m *Manager) retuneSuggestions(percent uint32) {
	m.drivers.mu.Lock()
	defer m.drivers.mu.Unlock()
	for _, h := range m.drivers.live {
		maps.DeleteFunc(h.suggestions, func(_ string, suggestion *compactionSuggestion) bool {
			if suggestion.context.ThresholdPercent == percent {
				return false
			}
			suggestion.context.ThresholdPercent = percent
			return !suggestion.qualifies(percent)
		})
	}
}

// compactionState is where a session's agent stands with compacting its context.
type compactionState struct {
	// available is true once the agent said it can compact.
	available bool
	phase     compactionPhase
	// progress and wasIdle are those of a compaction that runs.
	progress compactionProgress
	wasIdle  bool
}

type compactionPhase int

const (
	compactionReady compactionPhase = iota
	compactionSuggested
	compactionClosed
	compactionRequested
	compactionRunning
)

type compactionProgress int

const (
	compactionPending compactionProgress = iota
	compactionConfirmed
	compactionBelowThreshold
)

func (c *compactionState) running() bool { return c.phase == compactionRunning }

func (c *compactionState) pending() bool { return c.phase == compactionRequested || c.running() }

// withNotes is text after what the agent is to be told first.
func (d *driver) withNotes(text string) string {
	if d.id == d.rootSessionID && d.lead != nil {
		planner := core.AgentRef{SessionID: d.id, AgentID: d.lead.id}
		d.inbox.notes = append(d.inbox.notes, d.m.TakeCompactionSuggestions(planner)...)
	}
	notes := d.inbox.notes
	d.inbox.notes = nil
	return briefing.WithNotes(notes, text)
}

// withSuggestion runs do on the suggestion for this session, when one waits.
func (d *driver) withSuggestion(do func(*compactionSuggestion)) bool {
	found := false
	d.m.withDriver(d.rootSessionID, func(root *driverHandle) {
		if suggestion := root.suggestions[d.id]; suggestion != nil {
			found = true
			do(suggestion)
		}
	})
	return found
}

func (d *driver) clearSuggestion() {
	d.m.withDriver(d.rootSessionID, func(root *driverHandle) { delete(root.suggestions, d.id) })
}

func (d *driver) compactionAvailable(available bool) error {
	d.compaction.available = available
	if available {
		return nil
	}
	return d.expireCompaction()
}

// endCompaction is for an agent that is gone.
func (d *driver) endCompaction() error {
	d.clearSuggestion()
	ended := d.compaction
	d.compaction = compactionState{}
	if ended.phase == compactionRequested || ended.running() && ended.progress == compactionPending {
		return d.recordCompaction(proto.CompactionActionFailed)
	}
	return nil
}

// expireCompaction takes back a compaction that did not start.
func (d *driver) expireCompaction() error {
	phase := d.compaction.phase
	if phase != compactionSuggested && phase != compactionRequested {
		return nil
	}
	d.clearSuggestion()
	if phase == compactionRequested {
		if err := d.recordCompaction(proto.CompactionActionFailed); err != nil {
			return err
		}
	}
	d.compaction.phase = compactionReady
	return nil
}

func (d *driver) recordCompaction(action proto.CompactionAction) error {
	_, err := d.append(d.byLead(&proto.EventCompaction{Action: action}, d.turn.cause))
	return err
}

// refreshSuggestion brings the suggestion that waits up to date; false when it is about another
// context window.
func (d *driver) refreshSuggestion(now proto.CompactionContext) bool {
	refreshed := false
	d.withSuggestion(func(suggestion *compactionSuggestion) {
		if suggestion.context.MaxTokens == now.MaxTokens {
			suggestion.context = now
			refreshed = true
		}
	})
	return refreshed
}

// checkContext follows what the lead says of its context, and suggests a compaction to the root
// planner above the threshold.
func (d *driver) checkContext(cause string, used, limit uint64) error {
	if !d.compaction.available || d.modelChangePending() {
		return nil
	}
	if limit == 0 || used == 0 {
		if d.compaction.phase == compactionRequested {
			return d.expireCompaction()
		}
		d.withSuggestion(func(suggestion *compactionSuggestion) { suggestion.context.UsedTokens = 0 })
		return nil
	}
	percent := d.m.settings.CompactionThreshold()
	now := proto.CompactionContext{ThresholdPercent: percent, UsedTokens: used, MaxTokens: limit}
	suggestion := &compactionSuggestion{context: now, pending: true}
	if !suggestion.qualifies(percent) {
		return d.belowThreshold()
	}
	if d.compaction.phase == compactionSuggested || d.compaction.phase == compactionRequested {
		if d.refreshSuggestion(now) {
			return nil
		}
		if err := d.expireCompaction(); err != nil {
			return err
		}
	}
	if d.compaction.phase != compactionReady || !d.hasPlanner() {
		return nil
	}
	return d.suggestCompaction(cause, suggestion)
}

func (d *driver) belowThreshold() error {
	if d.compaction.running() {
		if d.compaction.progress == compactionConfirmed {
			d.compaction.progress = compactionBelowThreshold
		}
		return nil
	}
	if err := d.expireCompaction(); err != nil {
		return err
	}
	d.compaction.phase = compactionReady
	return nil
}

func (d *driver) hasPlanner() bool {
	planner := false
	d.m.withDriver(d.rootSessionID, func(root *driverHandle) { planner = root.plannerID != nil })
	return planner
}

func (d *driver) suggestCompaction(cause string, suggestion *compactionSuggestion) error {
	about := suggestion.context
	suggested := &proto.EventCompaction{Action: proto.CompactionActionSuggested, Context: &about}
	if _, err := d.append(d.byLead(suggested, &cause)); err != nil {
		return err
	}
	percent := d.m.settings.CompactionThreshold()
	if !suggestion.qualifies(percent) {
		return nil
	}
	suggestion.context.ThresholdPercent = percent
	d.m.withDriver(d.rootSessionID, func(root *driverHandle) {
		if root.plannerID != nil {
			root.suggestions[d.id] = suggestion
			d.compaction.phase = compactionSuggested
		}
	})
	return nil
}

// liveSuggestion is true while a suggestion for this session waits for the planner of that id, or
// for any planner.
func (d *driver) liveSuggestion(plannerID *string) bool {
	percent := d.m.settings.CompactionThreshold()
	live := false
	d.m.withDriver(d.rootSessionID, func(root *driverHandle) {
		suggestion := root.suggestions[d.id]
		planned := root.plannerID != nil && (plannerID == nil || *plannerID == *root.plannerID)
		live = planned && suggestion != nil && suggestion.qualifies(percent)
	})
	return live && d.compaction.available && d.agent.handle != nil
}

func (d *driver) decideCompaction(plannerID string, decision CompactionDecision) error {
	if d.compaction.phase != compactionSuggested || !d.liveSuggestion(&plannerID) {
		return conflict("No open compaction suggestion for that session.")
	}
	action, phase := proto.CompactionActionRequested, compactionRequested
	switch decision {
	case DeferCompaction:
		action, phase = proto.CompactionActionDeferred, compactionSuggested
	case DeclineCompaction:
		action, phase = proto.CompactionActionDeclined, compactionClosed
	case CompactNow:
		if !d.canCompact() {
			return conflict("This session cannot compact safely now. Try again when it is free.")
		}
	}
	if phase == compactionClosed {
		d.clearSuggestion()
	} else {
		d.withSuggestion(func(suggestion *compactionSuggestion) { suggestion.pending = false })
	}
	if err := d.recordCompaction(action); err != nil {
		return err
	}
	d.compaction.phase = phase
	if d.turn.running || phase != compactionRequested {
		return nil
	}
	_, err := d.startCompaction()
	return err
}

func (d *driver) canCompact() bool {
	ready := d.status == proto.SessionStatusReview && d.setup.Dispatch != nil
	if d.turn.running {
		ready = d.status == proto.SessionStatusRunning
	}
	return ready && d.compaction.available && !d.turn.interrupted && d.turn.limitHit == nil &&
		!d.waitsOnUser() && d.inbox.first(inputWritten) == nil && len(d.requests) == 0 &&
		len(d.agent.subagents) == 0 && d.attach.current == nil
}

// startCompaction asks the agent to compact now; false when it cannot.
func (d *driver) startCompaction() (bool, error) {
	if !d.liveSuggestion(nil) {
		return false, d.expireCompaction()
	}
	d.clearSuggestion()
	if !d.canCompact() || (!d.turn.running && !d.takeSlot()) ||
		d.agent.handle == nil || d.agent.handle.Send(agents.Compact{}) != nil {
		d.compaction.phase = compactionClosed
		return false, d.recordCompaction(proto.CompactionActionFailed)
	}
	d.compaction.phase = compactionRunning
	d.compaction.progress = compactionPending
	d.compaction.wasIdle = !d.turn.running
	if d.turn.running {
		return true, nil
	}
	d.turn.running = true
	_, err := d.setAgentStatus(proto.AgentStatusRunning)
	return true, err
}

func (d *driver) compactionObserved() error {
	if d.compaction.running() {
		if d.compaction.progress != compactionPending {
			return nil
		}
		d.compaction.progress = compactionConfirmed
		return d.recordCompaction(proto.CompactionActionCompleted)
	}
	if err := d.expireCompaction(); err != nil {
		return err
	}
	d.compaction.phase = compactionClosed
	return d.recordCompaction(proto.CompactionActionObserved)
}

// compactionBoundary is asked when a turn ends; true when nothing else is to follow the turn: a
// compaction starts, or was all it was.
func (d *driver) compactionBoundary() (bool, error) {
	if d.compaction.phase == compactionRequested {
		return d.startCompaction()
	}
	if !d.compaction.running() {
		return false, nil
	}
	progress := d.compaction.progress
	d.compaction.phase = compactionClosed
	if progress == compactionBelowThreshold {
		d.compaction.phase = compactionReady
	}
	if progress == compactionPending {
		if err := d.recordCompaction(proto.CompactionActionFailed); err != nil {
			return false, err
		}
	}
	if d.turn.interrupted {
		d.turn.limitHit = nil
	} else if hit := d.turn.limitHit; hit != nil {
		if next := d.inbox.first(inputWaiting); next != nil {
			d.inbox.hold([]*input{next})
			d.turn.cause = &next.cause
			return false, nil
		}
		d.turn.limitHit = nil
		if err := d.recordLimit(hit); err != nil {
			return false, err
		}
	}
	if !d.compaction.wasIdle || d.inbox.first(inputWaiting) != nil {
		return false, nil
	}
	d.forgetTurn()
	_, err := d.setAgentStatus(proto.AgentStatusIdle)
	return true, err
}
