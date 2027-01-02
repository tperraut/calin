package manager

import (
	"encoding/json/v2"
	"math"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"calin/internal/agents"
	"calin/internal/core"
	"calin/internal/proto"
)

// Automatic resume (integrations spec, section 1): the timer of a session that waits on a usage
// limit. The manager's clock is moved by hand, and the waits pass on fake time.

const (
	resumeMargin       int64 = 50
	resumeMinDelay     int64 = 10
	resumeUnknownDelay int64 = 100
)

func timedOn(clock core.Clock, minDelay int64) options {
	return options{config: func(c *Config) {
		c.Clock = clock
		c.AutoResume = AutoResumeTiming{
			Margin:       time.Duration(resumeMargin) * time.Millisecond,
			UnknownDelay: time.Duration(resumeUnknownDelay) * time.Millisecond,
			UnknownTries: 2,
			MinDelay:     time.Duration(minDelay) * time.Millisecond,
		}
	}}
}

func timed(minDelay int64) options { return timedOn(core.NewManualClock(limitsT0), minDelay) }

// runsOut has the lead run out of its allowance mid-turn; it gives the events up to where the
// session waits.
func (f *fixture) runsOut(agent *puppetAgent, after uint64, resetsAt *int64) []*proto.Event {
	f.t.Helper()
	agent.emit(f.t, agents.LimitReached{Window: new("five_hour"), ResetsAt: resetsAt}, agents.TurnEnded{})
	return f.until(agent.params.SessionID, after, proto.SessionStatusWaiting)
}

// onLimit is a new session that waits on a limit that resets at resetsAt.
func (f *fixture) onLimit(autoResume *bool, resetsAt *int64) (string, *puppetAgent, []*proto.Event) {
	f.t.Helper()
	wanted := request("go", "puppet")
	wanted.AutoResume = autoResume
	id := f.create(wanted).Session.ID
	agent := f.agent()
	return id, agent, f.runsOut(agent, 0, resetsAt)
}

func (f *fixture) wantDue(id string, at int64) {
	f.t.Helper()
	armed := f.m.autoResumes.get(id)
	if armed == nil {
		f.t.Fatal("no timer is armed")
	}
	equal(f.t, armed.due.atMS, at)
}

func (f *fixture) wantNoTimer(id string) {
	f.t.Helper()
	if armed := f.m.autoResumes.get(id); armed != nil {
		f.t.Fatalf("a timer is armed for %d", armed.due.atMS)
	}
}

// wantNothingLater checks that the agent is handed nothing long after any timer would have fired.
// The test runs on fake time.
func (a *puppetAgent) wantNothingLater(t *testing.T) {
	t.Helper()
	time.Sleep(time.Minute)
	synctest.Wait()
	a.wantNoInput(t)
}

func (a *puppetAgent) saysText(t *testing.T, id, text string) {
	t.Helper()
	done := proto.Item{ID: id, Status: proto.ItemStatusCompleted, Content: &proto.ContentText{Text: text}}
	a.emit(t, startItem(id), agents.Event{Body: &proto.EventItemCompleted{Item: done}})
}

// calinSaid is what Calin itself told the transcript.
func calinSaid(events []*proto.Event) []string {
	var lines []string
	for _, event := range events {
		body, ok := event.Body.(*proto.EventItemCompleted)
		if !ok || event.AgentID != nil {
			continue
		}
		if text, ok := body.Item.Content.(*proto.ContentText); ok {
			lines = append(lines, text.Text)
		}
	}
	return lines
}

func countWith(lines []string, words string) int {
	count := 0
	for _, line := range lines {
		if strings.Contains(line, words) {
			count++
		}
	}
	return count
}

func wantCount(t *testing.T, lines []string, words string, want int) {
	t.Helper()
	if got := countWith(lines, words); got != want {
		t.Fatalf("%d lines with %q, not %d: %q", got, words, want, lines)
	}
}

func wantSome(t *testing.T, lines []string, words string) {
	t.Helper()
	if countWith(lines, words) == 0 {
		t.Fatalf("no line with %q: %q", words, lines)
	}
}

func (a *puppetAgent) ref() core.AgentRef {
	return core.AgentRef{SessionID: a.params.SessionID, AgentID: a.params.AgentID}
}

func lastSeq(events []*proto.Event) uint64 { return events[len(events)-1].Seq }

func TestAWaitingSessionIsArmedAtTheResetPlusAMarginAndSaysWhen(t *testing.T) {
	onFakeTime(t, func(t *testing.T) {
		f := start(t, t.TempDir(), timed(resumeMinDelay))
		id, _, events := f.onLimit(nil, new(limitsT0+3*limitsHour))
		f.wantDue(id, limitsT0+3*limitsHour+resumeMargin)
		lines := calinSaid(events)
		equal(t, len(lines), 1)
		if !strings.HasPrefix(lines[0], "`puppet` reached its 5-hour limit. No fallback is free: Calin will continue this task at ") {
			t.Fatal(lines[0])
		}
	})
}

func TestAtTheDueTimeTheSessionContinuesByItselfAndSaysSo(t *testing.T) {
	onFakeTime(t, func(t *testing.T) {
		f := start(t, t.TempDir(), timed(resumeMinDelay))
		id, agent, waited := f.onLimit(nil, new(limitsT0+100))
		// The held turn runs again on the same lead.
		agent.wantInput(t, agents.UserMessage("go"))
		after := lastSeq(waited)
		equal(t, calinSaid(f.until(id, after, proto.SessionStatusRunning)), []string{"Usage is back: continued automatically."})
		agent.saysText(t, "done", "Done.")
		agent.emit(t, agents.TurnEnded{})
		f.until(id, after, proto.SessionStatusReview)
		// Fired and done: a later check finds nothing to do.
		agent.wantNothingLater(t)
		equal(t, f.get(id).Session.Status, proto.SessionStatusReview)
	})
}

func TestAResetThatPassesWhileTheMachineSleepsContinuesTheSessionSoonAfterItWakes(t *testing.T) {
	onFakeTime(t, func(t *testing.T) {
		clock := core.NewManualClock(limitsT0)
		f := start(t, t.TempDir(), timedOn(clock, resumeMinDelay))
		_, agent, _ := f.onLimit(nil, new(limitsT0+3*limitsHour))
		agent.wantNothingLater(t)
		// The timers of a sleeping machine stand still, and its clock does not.
		clock.Advance(8 * limitsHour)
		time.Sleep(time.Minute)
		synctest.Wait()
		agent.wantInput(t, agents.UserMessage("go"))
	})
}

func TestALimitHitInATurnTheAgentBeganByItselfIsWaitedForAndTheLeadGoesOn(t *testing.T) {
	onFakeTime(t, func(t *testing.T) {
		f := start(t, t.TempDir(), timed(resumeMinDelay))
		id, agent := f.puppet("go")
		agent.emit(t, agents.TurnEnded{})
		rested := lastSeq(f.until(id, 0, proto.SessionStatusReview))
		// A background command ended and the CLI went on by itself: its driver passes on no end of
		// such a turn.
		hit := agents.LimitReached{Window: new("five_hour"), ResetsAt: new(limitsT0 + 100)}
		agent.emit(t, hit)
		waited := f.until(id, rested, proto.SessionStatusWaiting)
		equal(t, *f.get(id).Session.Attention, proto.AttentionLimit)
		f.wantDue(id, limitsT0+100+resumeMargin)
		// It tries again meanwhile, and the session waits once.
		agent.emit(t, hit)
		agent.wantInput(t, agents.UserMessage("Continue where you stopped."))
		agent.emit(t, agents.TurnEnded{})
		after := f.until(id, lastSeq(waited), proto.SessionStatusReview)
		wantCount(t, calinSaid(append(waited, after...)), "reached its 5-hour limit", 1)
	})
}

func TestAnAgentThatExitsDuringTheWaitLeavesItArmedAndTheHeldTurnStartsItAgain(t *testing.T) {
	hit := agents.LimitReached{Window: new("five_hour"), ResetsAt: new(limitsT0 + 3*limitsHour)}
	for name, test := range map[string]struct {
		outputs []agents.Output
		asked   string
	}{
		"in a turn of Calin's":            {[]agents.Output{hit, agents.TurnEnded{}}, "go"},
		"in a turn it began by itself":    {[]agents.Output{agents.TurnEnded{}, hit}, "Continue where you stopped."},
		"with an error, and none running": {[]agents.Output{agents.TurnEnded{}, hit}, "Continue where you stopped."},
	} {
		t.Run(name, func(t *testing.T) {
			onFakeTime(t, func(t *testing.T) {
				f := start(t, t.TempDir(), timed(resumeMinDelay))
				id, agent := f.puppet("go")
				agent.emit(t, test.outputs...)
				f.until(id, 0, proto.SessionStatusWaiting)
				exit := agents.Exited{}
				if strings.HasPrefix(name, "with an error") {
					exit.Error = new("killed")
				}
				agent.emit(t, exit)
				synctest.Wait()
				equal(t, *f.get(id).Session.Attention, proto.AttentionLimit)
				f.wantDue(id, limitsT0+3*limitsHour+resumeMargin)
				f.wantNoStart()
				check(t, f.m.Resume(f.ctx, id))
				again := f.agentOf(id)
				equal(t, again.params.Prompt, test.asked)
				again.emit(t, agents.TurnEnded{})
				f.until(id, again.params.StartSeq, proto.SessionStatusReview)
			})
		})
	}
}

func TestAnExitDuringTheWaitKeepsWhatTheAgentDidNotReadForAfterTheHeldTurn(t *testing.T) {
	onFakeTime(t, func(t *testing.T) {
		f := newFixture(t)
		id, agent := f.callingTurn()
		f.send(id, "second")
		agent.wantInput(t, agents.UserMessage("second"))
		f.runsOut(agent, 0, new(farReset))
		agent.emit(t, agents.Exited{})
		synctest.Wait()
		f.wantNoStart()
		equal(t, *f.get(id).Session.Attention, proto.AttentionLimit)
		check(t, f.m.Resume(f.ctx, id))
		again := f.agentOf(id)
		equal(t, again.params.Prompt, "first")
		again.emit(t, agents.InputTaken{}, agents.TurnEnded{})
		again.wantInput(t, agents.UserMessage("second"))
	})
}

func TestTheHeldTurnIsAllTheAgentReadInIt(t *testing.T) {
	onFakeTime(t, func(t *testing.T) {
		f := newFixture(t)
		id, agent := f.callingTurn()
		for _, text := range []string{"red", "green", "blue"} {
			f.send(id, text)
			agent.wantInput(t, agents.UserMessage(text))
		}
		// One turn ends, and the agent reads two of the three in the next; the last, while the session waits.
		agent.emit(t, agents.TurnEnded{}, agents.InputTaken{}, agents.InputTaken{})
		f.runsOut(agent, 0, new(farReset))
		agent.emit(t, agents.InputTaken{})
		synctest.Wait()
		check(t, f.m.Resume(f.ctx, id))
		agent.wantInput(t, agents.UserMessage("red\n\ngreen\n\nblue"))
		// It runs out again: the same turn, each message once.
		agent.emit(t, agents.InputTaken{})
		f.runsOut(agent, f.headOf(id), new(farReset))
		check(t, f.m.Resume(f.ctx, id))
		agent.wantInput(t, agents.UserMessage("red\n\ngreen\n\nblue"))
	})
}

func TestASessionWithTheSettingOffIsNeverArmed(t *testing.T) {
	onFakeTime(t, func(t *testing.T) {
		f := start(t, t.TempDir(), timed(resumeMinDelay))
		id, agent, events := f.onLimit(new(false), new(limitsT0+100))
		f.wantNoTimer(id)
		equal(t, calinSaid(events), []string{
			"`puppet` reached its 5-hour limit. No fallback is free, so the session waits: resume it once the limit has reset.",
		})
		agent.wantNothingLater(t)
		equal(t, f.get(id).Session.Status, proto.SessionStatusWaiting)
	})
}

func TestTheUserResumingFirstDropsTheTimerAndNoSecondTurnRuns(t *testing.T) {
	onFakeTime(t, func(t *testing.T) {
		f := start(t, t.TempDir(), timed(resumeMinDelay))
		id, agent, _ := f.onLimit(nil, new(limitsT0+100))
		check(t, f.m.Resume(f.ctx, id))
		f.wantNoTimer(id)
		agent.wantInput(t, agents.UserMessage("go"))
		agent.wantNothingLater(t)
	})
}

func TestAMessageMeanwhileDropsTheTimer(t *testing.T) {
	onFakeTime(t, func(t *testing.T) {
		f := start(t, t.TempDir(), timed(resumeMinDelay))
		id, agent, _ := f.onLimit(nil, new(limitsT0+100))
		f.send(id, "look at this")
		f.wantNoTimer(id)
		agent.wantInput(t, agents.UserMessage("look at this"))
		agent.wantNothingLater(t)
	})
}

func TestTurningItOffWhileArmedDropsTheTimerAndOnArmsItAgain(t *testing.T) {
	onFakeTime(t, func(t *testing.T) {
		f := start(t, t.TempDir(), timed(resumeMinDelay))
		id, agent, waited := f.onLimit(nil, new(limitsT0+100))
		check(t, f.m.SetAutoResume(f.ctx, id, false))
		f.wantNoTimer(id)
		equal(t, f.get(id).Session.AutoResume, new(false))
		// The same again records nothing.
		check(t, f.m.SetAutoResume(f.ctx, id, false))
		agent.wantNothingLater(t)

		check(t, f.m.SetAutoResume(f.ctx, id, true))
		f.wantDue(id, limitsT0+100+resumeMargin)
		agent.wantInput(t, agents.UserMessage("go"))
		log := f.log(id)
		equal(t, bodiesOf[*proto.EventAutoResumeChanged](log), []*proto.EventAutoResumeChanged{{Enabled: false}, {Enabled: true}})
		if !slices.ContainsFunc(calinSaid(log[len(waited):]), func(line string) bool {
			return strings.HasPrefix(line, "Calin will continue this task")
		}) {
			t.Fatal(calinSaid(log))
		}
	})
}

func TestTurningItOnAfterTheResetContinuesAfterTheShortestWait(t *testing.T) {
	onFakeTime(t, func(t *testing.T) {
		clock := core.NewManualClock(limitsT0)
		f := start(t, t.TempDir(), timedOn(clock, resumeMinDelay))
		id, agent, _ := f.onLimit(new(false), new(limitsT0+100))
		// The window has reset meanwhile, and nobody was told.
		clock.Advance(5_000)
		check(t, f.m.SetAutoResume(f.ctx, id, true))
		f.wantDue(id, limitsT0+5_000+resumeMinDelay)
		agent.wantInput(t, agents.UserMessage("go"))
	})
}

func TestTheLogSaysWhenTheSessionWillContinue(t *testing.T) {
	onFakeTime(t, func(t *testing.T) {
		f := start(t, t.TempDir(), timed(resumeMinDelay))
		id, _, _ := f.onLimit(nil, new(limitsT0+3*limitsHour))
		// It follows the `waiting` status it is for.
		log := f.events(id, 0, func(event *proto.Event) bool {
			_, armed := event.Body.(*proto.EventAutoResumeArmed)
			return armed
		})
		equal(t, log[len(log)-1].Body, proto.EventBody(&proto.EventAutoResumeArmed{At: limitsT0 + 3*limitsHour + resumeMargin}))
		equal(t, label(log[len(log)-2]), "session_status:waiting")
		check(t, f.m.SetAutoResume(f.ctx, id, false))
		// Turned off: the armed time no longer holds, and nothing is armed again.
		f.wantNoTimer(id)
	})
}

func TestATurnThatHitsTheLimitAgainWaitsAgainAndIsArmedFromTheNewReset(t *testing.T) {
	onFakeTime(t, func(t *testing.T) {
		f := start(t, t.TempDir(), timed(80))
		id, agent, waited := f.onLimit(nil, new(limitsT0+100))
		agent.wantInput(t, agents.UserMessage("go"))
		// The new reset is sooner than the minimum wait: the minimum rules.
		again := f.runsOut(agent, lastSeq(waited), new(limitsT0+1))
		f.wantDue(id, limitsT0+80)
		wantSome(t, calinSaid(again), "Calin will continue this task")
		agent.wantInput(t, agents.UserMessage("go"))
	})
}

func TestAnUnknownResetRetriesAfterAFixedWaitABoundedNumberOfTimes(t *testing.T) {
	onFakeTime(t, func(t *testing.T) {
		f := start(t, t.TempDir(), timed(resumeMinDelay))
		id, agent, waited := f.onLimit(nil, nil)
		f.wantDue(id, limitsT0+resumeUnknownDelay)
		wantSome(t, calinSaid(waited)[:1], "Calin will continue this task in about")
		// Two tries, each cut short by the limit again; the third hit stays waiting.
		after := lastSeq(waited)
		for range 2 {
			agent.wantInput(t, agents.UserMessage("go"))
			after = lastSeq(f.runsOut(agent, after, nil))
		}
		f.wantNoTimer(id)
		lines := calinSaid(f.log(id))
		wantSome(t, lines[len(lines)-1:], "resume it once the limit has reset")
		agent.wantNothingLater(t)
		equal(t, f.get(id).Session.Status, proto.SessionStatusWaiting)
	})
}

// onTheClock is a server with the usual waits: no timer fires during a test.
func onTheClock() options {
	return options{config: func(c *Config) { c.Clock = core.NewManualClock(limitsT0) }}
}

// The tests that restart the server run on real time: a new server may have to wait for the lock of
// the data directory, which a process another test is forking holds for a moment.

func TestARestartKeepsTheWaitingSessionAndArmsItAgainFromTheLog(t *testing.T) {
	f := start(t, t.TempDir(), timed(resumeMinDelay))
	id, _, _ := f.onLimit(nil, new(limitsT0+3*limitsHour))
	f = f.restart(timed(resumeMinDelay))
	equal(t, f.get(id).Session.Status, proto.SessionStatusWaiting)
	f.wantDue(id, limitsT0+3*limitsHour+resumeMargin)
}

func TestARestartArmsASessionWhoseLogHasNoResetAfterTheFixedWaitAndItContinues(t *testing.T) {
	f := start(t, t.TempDir(), onTheClock())
	id, _, _ := f.onLimit(nil, nil)
	f = f.restart(timed(resumeMinDelay))
	f.wantDue(id, limitsT0+resumeUnknownDelay)
	// The agent is gone with the process: the lead starts again and is asked to go on.
	again := f.agent()
	equal(t, again.params.Prompt, "Continue where you stopped.")
	again.emit(t, agents.TurnEnded{})
	f.until(id, again.params.StartSeq, proto.SessionStatusReview)
	again.wantNoInput(t)
}

func TestARestartDoesNotArmASessionWithTheSettingOff(t *testing.T) {
	f := start(t, t.TempDir(), timed(resumeMinDelay))
	id, _, _ := f.onLimit(new(false), new(limitsT0+limitsHour))
	f = f.restart(timed(resumeMinDelay))
	f.wantNoTimer(id)
	equal(t, f.get(id).Session.Status, proto.SessionStatusWaiting)
}

func TestChildrenTakeTheRootsSettingAtDispatch(t *testing.T) {
	f := newFixture(t)
	root, agent := f.puppet("start")
	dispatch := func(title, brief string) proto.Session {
		t.Helper()
		dispatched, err := f.m.AgentDispatch(f.ctx, agent.ref(), title, brief, nil, ChildSpec{})
		check(t, err)
		equal(t, f.agent().params.SessionID, dispatched.Session.ID)
		return dispatched.Session
	}
	first := dispatch("one", "Do one.")
	equal(t, first.AutoResume, (*bool)(nil))
	check(t, f.m.SetAutoResume(f.ctx, root, false))
	equal(t, dispatch("two", "Do two.").AutoResume, new(false))
	// Changing the root later does not move children that exist already.
	check(t, f.m.SetAutoResume(f.ctx, root, true))
	equal(t, f.get(first.ID).Session.AutoResume, (*bool)(nil))
}

func TestASessionWrittenBeforeTheSettingExistedReadsAsOn(t *testing.T) {
	f := newFixture(t)
	written, err := json.Marshal(f.create(request("old", "")).Session)
	check(t, err)
	if strings.Contains(string(written), `"auto_resume"`) {
		t.Fatal(string(written))
	}
	var parsed proto.Session
	check(t, json.Unmarshal(written, &parsed))
	equal(t, parsed.AutoResume, (*bool)(nil))
	equal(t, resumesByItself(&parsed), true)
}

func TestAFarResetIsWaitedForWithAnEyeOnTheClock(t *testing.T) {
	const day = 24 * limitsHour
	for name, resetsAt := range map[string]int64{"centuries": limitsT0 + 400*365*day, "the last": math.MaxInt64} {
		t.Run(name, func(t *testing.T) {
			onFakeTime(t, func(t *testing.T) {
				clock := core.NewManualClock(limitsT0)
				f := start(t, t.TempDir(), timedOn(clock, resumeMinDelay))
				id, agent, _ := f.onLimit(nil, &resetsAt)
				time.Sleep(3 * 24 * time.Hour)
				agent.wantNothingLater(t)
				equal(t, f.get(id).Session.Status, proto.SessionStatusWaiting)
				// The machine's clock was put right: the reset is over.
				clock.Set(math.MaxInt64)
				time.Sleep(24 * time.Hour)
				agent.wantInput(t, agents.UserMessage("go"))
			})
		})
	}
}
