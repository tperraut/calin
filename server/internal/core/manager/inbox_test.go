package manager

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"calin/internal/agents"
	"calin/internal/core"
	"calin/internal/proto"
)

// What the user sent and answered is owed until it is done or ended, whichever way a turn, an agent, a
// place in the queue or the server ends. The storms look for more of these at random.

// claudeScript is a Claude Code stand-in: body follows the start of mergingCLI up to where it first has
// the text until names.
func claudeScript(t *testing.T, before func(string) string, until, body string) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "claude")
	script, _, found := strings.Cut(mergingCLI, until)
	if !found {
		t.Fatalf("the script has no %q", until)
	}
	check(t, os.WriteFile(bin, []byte(before(script)+body), 0o700))
	return bin
}

func TestALimitSaidBeforeThePromptWasReadAndAnExitHandTheTurnOverOnce(t *testing.T) {
	bin := claudeScript(t, func(script string) string { return script }, "next; echo_read", `next
if [ -e "$0.once" ]; then
  echo "$line" >> "$0.sent"; echo_read
  echo '{"type":"result","subtype":"success"}'
  next; echo "$line" >> "$0.sent"; echo_read
  echo '{"type":"result","subtype":"success"}'
  cat >/dev/null
else
  touch "$0.once"
  echo_read
  echo '{"type":"result","subtype":"success"}'
  next
  echo '{"type":"result","subtype":"error","is_error":true,"result":"usage limit reached"}'
  exit 1
fi
`)
	f := start(t, t.TempDir(), options{runners: []agents.Runner{agents.ClaudeRunner{Bin: bin}}})
	id := f.session("hello", agents.ClaudeID)
	f.until(id, 0, nowReview)
	f.send(id, "do this once")
	seq := lastSeq(f.until(id, 0, nowWaiting))
	f.events(id, seq, isLabel("agent_status:done"))
	check(t, f.m.Resume(f.ctx, id))
	f.until(id, seq, nowReview)
	sent, err := os.ReadFile(bin + ".sent")
	check(t, err)
	equal(t, strings.Count(string(sent), "do this once"), 1)
}

func TestAMessageTheSpentAgentReadsWhileItStopsGoesToTheFallback(t *testing.T) {
	signedIn := func(script string) string {
		return strings.Replace(script, "#!/bin/sh\n", "#!/bin/sh\ncase \"$*\" in *--replay-user-messages*) ;; *) exit 0;; esac\n", 1)
	}
	bin := claudeScript(t, signedIn, "known=0", `next
echo '{"type":"result","subtype":"error","is_error":true,"result":"usage limit reached"}'
printf '%s\n' "$line" | sed 's/^{/{"isReplay":true,/'
cat >/dev/null
`)
	f := start(t, t.TempDir(), options{runners: []agents.Runner{agents.ClaudeRunner{Bin: bin}}})
	f.fallBackOn(pairOf("puppet", ""))
	id := f.session("hello", agents.ClaudeID)
	f.events(id, 0, isStarted("t1"))
	f.send(id, "also check refunds")
	fallback := f.agentOf(id)
	_, now, _ := strings.Cut(fallback.params.Prompt, "\n\nNow:\n\n")
	if now == "hello" {
		// Read too late for the turn: it follows it.
		fallback.emit(t, agents.TurnEnded{})
		fallback.wantInput(t, agents.UserMessage("also check refunds"))
		return
	}
	equal(t, now, "hello\n\nalso check refunds")
}

func TestAStopEndsTheHeldTurnWhateverTheUserSendsMeanwhile(t *testing.T) {
	onFakeTime(t, func(t *testing.T) {
		f := newFixture(t)
		id, agent, _ := f.onLimit(new(false), nil)
		stopped := async(func() error { return f.m.Stop(f.ctx, id) })
		agent.wantInput(t, agents.Stop{})
		sent := async(func() error { return f.message(id, "new task") })
		synctest.Wait()
		agent.emit(t, agents.Exited{})
		check(t, finish(t, stopped))
		check(t, finish(t, sent))
		again := f.agentOf(id)
		equal(t, again.params.Prompt, "new task")
		again.emit(t, agents.TurnEnded{})
		synctest.Wait()
		again.wantNoInput(t)
	})
}

func TestAnAnswerThatWaitsForASlotReachesTheSubagentThoughTheTurnIsOver(t *testing.T) {
	for _, next := range []string{"interrupt", "message"} {
		t.Run(next, func(t *testing.T) {
			onFakeTime(t, func(t *testing.T) {
				f := queueOf(t, 1)
				id, agent := f.createRunning("first")
				agent.emit(t, agents.SubagentStart{Key: "s1", Role: "general-purpose"}, subagentAsks("p1"))
				f.until(id, 0, nowWaiting)
				_, other := f.createRunning("second")
				if next == "message" {
					f.send(id, "more")
				}
				f.allow(id, "p1")
				f.wantStatuses([]string{id}, nowQueued)
				if next == "interrupt" {
					check(t, f.m.Interrupt(f.ctx, id))
					agent.wantInput(t, agents.Interrupt{})
				}
				agent.emit(t, agents.TurnEnded{})
				synctest.Wait()
				f.settleTurn(other)
				if next == "message" {
					agent.wantInput(t, agents.UserMessage("more"))
				}
				agent.wantInput(t, decided("p1", proto.PermissionDecisionAllow, nil))
			})
		})
	}
}

func TestAnInterruptRefusesWhatABackgroundSubagentAsks(t *testing.T) {
	f := newFixture(t)
	id, agent := f.createRunning("first")
	agent.emit(t, agents.SubagentStart{Key: "s1", Role: "general-purpose"}, subagentAsks("p1"))
	f.until(id, 0, nowWaiting)
	check(t, f.m.Interrupt(f.ctx, id))
	// It lives on after the turn, and waits for an answer.
	agent.wantInput(t, decided("p1", proto.PermissionDecisionDeny, new(toldNoTurn)))
	agent.wantInput(t, agents.Interrupt{})
}

func TestAnExitKeepsThePlaceInTheQueueOfATurnThatWaitsForASlot(t *testing.T) {
	for name, exit := range map[string]agents.Exited{"clean": {}, "with an error": exitedWith("lost")} {
		for _, resumed := range []string{"by hand", "by the timer"} {
			t.Run(name+", resumed "+resumed, func(t *testing.T) {
				onFakeTime(t, func(t *testing.T) {
					f := start(t, t.TempDir(), timed(resumeMinDelay))
					f.limitTo(1)
					byTimer := resumed == "by the timer"
					id, agent, _ := f.onLimit(&byTimer, new(limitsT0+5000))
					_, other := f.createRunning("second")
					if byTimer {
						time.Sleep(10 * time.Second)
						synctest.Wait()
					} else {
						check(t, f.m.Resume(f.ctx, id))
					}
					f.wantStatuses([]string{id}, nowQueued)
					agent.emit(t, exit)
					synctest.Wait()
					f.settleTurn(other)
					again := f.agentOf(id)
					equal(t, again.params.Prompt, "go")
					synctest.Wait()
					f.wantStatuses([]string{id}, nowRunning)
				})
			})
		}
	}
}

func TestARestartDuringTheWaitKeepsTheHeldTurnAndWhatWaitsBehindIt(t *testing.T) {
	f := newFixture(t)
	id, agent := f.callingTurn()
	f.send(id, "second")
	agent.wantInput(t, agents.UserMessage("second"))
	f.runsOut(agent, 0, new(farReset))
	f = f.restart(options{})
	f.send(id, "third")
	again := f.agentOf(id)
	equal(t, again.params.Prompt, "first")
	again.emit(t, agents.InputTaken{}, agents.TurnEnded{})
	for _, text := range []string{"second", "third"} {
		again.wantInput(t, agents.UserMessage(text))
		again.emit(t, agents.InputTaken{}, agents.TurnEnded{})
	}
	f.until(id, again.params.StartSeq, nowReview)
	again.wantNoInput(t)
}

func TestARestartHandsACutTurnOverNoMoreOftenThanWithoutOne(t *testing.T) {
	told := map[bool][]string{}
	for _, restarts := range []bool{false, true} {
		f := newFixture(t)
		id, agent := f.callingTurn()
		agent.emit(t, agents.NativeSession{ID: "conversation-1"})
		f.send(id, "second")
		agent.wantInput(t, agents.UserMessage("second"))
		// It read both and acted on them before the limit.
		call := toolItem("t1", proto.ToolKindExecute, proto.ItemStatusCompleted)
		agent.event(t, &proto.EventItemCompleted{Item: call})
		agent.emit(t, agents.InputTaken{}, callStarted("t2"))
		call.ID = "t2"
		agent.event(t, &proto.EventItemCompleted{Item: call})
		// Twice, as the limit may come back.
		for range 2 {
			f.runsOut(agent, f.headOf(id), new(farReset))
			if restarts {
				f = f.restart(options{})
			}
			check(t, f.m.Resume(f.ctx, id))
			if restarts {
				agent = f.agentOf(id)
				equal(t, agent.params.Resume, new("conversation-1"))
				told[restarts] = append(told[restarts], agent.params.Prompt)
			} else {
				told[restarts] = append(told[restarts], string(agent.input(t).(agents.UserMessage)))
			}
			agent.emit(t, agents.InputTaken{})
		}
		rested := f.headOf(id)
		agent.emit(t, agents.TurnEnded{})
		f.until(id, rested, nowReview)
		agent.wantNoInput(t)
		f.wantNoStart()
	}
	equal(t, told[false], []string{"first\n\nsecond", "first\n\nsecond"})
	equal(t, told[true], told[false])
}

func TestAMessageAnOldLogStillSaysToWaitIsNotSentAgainAfterARestart(t *testing.T) {
	f := newFixture(t)
	id, agent := f.puppet("go")
	asked := f.until(id, 0, nowRunning)[1]
	_, err := f.m.record(f.ctx, id, &proto.EventInputQueued{InputID: asked.ID, Until: proto.InputWaitTurnEnd})
	check(t, err)
	f.settleTurn(agent)
	agent.emit(t, ranOutOfFiveHours())
	f.until(id, 0, nowWaiting)
	f = f.restart(options{})
	check(t, f.m.Resume(f.ctx, id))
	again := f.agentOf(id)
	equal(t, again.params.Prompt, goOn)
	f.settleTurn(again)
	again.wantNoInput(t)
}

func TestATurnTheAgentBeganByItselfIsAskedToGoOnAfterARestart(t *testing.T) {
	f := newFixture(t)
	id, agent := f.puppet("go")
	agent.emit(t, agents.TurnEnded{}, ranOutOfFiveHours())
	f.until(id, 0, nowWaiting)
	f = f.restart(options{})
	check(t, f.m.Resume(f.ctx, id))
	equal(t, f.agentOf(id).params.Prompt, goOn)
}

func TestAMessageOfACutTurnThatHoldsOthersCannotBeTakenBack(t *testing.T) {
	onFakeTime(t, func(t *testing.T) {
		f := newFixture(t)
		f.limitTo(1)
		id, agent := f.callingTurn()
		f.send(id, "second")
		agent.wantInput(t, agents.UserMessage("second"))
		agent.emit(t, agents.InputTaken{})
		f.runsOut(agent, 0, new(farReset))
		_, other := f.createRunning("other")
		check(t, f.m.Resume(f.ctx, id))
		f.wantStatuses([]string{id}, nowQueued)
		// The agent read both: taking one back is not to take the other with it.
		for _, event := range f.log(id) {
			if _, sent := event.Body.(*proto.EventUserMessage); sent {
				_, err := f.m.WithdrawMessage(f.ctx, id, event.ID)
				refused(t, err, core.Conflict, alreadyTaken().Error())
			}
		}
		f.settleTurn(other)
		agent.wantInput(t, agents.UserMessage("first\n\nsecond"))
	})
}

func TestTakingBackTheHeldTurnWhileItWaitsForASlotLeavesTheSessionAtRest(t *testing.T) {
	onFakeTime(t, func(t *testing.T) {
		f := queueOf(t, 1)
		id, _, events := f.onLimit(new(false), nil)
		f.createRunning("second")
		check(t, f.m.Resume(f.ctx, id))
		_, err := f.m.WithdrawMessage(f.ctx, id, events[1].ID)
		check(t, err)
		f.wantStatuses([]string{id}, nowReview)
	})
}

func TestARefusedResumeOnAnotherRunnerLeavesNoTurnBehind(t *testing.T) {
	onFakeTime(t, func(t *testing.T) {
		f := newFixture(t)
		id, agent := f.puppet("go")
		agent.emit(t, agents.NativeSession{ID: "conversation-1"}, exitedWith("lost"))
		f.until(id, 0, proto.SessionStatusFailed)
		refused(t, f.m.ResumeOn(f.ctx, id, proto.ResumeRequest{Runner: new("nosuch")}), core.Conflict, "")
		f.send(id, "new task")
		again := f.agentOf(id)
		equal(t, again.params.Prompt, "new task")
		f.settleTurn(again)
		again.wantNoInput(t)
	})
}

func TestAResumeAfterARestartBringsADeletedWorktreeBack(t *testing.T) {
	f := newFixture(t)
	repo := f.register(t.TempDir(), "api")
	id := f.createIn("go", attach(repo))
	f.runsOut(f.agentOf(id), 0, new(farReset))
	f = f.restart(options{})
	check(t, os.RemoveAll(f.get(id).Repos[0].Path))
	check(t, f.m.Resume(f.ctx, id))
	again := f.agentOf(id)
	equal(t, again.params.Prompt, "go")
	_, err := os.Stat(filepath.Join(again.params.Cwd, "README.md"))
	check(t, err)
}

func TestAHeldTurnGoesToTheFallbackInItsOwnWordsAfterAnOverload(t *testing.T) {
	o := startOverloadable(t, "a")
	o.fallBackOn(pairOf("custom", ""))
	id := o.root.params.SessionID
	o.root.inConversation(t)
	o.root.emit(t, callStarted("t1"), agents.Overloaded, agents.Overloaded)
	o.root.wantInput(t, agents.Interrupt{})
	next := o.switched(o.root, "b")
	equal(t, next.params.Prompt, continueTurn)
	next.emit(t, ranOutOfFiveHours(), agents.TurnEnded{})
	next.obeyStop(t)
	fallback := o.agentOf(id)
	_, now, _ := strings.Cut(fallback.params.Prompt, "\n\nNow:\n\n")
	equal(t, now, "publish once")
}

func TestTakingBackAMessageThatWaitedForASlotLeavesTheLimitWaitArmed(t *testing.T) {
	onFakeTime(t, func(t *testing.T) {
		f := start(t, t.TempDir(), timed(resumeMinDelay))
		f.limitTo(1)
		id, agent, _ := f.onLimit(nil, new(limitsT0+5000))
		_, other := f.createRunning("second")
		f.send(id, "on second thought")
		f.wantStatuses([]string{id}, nowQueued)
		log := f.log(id)
		_, err := f.m.WithdrawMessage(f.ctx, id, bodiesOf[*proto.EventInputQueued](log)[0].InputID)
		check(t, err)
		equal(t, f.get(id).Session.Attention, new(proto.AttentionLimit))
		f.wantDue(id, limitsT0+5000+resumeMargin)
		f.settleTurn(other)
		time.Sleep(10 * time.Second)
		synctest.Wait()
		agent.wantInput(t, agents.UserMessage("go"))
	})
}

func TestARefusedResumeOnAnotherRunnerLeavesTheTimerArmed(t *testing.T) {
	onFakeTime(t, func(t *testing.T) {
		f := start(t, t.TempDir(), timed(resumeMinDelay))
		id, agent, _ := f.onLimit(nil, new(limitsT0+5000))
		refused(t, f.m.ResumeOn(f.ctx, id, proto.ResumeRequest{Runner: new("nosuch")}), core.Conflict, "")
		f.wantDue(id, limitsT0+5000+resumeMargin)
		time.Sleep(10 * time.Second)
		synctest.Wait()
		agent.wantInput(t, agents.UserMessage("go"))
	})
}

// rustLogs writes the recorded logs (`testdata/logs.jsonl`, first written by the Rust server) as the
// sessions of a data directory, and gives their ids.
func rustLogs(t *testing.T, dir string) []string {
	t.Helper()
	recorded, err := os.ReadFile(recordedLogs)
	check(t, err)
	var ids []string
	scenarios, scenario := 0, ""
	logs := map[string]*strings.Builder{}
	for line := range strings.Lines(string(recorded)) {
		var one struct {
			Scenario string         `json:"scenario"`
			Event    jsontext.Value `json:"event"`
		}
		check(t, json.Unmarshal([]byte(line), &one))
		if one.Scenario != scenario {
			scenario = one.Scenario
			scenarios++
		}
		event := recordedID.ReplaceAllStringFunc(string(one.Event), func(name string) string {
			number, _ := strconv.Atoi(name[1:])
			return fmt.Sprintf("01ARZ3NDEKTSV4RRF%02d%07d", scenarios, number)
		})
		event = strings.NewReplacer(`"TIME"`, "1798000000000", "COMMIT", strings.Repeat("a", 40), "HOME", dir).Replace(event)
		var about struct {
			SessionID string `json:"session_id"`
		}
		check(t, json.Unmarshal([]byte(event), &about))
		if logs[about.SessionID] == nil {
			logs[about.SessionID] = &strings.Builder{}
			ids = append(ids, about.SessionID)
		}
		logs[about.SessionID].WriteString(event + "\n")
	}
	for id, log := range logs {
		writeFile(t, filepath.Join(dir, "sessions", id), "events.ndjson", log.String())
	}
	return ids
}

var recordedID = regexp.MustCompile(`#\d+`)

func TestTheLogsOfTheRustServerOweNothingAtRest(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	check(t, err)
	ids := rustLogs(t, dir)
	f := start(t, dir, options{})
	atRest, working := 0, 0
	for _, id := range ids {
		events := f.log(id)
		equal(t, f.get(id).Session.Status.IsSettled(), true)
		check(t, f.m.tell(f.ctx, id, func(d *driver) error {
			status := proto.SessionStatusQueued
			// As if the server had been started again at any point of the log.
			for at, event := range events {
				if moved, ok := event.Body.(*proto.EventSessionStatus); ok {
					status = moved.Status
				}
				d.inbox = inbox{}
				d.replayInputs(events[:at+1])
				owed := d.inbox.first(inputHeld)
				if !status.IsSettled() {
					working++
				} else if atRest++; len(d.inbox.inputs) != 1 || owed == nil || len(owed.ids) > 0 {
					t.Errorf("%s owes something at event %d, %s", id, at+1, label(event))
				}
			}
			d.inbox = inbox{}
			return nil
		}))
		equal(t, f.headOf(id), uint64(len(events)))
		f.wantNoTimer(id)
	}
	f.wantNoStart()
	t.Logf("%d sessions, %d points at rest, %d at work", len(ids), atRest, working)
	if atRest < 20 || working < 600 {
		t.Fatal("the logs cover too little")
	}
}

func TestTakingBackEveryMessageThatWaitsForASlotPutsTheSessionBackAsItWas(t *testing.T) {
	for _, was := range []proto.SessionStatus{nowReview, proto.SessionStatusCancelled} {
		t.Run(string(was), func(t *testing.T) {
			onFakeTime(t, func(t *testing.T) {
				f := newFixture(t)
				f.limitTo(1)
				id, agent := f.puppet("first")
				f.settleTurn(agent)
				if was == proto.SessionStatusCancelled {
					f.send(id, "again")
					agent.wantInput(t, agents.UserMessage("again"))
					stopped := async(func() error { return f.m.Stop(f.ctx, id) })
					agent.obeyStop(t)
					check(t, finish(t, stopped))
				}
				f.createRunning("other")
				f.send(id, "second")
				f.send(id, "third")
				f.wantStatuses([]string{id}, nowQueued)
				for _, event := range f.log(id) {
					if sent, ok := event.Body.(*proto.EventUserMessage); ok && (sent.Text == "second" || sent.Text == "third") {
						_, err := f.m.WithdrawMessage(f.ctx, id, event.ID)
						check(t, err)
					}
				}
				f.wantStatuses([]string{id}, was)
			})
		})
	}
}

func TestAMessageThatLetsOthersGoFirstIsOnRecordAsWaiting(t *testing.T) {
	f := newFixture(t)
	id, agent := f.puppet("first")
	f.send(id, "second")
	f.runsOut(agent, 0, new(farReset))
	// Something waits behind the held turn: all run in their order.
	f.send(id, "third")
	agent.wantInput(t, agents.UserMessage("first"))
	f.runsOut(agent, f.headOf(id), new(farReset))
	f = f.restart(options{})
	check(t, f.m.Resume(f.ctx, id))
	again := f.agentOf(id)
	equal(t, again.params.Prompt, "first")
	for _, text := range []string{"second", "third"} {
		again.emit(t, agents.TurnEnded{})
		again.wantInput(t, agents.UserMessage(text))
	}
	f.settleTurn(again)
	again.wantNoInput(t)
}

func TestAMessageReadDuringTheWaitStaysWithTheCutTurnWhenANewOneGoesFirst(t *testing.T) {
	onFakeTime(t, func(t *testing.T) {
		f := newFixture(t)
		id, agent := f.callingTurn()
		f.send(id, "second")
		agent.wantInput(t, agents.UserMessage("second"))
		f.runsOut(agent, 0, new(farReset))
		agent.emit(t, agents.InputTaken{})
		synctest.Wait()
		for _, text := range []string{"third", "first\n\nsecond"} {
			if text == "third" {
				f.send(id, text)
			}
			agent.wantInput(t, agents.UserMessage(text))
			agent.emit(t, agents.InputTaken{}, agents.TurnEnded{})
		}
		synctest.Wait()
		f.wantStatuses([]string{id}, nowReview)
		agent.wantNoInput(t)
	})
}
