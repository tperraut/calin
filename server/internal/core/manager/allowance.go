package manager

import (
	"fmt"
	"slices"
	"strings"

	"calin/internal/agents"
	"calin/internal/core"
	"calin/internal/core/store"
	"calin/internal/proto"
)

// goOn is what a lead is told when it resumes a turn that no message of the inbox is about.
const goOn = "Continue where you stopped."

// holdsTurn is true while the session waits with a turn that needs no agent before it runs.
func (d *driver) holdsTurn() bool {
	return d.inbox.first(inputHeld) != nil && d.status == proto.SessionStatusWaiting
}

// reportLimits keeps the agent's report of the plan limits and logs it when the rule of the
// integrations spec, section 1, says to.
func (d *driver) reportLimits(windows []proto.LimitWindow) error {
	if d.lead == nil {
		return nil
	}
	if !d.m.limits.Report(d.runnerID, d.id, d.lead.id, windows, d.m.config.Clock.NowMS()) {
		return nil
	}
	_, err := d.append(d.byLead(&proto.EventLimits{Windows: windows}, d.turn.cause))
	return err
}

func (d *driver) recordLimit(hit *agents.LimitReached) error {
	windows := d.m.limits.Refuse(d.leadRunnerName(), hit.Window, hit.ResetsAt, d.m.config.Clock.NowMS())
	_, err := d.append(d.byLead(&proto.EventLimits{Windows: windows}, d.turn.cause))
	return err
}

// ranOut goes on with the next runner and model of the fallback order when the lead's plan
// allowance runs out mid-turn, or waits for the user.
func (d *driver) ranOut(hit *agents.LimitReached) error {
	if err := d.recordLimit(hit); err != nil {
		return err
	}
	if d.inbox.hold(d.inbox.turn()) == nil {
		// A turn the agent began by itself: what it was about is in the agent's conversation.
		d.inbox.hold([]*input{{text: goOn, cause: orEmpty(d.turn.cause)}})
	}
	spent := d.leadRunnerName()
	reached := fmt.Sprintf("`%s` reached its %s", spent, windowWords(hit.Window))
	// The lead rests, and the changes of its turn are on record.
	d.turn.running = false
	pair := d.fallbackPair(spent)
	if err := d.endLeadTurn(); err != nil {
		return err
	}
	if pair == nil {
		return d.pauseForReset(reached)
	}
	err := d.handOver(&leadMove{
		runner: &pair.Runner,
		model:  pair.Model,
		said:   fmt.Sprintf("%s; continued on `%s`%s.", reached, pair.Runner, modelSuffix(pair.Model)),
	})
	if core.IsKind(err, core.Conflict) {
		return d.pauseForReset(reached)
	}
	if err != nil {
		return err
	}
	return d.beginTurn(d.inbox.first(inputHeld))
}

// ranOutAtRest is for a turn the agent began by itself, which has no end here.
func (d *driver) ranOutAtRest(hit *agents.LimitReached) error {
	if d.status != proto.SessionStatusReview {
		d.inbox.holdRead()
		return nil
	}
	return d.ranOut(hit)
}

// pauseForReset has nothing to go on with: the session waits.
func (d *driver) pauseForReset(reached string) error {
	when, err := d.m.autoResumeDue(d.ctx, d.id, d.m.knownReset(d.leadRunnerName()))
	if err != nil {
		return err
	}
	line := reached + ". No fallback is free, so the session waits: resume it once the limit has reset."
	if when != nil {
		line = fmt.Sprintf("%s. No fallback is free: Calin will continue this task %s.", reached, d.m.whenWords(*when))
		// Armed before the status says it waits, so that whoever sees it waiting finds it armed;
		// the timer re-checks before it acts.
		d.m.armAutoResume(d.id, *when)
	}
	if err := d.say(line); err != nil {
		return err
	}
	if err := d.setStatus(proto.SessionStatusWaiting, new(store.WaitingForReset)); err != nil {
		return err
	}
	if when == nil {
		return nil
	}
	// After the status: the app reads it as that status's.
	_, err = d.append(byCalin(&proto.EventAutoResumeArmed{At: when.atMS}, nil))
	return err
}

// setAutoResume records the change; a session that waits on a limit is armed or disarmed to match.
func (d *driver) setAutoResume(enabled bool) error {
	detail, err := d.m.store.Session(d.ctx, d.id)
	if err != nil {
		return err
	}
	if resumesByItself(&detail.Session) == enabled {
		return nil
	}
	if _, err := d.append(byCalin(&proto.EventAutoResumeChanged{Enabled: enabled}, nil)); err != nil {
		return err
	}
	if !enabled {
		d.m.disarmAutoResume(d.id)
		return nil
	}
	return d.rearm()
}

// rearm gives a session that waits on a limit its automatic resume again, and says when it comes.
func (d *driver) rearm() error {
	detail, err := d.m.store.Session(d.ctx, d.id)
	if err != nil || !waitsOnLimit(&detail.Session) {
		return err
	}
	reset, err := d.m.resetOf(d.ctx, &detail.Session)
	if err != nil {
		return err
	}
	when, err := d.m.autoResumeDue(d.ctx, d.id, reset)
	if err != nil || when == nil {
		return err
	}
	if err := d.say(fmt.Sprintf("Calin will continue this task %s.", d.m.whenWords(*when))); err != nil {
		return err
	}
	d.m.armAutoResume(d.id, *when)
	_, err = d.append(byCalin(&proto.EventAutoResumeArmed{At: when.atMS}, nil))
	return err
}

// fallbackPair is the first pair of the fallback order that may take over from spent, or nil when
// fallback is off or no pair may.
func (d *driver) fallbackPair(spent string) *proto.RunnerModel {
	fallback := d.m.settings.Get().Fallback
	if !fallback.Enabled || len(fallback.Order) == 0 {
		return nil
	}
	now := d.m.config.Clock.NowMS()
	return firstUsable(fallback.Order, spent, d.m.registry.Catalog(d.ctx),
		func(runner string) bool { return d.m.registry.Resolve(&runner) != nil },
		func(runner string) bool { return d.m.limits.Refusing(runner, now) != nil })
}

// firstUsable is the first pair, in the user's order, that is not on the spent runner, whose runner
// is installed, not known to be signed out, and not refusing.
func firstUsable(order []proto.RunnerModel, spent string, catalog []proto.RunnerInfo, installed, refusing func(string) bool) *proto.RunnerModel {
	signedOut := func(runner string) bool {
		return slices.ContainsFunc(catalog, func(info proto.RunnerInfo) bool {
			return info.ID == runner && info.SignedIn != nil && !*info.SignedIn
		})
	}
	for i, pair := range order {
		if pair.Runner != spent && installed(pair.Runner) && !signedOut(pair.Runner) && !refusing(pair.Runner) {
			return &order[i]
		}
	}
	return nil
}

// windowWords is "5-hour limit", "weekly limit", or the CLI's own name for the window.
func windowWords(window *string) string {
	switch {
	case window == nil:
		return "usage limit"
	case *window == "five_hour":
		return "5-hour limit"
	case strings.HasPrefix(*window, "seven_day"):
		return "weekly limit"
	default:
		return strings.ReplaceAll(*window, "_", " ") + " limit"
	}
}

func (d *driver) continueAfterLimit() error {
	_, err := d.message(goOn, nil, nil)
	return err
}

// waitsOnLimit is true while the session waits for the user's word to go on, and on nothing else.
func (d *driver) waitsOnLimit() bool {
	return d.status == proto.SessionStatusWaiting && !d.waitsOnUser() && !d.turn.running
}

// resume is the word to go on, the user's or the timer's: the turn that was held runs now.
func (d *driver) resume(automatic bool) error {
	if !d.waitsOnLimit() {
		return conflict("the session does not wait on a usage limit")
	}
	if automatic {
		if err := d.say("Usage is back: continued automatically."); err != nil {
			return err
		}
	}
	held := d.inbox.holdRead()
	if held == nil {
		return d.continueAfterLimit()
	}
	// A worktree deleted meanwhile comes back for the turn.
	if err := d.restoreMissing(); err != nil {
		return err
	}
	d.m.limits.Lift(d.leadRunnerName())
	if err := d.nameCause(held); err != nil {
		return err
	}
	return d.beginTurn(held)
}

// resumeOn goes on with a lead on that runner (and model), from the turn held for a limit, or after
// the session failed or was stopped.
func (d *driver) resumeOn(runner string, model *string) error {
	stopped := isCutShort(d.status)
	if !d.waitsOnLimit() && !stopped {
		return conflict("the session neither waits on a usage limit nor is over")
	}
	failed := d.status == proto.SessionStatusFailed
	hasConversation := d.lead != nil && d.lead.nativeSessionID != nil
	if failed && hasConversation && runner == d.leadRunnerName() && model == nil {
		return d.continueAfterLimit()
	}
	if stopped {
		if err := d.restoreMissing(); err != nil {
			return err
		}
	}
	move := &leadMove{runner: &runner, model: model, why: "resumed by the user"}
	if failed && !hasConversation {
		return d.retryFirstStart(move)
	}
	held := d.inbox.holdRead()
	owed := held != nil
	if !owed {
		held = &input{text: goOn}
	}
	if err := d.nameCause(held); err != nil {
		return err
	}
	if err := d.handOver(move); err != nil {
		return err
	}
	d.m.disarmAutoResume(d.id)
	if !owed {
		d.inbox.add(held)
	}
	return d.beginTurn(held)
}

func (d *driver) retryFirstStart(move *leadMove) error {
	events, err := d.m.backlog(d.ctx, d.id)
	if err != nil {
		return err
	}
	first := &input{text: d.initialPrompt()}
	if at := slices.IndexFunc(events, isFirstInput); at >= 0 {
		first = newInput(first.text, events[at].ID)
	}
	if err := d.handOver(move); err != nil {
		return err
	}
	if err := d.nameCause(first); err != nil {
		return err
	}
	return d.launch(d.inbox.add(first), nil)
}

func isFirstInput(event *proto.Event) bool {
	if received, ok := event.Body.(*proto.EventMessageReceived); ok {
		return received.Message.Kind == proto.MessageKindDispatch
	}
	_, written := event.Body.(*proto.EventUserMessage)
	return written
}

// nameCause gives what the turn that goes on answers: a message that says so when nothing does.
func (d *driver) nameCause(one *input) error {
	if one.cause != "" {
		return nil
	}
	asked, err := d.append(byCalin(&proto.EventUserMessage{Text: one.text}, nil))
	if err != nil {
		return err
	}
	one.cause, one.ids = asked.ID, []string{asked.ID}
	return nil
}
