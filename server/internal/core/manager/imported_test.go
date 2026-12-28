package manager

import (
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"calin/internal/agents"
	"calin/internal/core"
	"calin/internal/core/store"
	"calin/internal/proto"
)

const refusedImported = "this task was imported from the Rust server: it can only be read here"

// content is every file and folder under dir, with what the files hold.
func content(t *testing.T, dir string) map[string]string {
	t.Helper()
	found := map[string]string{}
	check(t, filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !entry.Type().IsRegular() {
			found[path] = entry.Type().String()
			return nil
		}
		data, err := os.ReadFile(path)
		found[path] = string(data)
		return err
	}))
	return found
}

func sameContent(t *testing.T, before, after map[string]string) {
	t.Helper()
	for path := range maps.Keys(after) {
		if _, had := before[path]; !had {
			t.Errorf("%s appeared", path)
		}
	}
	for path, was := range before {
		if now, has := after[path]; !has || now != was {
			t.Errorf("%s changed from %q to %q", path, was, now)
		}
	}
}

// leftBehind are the tasks a server left when it ended: one at each kind of stop recovery and
// background work act on.
type leftBehind struct {
	running, limited, asking, review, archived string
	repo                                       proto.Repo
	attachment                                 string
	question                                   string
}

func (f *fixture) leaveBehind() leftBehind {
	f.t.Helper()
	left := leftBehind{repo: f.register(f.t.TempDir(), "api")}
	left.running, _ = f.puppet("running")

	var agent *puppetAgent
	left.limited, agent = f.puppet("limited")
	agent.emit(f.t, agents.TurnEnded{})
	f.until(left.limited, 0, proto.SessionStatusReview)
	f.append(left.limited, &proto.EventLimits{Windows: []proto.LimitWindow{{Name: "five_hour", Refused: true, ResetsAt: new(int64(1))}}})
	f.append(left.limited, &proto.EventSessionStatus{Status: proto.SessionStatusWaiting, Reason: new(store.WaitingForReset)})

	left.asking = f.create(requestIn(proto.PermissionModeAsk, "asking", "puppet")).Session.ID
	agent = f.agent()
	question := async(func() error {
		_, err := f.m.AgentAskUser(f.ctx, core.AgentRef{SessionID: left.asking, AgentID: agent.params.AgentID}, "which?", nil)
		return err
	})
	asked := f.events(left.asking, 0, isLabel("question_asked:which?"))
	left.question = bodiesOf[*proto.EventQuestionAsked](asked)[0].Question.ID
	agent.emit(f.t, askFor("p1", ""))
	f.events(left.asking, 0, isLabel("permission_requested:Bash"))
	f.t.Cleanup(func() { <-question })

	attachment, err := f.m.StageAttachment("note.txt", []byte("a note"))
	check(f.t, err)
	left.attachment = attachment.ID
	wanted := request("review", "puppet")
	wanted.Repos = []proto.AttachRepoRequest{attach(left.repo)}
	wanted.Attachments = []string{attachment.ID}
	left.review = f.create(wanted).Session.ID
	f.agent().emit(f.t, agents.NativeSession{ID: "native"}, agents.TurnEnded{})
	f.until(left.review, 0, proto.SessionStatusReview)

	left.archived, agent = f.puppet("archived")
	agent.emit(f.t, agents.TurnEnded{})
	f.until(left.archived, 0, proto.SessionStatusReview)
	check(f.t, f.m.SetArchived(f.ctx, left.archived, true))
	return left
}

func resumingAtOnce() options {
	return options{config: func(c *Config) { c.AutoResume.Margin, c.AutoResume.MinDelay = 0, 0 }}
}

func (left *leftBehind) sessions() []string {
	return []string{left.running, left.limited, left.asking, left.review, left.archived}
}

func TestARestartTouchesNoImportedTaskAndEveryCommandOnOneIsRefused(t *testing.T) {
	f := newFixture(t)
	left := f.leaveBehind()
	f.shutdown()
	for _, id := range left.sessions() {
		writeFile(t, core.NewHome(f.dir).SessionDir(id), "imported.json", "{}")
	}
	sessions, repo := filepath.Join(f.dir, "sessions"), left.repo.Path
	before := []map[string]string{content(t, sessions), content(t, repo)}
	f = start(t, f.dir, resumingAtOnce())
	equal(t, f.m.autoResumes.get(left.limited), (*armed)(nil))
	unchanged := func() {
		t.Helper()
		sameContent(t, before[0], content(t, sessions))
		sameContent(t, before[1], content(t, repo))
	}
	unchanged()
	equal(t, f.get(left.running).Session.Status, proto.SessionStatusRunning)

	review := f.get(left.review)
	worktree := review.Repos[0]
	agent := func(id string) core.AgentRef { return core.AgentRef{SessionID: id, AgentID: f.get(id).Agents[0].ID} }
	only := func(_ any, err error) error { return err }
	other := f.register(t.TempDir(), "other")
	ref := proto.WorktreeRef{SessionID: left.review, SessionRepoID: worktree.ID}
	commands := map[string]func() error{
		"message":              func() error { return f.message(left.review, "go on") },
		"message to a limited": func() error { return f.message(left.limited, "go on") },
		"resume":               func() error { return f.m.Resume(f.ctx, left.limited) },
		"resume on":            func() error { return f.m.ResumeOn(f.ctx, left.limited, proto.ResumeRequest{Runner: new("mock")}) },
		"archive":              func() error { return f.m.SetArchived(f.ctx, left.review, true) },
		"unarchive":            func() error { return f.m.SetArchived(f.ctx, left.archived, false) },
		"model":                func() error { return f.m.SetModel(f.ctx, left.review, new("other")) },
		"effort":               func() error { return f.m.SetEffort(f.ctx, left.review, new(proto.EffortHigh)) },
		"advisor":              func() error { return f.m.SetAdvisor(f.ctx, left.review, true) },
		"auto resume":          func() error { return f.m.SetAutoResume(f.ctx, left.limited, false) },
		"rename":               func() error { return f.m.Rename(f.ctx, left.review, "other") },
		"pin":                  func() error { return f.m.SetPinned(f.ctx, left.review, true) },
		"interrupt":            func() error { return f.m.Interrupt(f.ctx, left.running) },
		"stop":                 func() error { return f.m.Stop(f.ctx, left.running) },
		"stop in review":       func() error { return f.m.Stop(f.ctx, left.review) },
		"permission": func() error {
			return f.m.ResolvePermission(f.ctx, left.asking, "p1", proto.PermissionDecisionAllow, nil)
		},
		"answer":              func() error { return f.m.AnswerQuestion(f.ctx, left.asking, left.question, "this", nil) },
		"withdraw":            func() error { return only(f.m.WithdrawMessage(f.ctx, left.running, "any")) },
		"attach":              func() error { return only(f.m.AttachRepo(f.ctx, left.review, attach(other))) },
		"delete attachment":   func() error { return f.m.DeleteAttachment(f.ctx, left.review, left.attachment) },
		"save a file":         func() error { return only(f.save(left.review, worktree.ID, "new.txt", "x", nil)) },
		"restore a worktree":  func() error { return only(f.m.RestoreWorktree(f.ctx, left.review, worktree.ID)) },
		"run the setup again": func() error { return f.m.RerunSetup(f.ctx, left.review, worktree.ID) },
		"dispatch": func() error {
			return only(f.m.AgentDispatch(f.ctx, agent(left.running), "child", "do it", []string{}, ChildSpec{}))
		},
		"agent's message":  func() error { return only(f.m.AgentSendMessage(f.ctx, agent(left.running), "user", "hello", false)) },
		"agent's question": func() error { return only(f.m.AgentAskUser(f.ctx, agent(left.running), "which?", nil)) },
		"agent's repo":     func() error { return only(f.m.AgentAttachRepo(f.ctx, agent(left.running), "other", nil)) },
		"steps":            func() error { return f.m.AgentSetSteps(f.ctx, agent(left.running), nil) },
		"name":             func() error { return only(f.m.AgentNameTask(f.ctx, agent(left.running), "named")) },
	}
	for _, name := range slices.Sorted(maps.Keys(commands)) {
		if err := commands[name](); !core.IsKind(err, core.Conflict) || err.Error() != refusedImported {
			t.Errorf("%s: got %v", name, err)
		}
	}
	result, err := f.m.RemoveWorktrees(f.ctx, proto.RemoveWorktreesRequest{Worktrees: []proto.WorktreeRef{ref}, DiscardUnsaved: true, DeleteAttachments: true})
	check(t, err)
	equal(t, len(result.Removed), 0)
	equal(t, result.Refused, []proto.WorktreeRefusal{{Worktree: ref, Reason: refusedImported}})
	unchanged()
	for _, id := range left.sessions() {
		equal(t, f.m.hasDriver(id), false)
	}
	f.wantNoStart()

	// Reading goes on as for any other task.
	text, err := f.files(left.review).ReadFile(worktree.ID, "README.md")
	check(t, err)
	equal(t, text.Text, new("# readme\n"))
	kept, data, err := f.m.Attachment(f.ctx, left.review, left.attachment)
	check(t, err)
	equal(t, []string{kept.Name, string(data)}, []string{"note.txt", "a note"})
}

func TestTheSameRestartSettlesTasksThatAreNotImported(t *testing.T) {
	f := newFixture(t)
	left := f.leaveBehind()
	f = f.restart(resumingAtOnce())
	equal(t, f.get(left.running).Session.Status, proto.SessionStatusFailed)
	equal(t, f.get(left.asking).Session.Status, proto.SessionStatusFailed)
	// Its limit reset long ago: it goes on by itself.
	equal(t, f.agent().params.SessionID, left.limited)
}
