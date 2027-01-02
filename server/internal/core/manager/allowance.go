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

// goOn is what a lead is told when it resumes a turn after a restart lost it.
const goOn = "Continue where you stopped."

// pausedTurn is a turn that did not run because the lead's plan ran out and no fallback could take
// over (integrations spec, section 1), held for the user's word.
type pausedTurn struct {
	// text is what the lead is handed when it runs.
	text  string
	cause *string
}

func (p *pausedTurn) input() input { return input{p.text, orEmpty(p.cause)} }

// holdsTurn is true while the session waits with a turn that needs no agent before it runs.
func (d *driver) holdsTurn() bool {
	return d.paused != nil && d.status == proto.SessionStatusWaiting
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
	spent := d.leadRunnerName()
	held := &pausedTurn{text: goOn, cause: d.turn.cause}
	if d.turn.text != nil {
		held.text = *d.turn.text
		d.turn.text = nil
	}
	reached := fmt.Sprintf("`%s` reached its %s", spent, windowWords(hit.Window))
	// The lead rests, and the changes of its turn are on record.
	d.turn.running = false
	pair := d.fallbackPair(spent)
	if err := d.endLeadTurn(); err != nil {
		return err
	}
	if pair == nil {
		return d.pauseForReset(reached, held)
	}
	handed, err := d.handOver(&leadMove{
		runner: &pair.Runner,
		model:  pair.Model,
		said:   fmt.Sprintf("%s; continued on `%s`%s.", reached, pair.Runner, modelSuffix(pair.Model)),
	}, held.text)
	if core.IsKind(err, core.Conflict) {
		return d.pauseForReset(reached, held)
	}
	if err != nil {
		return err
	}
	if err := d.beginTurn(input{handed, orEmpty(held.cause)}); err != nil {
		return err
	}
	// A second run-out hands over the turn, not the handoff around it.
	d.turn.text = &held.text
	return nil
}

// ranOutAtRest is for a turn the agent began by itself, which has no end here. What it was about is in
// the agent's conversation: the lead is asked to go on from there.
func (d *driver) ranOutAtRest(hit *agents.LimitReached) error {
	if d.status != proto.SessionStatusReview {
		return nil
	}
	d.turn.text = nil
	return d.ranOut(hit)
}

// pauseForReset has nothing to go on with: the session waits.
func (d *driver) pauseForReset(reached string, held *pausedTurn) error {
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
	if err := d.hold(held, line, store.WaitingForReset); err != nil {
		return err
	}
	if when == nil || d.status != proto.SessionStatusWaiting {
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
	if !waitsOnLimit(&detail.Session) {
		return nil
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

// hold makes the session wait with a turn for the user, saying why. A turn held while another one
// is waits behind it.
func (d *driver) hold(held *pausedTurn, line, reason string) error {
	if d.paused != nil {
		d.inbox.pending = append(d.inbox.pending, held.input())
		return nil
	}
	d.paused = held
	if err := d.say(line); err != nil {
		return err
	}
	return d.setStatus(proto.SessionStatusWaiting, &reason)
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

// resume is the user's word to go on: the turn that was held runs now. After a restart nothing is
// held, and the lead is asked to go on.
func (d *driver) resume(automatic bool) error {
	if !d.waitsOnLimit() {
		return conflict("the session does not wait on a usage limit")
	}
	if automatic {
		if err := d.say("Usage is back: continued automatically."); err != nil {
			return err
		}
	}
	if d.paused == nil {
		return d.continueAfterLimit()
	}
	d.m.limits.Lift(d.leadRunnerName())
	return d.runHeld()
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
	held := d.paused
	d.paused = nil
	if held == nil {
		held = &pausedTurn{text: goOn}
	}
	cause, err := d.resumeCause(held.cause)
	if err != nil {
		return err
	}
	handed, err := d.handOver(move, held.text)
	if err != nil {
		return err
	}
	return d.beginTurn(input{handed, cause})
}

func (d *driver) retryFirstStart(move *leadMove) error {
	events, err := d.m.backlog(d.ctx, d.id)
	if err != nil {
		return err
	}
	var first *string
	if at := slices.IndexFunc(events, isFirstInput); at >= 0 {
		first = &events[at].ID
	}
	handed, err := d.handOver(move, d.initialPrompt())
	if err != nil {
		return err
	}
	cause, err := d.resumeCause(first)
	if err != nil {
		return err
	}
	return d.launch(input{handed, cause}, nil)
}

func isFirstInput(event *proto.Event) bool {
	if received, ok := event.Body.(*proto.EventMessageReceived); ok {
		return received.Message.Kind == proto.MessageKindDispatch
	}
	_, written := event.Body.(*proto.EventUserMessage)
	return written
}

// runHeld runs the held turn now.
func (d *driver) runHeld() error {
	held := d.paused
	d.paused = nil
	cause, err := d.resumeCause(held.cause)
	if err != nil {
		return err
	}
	return d.beginTurn(input{held.text, cause})
}

// resumeCause is what the turn that goes on answers: a message that says so when nothing does.
func (d *driver) resumeCause(cause *string) (string, error) {
	if cause != nil {
		return *cause, nil
	}
	asked, err := d.append(byCalin(&proto.EventUserMessage{Text: goOn}, nil))
	if err != nil {
		return "", err
	}
	return asked.ID, nil
}
