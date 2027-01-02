package manager

import (
	"context"
	"errors"
	"runtime"
	"testing"

	"calin/internal/core"
	"calin/internal/proto"
)

// preparingBroken is a preparation of a repo called `api` that panics: its manager has no store.
func preparingBroken(d *driver) *job[prepared] {
	broken := &Manager{background: d.m.background}
	return broken.prepareRepos([]attachPlan{{sessionID: d.id, repo: proto.Repo{ID: "r1", Name: "api"}, mode: proto.RepoModeWrite}})
}

func TestAPreparationThatPanicsFailsTheSessionAndStartsNoAgent(t *testing.T) {
	f := newFixture(t)
	id, agent := f.puppet("work")
	f.settleTurn(agent)
	f.exitAgent(agent)
	after := f.headOf(id)
	check(t, f.m.tell(f.ctx, id, func(d *driver) error {
		d.preparation = &preparation{job: preparingBroken(d), input: &input{text: "go on"}}
		return nil
	}))
	events := f.until(id, after, proto.SessionStatusFailed)
	const why = "could not prepare repo api: storage: task panicked with message \"runtime error: invalid memory address or nil pointer dereference\""
	wantLabels(t, events, "error:"+why, "session_status:failed")
	f.wantNoStart()
}

func TestAnAttachThatPanicsIsAnErrorForItsCallerAndTheNextGoesOn(t *testing.T) {
	s := startOnAPI(t, proto.PermissionModeAutonomous)
	web := s.repo("web")
	before := s.head()
	wanted := &attachRequest{request: attach(web), reply: newReply[proto.SessionRepo]()}
	check(t, s.m.tell(s.ctx, s.id, func(d *driver) error {
		d.attach.current = &attaching{job: preparingBroken(d), wanted: wanted}
		return nil
	}))
	_, err := wanted.reply.wait(s.ctx)
	if !core.IsKind(err, core.IO) {
		t.Fatalf("the caller got %v", err)
	}
	equal(t, s.add(attach(web)).Name, "web")
	wantLabels(t, s.after(s.id, before), "repo_attached:web")
	s.wantStatus(proto.SessionStatusRunning)
}

func TestASetupThatPanicsIsAFailedSetup(t *testing.T) {
	var none context.Context
	item := proto.Item{ID: "setup-1", Status: proto.ItemStatusRunning, Content: &proto.ContentTool{Name: "setup"}}
	ended := runSetup(none, item, "api", t.TempDir(), "true", patience, nil)
	equal(t, ended.item.Status, proto.ItemStatusFailed)
	startsWith(t, ended.failure, "the setup command of api could not be run: storage: task panicked with message ")
}

func TestAJobSaysHowItEndedAndOnlyWorkThatReturnedNothingWrongSucceeded(t *testing.T) {
	failure := errors.New("failed")
	works := map[string]func() error{
		"nil":        func() error { return nil },
		"failed":     func() error { return failure },
		"panicked":   func() error { panic("out of order") },
		"left early": func() error { runtime.Goexit(); return nil },
	}
	want := map[string]string{
		"nil":        "",
		"failed":     "failed",
		"panicked":   `storage: task panicked with message "out of order"`,
		"left early": "storage: the task did not run to its end",
	}
	said := func(err error) string {
		if err != nil {
			return err.Error()
		}
		return ""
	}
	b := newBackground()
	for name, work := range works {
		j := startJob(b, func(_ context.Context, report func(string) bool) error {
			report("step")
			return work()
		}, said)
		equal(t, []string{<-j.results, <-j.results}, []string{"step", want[name]})
		j.leave()
	}
	b.wait()
	never := startJob(b, func(context.Context, func(string) bool) error { return nil }, said)
	equal(t, <-never.results, "storage: the task did not run to its end")
	never.leave()
}
