package manager

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"calin/internal/agents"
	"calin/internal/core"
	"calin/internal/core/store"
	"calin/internal/proto"
)

const (
	pullOpen = proto.PullRequestStateOpen
)

// deliverer is a task whose lead ended its first turn, and a repo GitHub speaks of.
type deliverer struct {
	*fixture
	repo proto.Repo
	id   string
	lead *puppetAgent
}

func newDeliverer(t *testing.T) *deliverer {
	t.Helper()
	f := newFixture(t)
	d := &deliverer{fixture: f, repo: f.register(t.TempDir(), "api")}
	d.id, d.lead = f.puppet("Fix the parser")
	d.lead.emit(t, agents.NativeSession{ID: "talk"}, agents.TurnEnded{})
	f.until(d.id, 0, proto.SessionStatusReview)
	return d
}

func (d *deliverer) link(id string, number uint32, origin proto.LinkOrigin) {
	d.t.Helper()
	link := proto.WorkLink{SessionID: id, RepoID: d.repo.ID, Kind: proto.WorkKindPullRequest, Number: number, Title: "Fix it", URL: listedPull(number, pullOpen).URL, Origin: origin, LinkedAt: nowMS()}
	before, err := d.m.recordLink(d.ctx, link, nil, nil)
	check(d.t, err)
	equal(d.t, before, (*proto.WorkLink)(nil))
}

func (d *deliverer) followUp(text string) {
	d.t.Helper()
	head := d.get(d.id).Session.HeadSeq
	d.send(d.id, text)
	d.lead = d.agent()
	d.until(d.id, head, proto.SessionStatusRunning)
}

func (d *deliverer) archive(archived bool) {
	d.t.Helper()
	check(d.t, d.m.SetArchived(d.ctx, d.id, archived))
	if archived && d.lead != nil {
		d.lead.obeyStop(d.t)
		d.lead = nil
	}
}

func (d *deliverer) reload() {
	d.t.Helper()
	d.fixture = d.restart(options{})
	d.lead = nil
}

func lastStatusIn(events []*proto.Event) *proto.EventSessionStatus {
	moves := bodiesOf[*proto.EventSessionStatus](events)
	return moves[len(moves)-1]
}

func (d *deliverer) pull(number uint32) proto.WorkRef {
	return itemRef(d.repo, proto.WorkKindPullRequest, number)
}

func tick() { time.Sleep(3 * time.Millisecond) }

func TestArchivingMakesASessionDoneFromEveryStatusItIsArchivedIn(t *testing.T) {
	d := newDeliverer(t)
	failed := d.session("x", "broken")
	d.until(failed, 0, proto.SessionStatusFailed)
	stopped, agent := d.puppet("y")
	stop := async(func() error { return d.m.Stop(d.ctx, stopped) })
	agent.obeyStop(t)
	check(t, finish(t, stop))
	for _, id := range []string{failed, stopped} {
		check(t, d.m.SetArchived(d.ctx, id, true))
		equal(t, d.get(id).Session.Status, proto.SessionStatusDone)
		refused(t, d.message(id, "go on"), core.Conflict, "the session is archived: unarchive it first")
		check(t, d.m.SetArchived(d.ctx, id, false))
		equal(t, d.get(id).Session.Status, proto.SessionStatusReview)
	}
	d.archive(true)
	d.archive(false)
	events := d.log(d.id)
	wantLabels(t, events[len(events)-5:], "session_archived:true", "session_status:done", "agent_status:done", "session_archived:false", "session_status:review")
	d.followUp("go on")
	equal(t, orEmpty(d.lead.params.Resume), "talk")
}

func TestArchivingKeepsTheBackgroundWorkOfASession(t *testing.T) {
	d := newDeliverer(t)
	d.saysAtRest(d.id, d.lead, agents.SubagentStart{Key: "s1", Role: "general-purpose", Description: "look around"})
	check(t, d.m.SetArchived(d.ctx, d.id, true))
	equal(t, d.get(d.id).Session.Status, proto.SessionStatusDone)
	d.lead.wantNoInput(t)
	d.saysAtRest(d.id, d.lead, agents.SubagentEnded{Key: "s1", OK: true})
	d.lead.emit(t, exitedWith("gone"))
	eventually(t, "the driver ended", func() bool { return !d.m.hasDriver(d.id) })
	equal(t, d.get(d.id).Session.Status, proto.SessionStatusDone)
}

func TestAReportToAnArchivedTaskWakesNobody(t *testing.T) {
	d := newDeliverer(t)
	d.archive(true)
	message := proto.AgentMessage{ID: "m1", Kind: proto.MessageKindNote, FromSessionID: d.id, ToSessionID: d.id, Body: "news"}
	check(t, d.m.tell(d.ctx, d.id, func(d *driver) error { return d.m.deliver(delivery{message: message, text: "news"}) }))
	d.untilLabel(d.id, 0, "message_received:note")
	d.stepOver(d.id)
	d.wantStatus(d.id, proto.SessionStatusDone)
	d.wantNoStart()
}

func (f *fixture) putAwayBefore(id string) {
	f.t.Helper()
	f.append(id, &proto.EventSessionArchived{Archived: true})
	tick()
}

func TestSessionsArchivedBeforeTheRuleAreMadeDoneOnceInTheOrderTheyWere(t *testing.T) {
	d := newDeliverer(t)
	d.lead.emit(t, agents.Exited{})
	failed := d.session("x", "broken")
	d.until(failed, 0, proto.SessionStatusFailed)
	kept := d.session("z", "broken")
	d.until(kept, 0, proto.SessionStatusFailed)
	d.link(failed, 1, proto.LinkOriginOpened)
	d.putAwayBefore(failed)
	d.putAwayBefore(d.id)
	lost := d.session("w", "broken")
	d.until(lost, 0, proto.SessionStatusFailed)
	d.putAwayBefore(lost)
	d.shutdown()
	check(t, os.Truncate(core.NewHome(d.dir).LogPath(lost), 0))

	type row struct {
		updated  int64
		spent    any
		archived bool
	}
	rows := func(s *store.Store) map[string]row {
		t.Helper()
		sessions, err := s.Sessions(d.ctx)
		check(t, err)
		found := map[string]row{}
		for _, session := range sessions {
			if session.ID != lost {
				found[session.ID] = row{session.UpdatedAt, shown(session.ActiveTime), session.Archived}
			}
		}
		return found
	}
	s, err := store.Open(core.NewHome(d.dir))
	check(t, err)
	before := rows(s)
	check(t, s.Close())

	d.reload()
	equal(t, rows(d.m.store), before)
	heads := map[string]uint64{}
	for id, want := range map[string]proto.SessionStatus{failed: proto.SessionStatusDone, d.id: proto.SessionStatusDone, kept: proto.SessionStatusFailed} {
		equal(t, d.get(id).Session.Status, want)
		heads[id] = d.get(id).Session.HeadSeq
	}
	equal(t, lastStatusIn(d.log(failed)).Merged, &[]proto.WorkRef{d.pull(1)})
	d.reload()
	equal(t, rows(d.m.store), before)
	for id, head := range heads {
		equal(t, d.get(id).Session.HeadSeq, head)
	}
	d.wantNoStart()
}

func TestABrokenArchivedSessionDoesNotStopTheStart(t *testing.T) {
	f := newFixture(t)
	var ids []string
	for range 2 {
		id := f.session("x", "broken")
		f.until(id, 0, proto.SessionStatusFailed)
		f.putAwayBefore(id)
		ids = append(ids, id)
	}
	f.shutdown()
	broken := core.NewHome(f.dir).LogPath(ids[0])
	check(t, os.Chmod(broken, 0o444))
	t.Cleanup(func() { _ = os.Chmod(filepath.Clean(broken), 0o644) })
	f = f.restart(options{})
	equal(t, f.get(ids[0]).Session.Status, proto.SessionStatusFailed)
	equal(t, f.get(ids[1]).Session.Status, proto.SessionStatusDone)
}
