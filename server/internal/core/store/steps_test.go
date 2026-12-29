package store

import (
	"testing"

	"calin/internal/proto"
)

func TestAStepStartsWhenItFirstRunsAndFinishesOnce(t *testing.T) {
	was := func(state proto.StepState, started, finished *int64) *proto.TaskStep {
		return &proto.TaskStep{State: state, StartedAt: started, FinishedAt: finished}
	}
	at := func(ms int64) *int64 { return &ms }
	running := was(proto.StepStateRunning, at(5), nil)
	for _, c := range []struct {
		name              string
		was               *proto.TaskStep
		state             proto.StepState
		ts                int64
		started, finished *int64
	}{
		{"pending", nil, proto.StepStatePending, 5, nil, nil},
		{"first run", nil, proto.StepStateRunning, 5, at(5), nil},
		{"waits on the user", running, proto.StepStateNeedsUser, 9, at(5), nil},
		{"done", running, proto.StepStateDone, 12, at(5), at(12)},
		{"done again", was(proto.StepStateDone, at(5), at(12)), proto.StepStateDone, 20, at(5), at(12)},
		{"never ran", nil, proto.StepStateFailed, 7, at(7), at(7)},
		{"runs after it failed", was(proto.StepStateFailed, at(5), at(12)), proto.StepStateRunning, 30, at(5), nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			started, finished := stepTimes(c.was, c.state, c.ts)
			same(t, []*int64{started, finished}, []*int64{c.started, c.finished})
		})
	}
}
