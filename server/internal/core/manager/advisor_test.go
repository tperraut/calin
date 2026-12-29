package manager

import (
	"encoding/json/v2"
	"strings"
	"testing"

	"calin/internal/agents"
	"calin/internal/core"
	"calin/internal/proto"
)

func TestATaskStartsWithoutTheAdvisorUnlessItAsksForIt(t *testing.T) {
	f := newFixture(t)
	created := f.create(request("go", "puppet"))
	equal(t, created.Session.Advisor, (*bool)(nil))
	equal(t, f.agent().params.Advisor, false)

	wanted := request("again", "puppet")
	wanted.Advisor = new(true)
	equal(t, f.create(wanted).Session.Advisor, new(true))
	equal(t, f.agent().params.Advisor, true)
}

func TestAChangeAppliesAtTheNextStartAndNeverRestartsARunningAgent(t *testing.T) {
	f := newFixture(t)
	id, agent := f.puppet("go")
	equal(t, agent.params.Advisor, false)
	agent.emit(t, agents.TurnEnded{})
	events := f.until(id, 0, proto.SessionStatusReview)

	check(t, f.m.SetAdvisor(f.ctx, id, true))
	// The same again records nothing.
	check(t, f.m.SetAdvisor(f.ctx, id, true))
	session := f.get(id).Session
	equal(t, session.Advisor, new(true))
	equal(t, session.HeadSeq, uint64(len(events)+1))
	// The running agent is left alone: nothing was sent to it.
	agent.wantNoInput(t)

	// Once it has exited, the next start has the advisor. The exit is on record before the message:
	// else the message could reach the old agent.
	f.exitAgent(agent)
	f.send(id, "more")
	second := f.agent()
	equal(t, second.params.Advisor, true)
	equal(t, second.params.Prompt, "more")
}

func TestAChildSessionNeverHasTheAdvisorWhateverItsTaskSays(t *testing.T) {
	s := startOnAPI(t, proto.PermissionModeAutonomous)
	equal(t, s.agent.params.Advisor, false)
	check(t, s.m.SetAdvisor(s.ctx, s.id, true))
	child, agent := s.dispatchChild("one", "Do one.")
	equal(t, agent.params.Advisor, false)
	equal(t, child.Advisor, (*bool)(nil))

	// The option is the task's: a child session refuses a change.
	refused(t, s.m.SetAdvisor(s.ctx, child.ID, true), core.Conflict, "")
	refused(t, s.m.SetAdvisor(s.ctx, "missing", true), core.NotFound, "")
}

func TestTheChangeIsOneEventAndASessionWrittenBeforeItReadsAsOff(t *testing.T) {
	f := newFixture(t)
	created := f.create(request("old", "")).Session
	written, err := json.Marshal(created)
	check(t, err)
	equal(t, strings.Contains(string(written), `"advisor"`), false)
	var parsed proto.Session
	check(t, json.Unmarshal(written, &parsed))
	equal(t, parsed.Advisor, (*bool)(nil))

	f.until(created.ID, 0, proto.SessionStatusReview)
	check(t, f.m.SetAdvisor(f.ctx, created.ID, true))
	check(t, f.m.SetAdvisor(f.ctx, created.ID, false))
	var changes []string
	for _, one := range labels(f.log(created.ID)) {
		if strings.HasPrefix(one, "advisor_changed") {
			changes = append(changes, one)
		}
	}
	equal(t, changes, []string{"advisor_changed:true", "advisor_changed:false"})
}
