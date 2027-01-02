package manager

import (
	"slices"
	"testing"
	"time"

	"calin/internal/agents"
	"calin/internal/core/store"
	"calin/internal/proto"
)

// wantAttention checks what a session's row says it waits on, in its detail and in the list.
func (f *fixture) wantAttention(id string, want proto.Attention) {
	f.t.Helper()
	equal(f.t, f.get(id).Session.Attention, &want)
	listed, err := f.m.List(f.ctx)
	check(f.t, err)
	at := slices.IndexFunc(listed, func(session proto.Session) bool { return session.ID == id })
	if at < 0 {
		f.t.Fatalf("%s is not listed", id)
	}
	equal(f.t, listed[at].Attention, &want)
}

func TestAPermissionRequestThenReviewShowOnTheRow(t *testing.T) {
	f := start(t, t.TempDir(), options{dryRun: true})
	created := f.create(requestIn(proto.PermissionModeAsk, "ask me", ""))
	equal(t, created.Session.Attention, new(proto.AttentionWorking))
	id := created.Session.ID
	_, _, asked := f.waitingRequest(id, 0)
	f.wantAttention(id, proto.AttentionPermission)

	seen := f.headOf(id)
	check(t, f.m.ResolvePermission(f.ctx, id, asked.ID, proto.PermissionDecisionDeny, nil))
	// The mock asks once more (an edit); deny that too and let it end.
	_, _, again := f.waitingRequest(id, seen)
	check(t, f.m.ResolvePermission(f.ctx, id, again.ID, proto.PermissionDecisionDeny, nil))
	f.until(id, seen, proto.SessionStatusReview)
	f.wantAttention(id, proto.AttentionReview)
}

func TestALeadOutOfItsPlanShowsLimitAndAStopShowsStopped(t *testing.T) {
	f := start(t, t.TempDir(), options{dryRun: true})
	id := f.session("work demo: limit", "")
	f.until(id, 0, proto.SessionStatusWaiting)
	f.wantAttention(id, proto.AttentionLimit)
	check(t, f.m.Stop(f.ctx, id))
	f.until(id, 0, proto.SessionStatusCancelled)
	f.wantAttention(id, proto.AttentionStopped)
}

func TestAFailedSessionShowsError(t *testing.T) {
	f := newFixture(t)
	id := f.session("work", "broken")
	f.until(id, 0, proto.SessionStatusFailed)
	f.wantAttention(id, proto.AttentionError)
}

func TestALeadThatRunsAndSaysNothingIsShownSilentAndLeftAlone(t *testing.T) {
	onFakeTime(t, func(t *testing.T) {
		f := newFixture(t)
		id, agent := f.puppet("work")
		_, live, err := f.m.store.SubscribeSessions(f.ctx)
		check(t, err)
		defer live.Close()
		time.Sleep(store.SilentAfter + time.Minute)
		for {
			update, err := live.Next(f.ctx)
			check(t, err)
			if *update.Session.Attention == proto.AttentionSilent {
				break
			}
		}
		f.wantAttention(id, proto.AttentionSilent)
		agent.wantNoInput(t)
		agent.emit(t, startItem("i1"), agents.TurnEnded{})
		f.until(id, 0, proto.SessionStatusReview)
		f.wantAttention(id, proto.AttentionReview)
	})
}

func TestARestartEndsTheBackgroundWorkOfATaskWhoseChildWentSilent(t *testing.T) {
	task := &proto.Session{Status: proto.SessionStatusReview, Attention: new(proto.AttentionSilent)}
	equal(t, leavesBackgroundWork(task), true)
}
