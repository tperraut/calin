package manager

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"calin/internal/agents"
	"calin/internal/core"
	"calin/internal/proto"
)

// dispatchRefused checks that parent may not dispatch in that role, and what it is told.
func (f *fixture) dispatchRefused(parent *played, role *string, parts ...string) {
	f.t.Helper()
	_, err := f.m.AgentDispatch(f.ctx, parent.ref, "Nested", "Do it.", nil, ChildSpec{Role: role})
	refusedSaying(f.t, err, core.Conflict, parts...)
}

func (f *fixture) wantSessions(count int) {
	f.t.Helper()
	sessions, err := f.m.List(f.ctx)
	check(f.t, err)
	equal(f.t, len(sessions), count)
}

func namesOf(repos []DispatchedRepo) []string {
	names := []string{}
	for _, repo := range repos {
		names = append(names, repo.Name)
	}
	return names
}

func TestAChildStartsOnItsOwnBranchAtTheParentsCommit(t *testing.T) {
	f := newTree(t)
	root := f.root
	rootRepo := f.repoNamed(root.id, "api")
	work := rootRepo.Path
	commit := commitFile(t, work, "feature.txt", "feature")
	// Work the parent has not committed stays with the parent.
	writeFile(t, work, "scratch.txt", "not committed\n")
	before := f.head(root.id)

	brief := "Document the feature.\nBe brief."
	dispatched, child := f.dispatchWith("Write the docs", brief, nil)
	equal(t, dispatched.Repos, []DispatchedRepo{{Name: "api", Commit: commit, Dirty: true}})
	// An ordinary session, with the parent's runner and permission mode.
	session := dispatched.Session
	equal(t, session.ParentSessionID, &root.id)
	equal(t, session.RootSessionID, root.id)
	equal(t, []string{session.Title, session.Prompt, session.Runner}, []string{"Write the docs", brief, "puppet"})
	equal(t, session.PermissionMode, proto.PermissionModeAutonomous)
	listed, err := f.m.List(f.ctx)
	check(t, err)
	equal(t, len(listed), 2)
	equal(t, []string{listed[0].ID, listed[1].ID}, []string{child.id, root.id})

	f.wantBriefSent(child, before, brief)
	wantChildTold(t, root.params, child.params, brief)

	// A worktree of its own, on a branch of its own, from the parent's commit.
	repo := f.repoNamed(child.id, "api")
	equal(t, repo.Mode, proto.RepoModeWrite)
	equal(t, repo.RepoID, rootRepo.RepoID)
	equal(t, repo.BaseRef, &commit)
	equal(t, *rootRepo.BaseRef != commit, true)
	equal(t, *repo.Branch != *rootRepo.Branch, true)
	equal(t, repo.Path != rootRepo.Path, true)
	contains(t, *repo.Branch, "write-the-docs")
	equal(t, child.params.Cwd, repo.Path)
	equal(t, runGit(t, repo.Path, "rev-parse", "HEAD"), commit)
	equal(t, runGit(t, repo.Path, "rev-parse", "--abbrev-ref", "HEAD"), *repo.Branch)
	equal(t, exists(inDir(repo.Path, "feature.txt")), true)
	equal(t, exists(inDir(repo.Path, "scratch.txt")), false)
	// Measured against where it started: nothing yet.
	changes := f.changes(child.id)
	equal(t, len(changes), 1)
	equal(t, len(changes[0].Files), 0)
	f.wantArtifactOfChild(child, repo.Path)

	// The parent's own work was not touched.
	equal(t, runGit(t, work, "rev-parse", "HEAD"), commit)
	equal(t, exists(inDir(work, "scratch.txt")), true)

	// A clean worktree is not called dirty.
	check(t, os.Remove(inDir(work, "scratch.txt")))
	again, _ := f.dispatchWith("Second", "More.", nil)
	equal(t, again.Repos, []DispatchedRepo{{Name: "api", Commit: commit, Dirty: false}})
}

// wantBriefSent checks that the brief is a message from the root's agent to the child's.
func (f *tree) wantBriefSent(child *played, before uint64, brief string) {
	t := f.t
	t.Helper()
	parentEvents := f.log(f.root.id)
	sent := sentIn(parentEvents)
	equal(t, len(sent), 1)
	equal(t, sent[0].event.Seq, before+1)
	equal(t, sent[0].event.AgentID, &f.root.ref.AgentID)
	message := sent[0].message
	equal(t, message, proto.AgentMessage{
		ID: message.ID, Kind: proto.MessageKindDispatch, Body: brief, TS: message.TS,
		FromSessionID: f.root.id, FromAgentID: &f.root.ref.AgentID,
		ToSessionID: child.id, ToAgentID: &child.ref.AgentID,
	})
	equal(t, len(receivedIn(parentEvents)), 0)

	events := f.untilLabel(child.id, 0, "agent_spawned")
	wantLabels(t, events, "session_status:queued", "message_received:dispatch", "session_status:preparing",
		"repo_attached:api", "session_status:running", "agent_spawned")
	got := receivedIn(events)[0]
	equal(t, got.message, message)
	equal(t, got.event.ParentID, &sent[0].event.ID)
	equal(t, got.event.AgentID, (*string)(nil))
	// The brief is what caused the child's turn.
	equal(t, events[5].ParentID, &got.event.ID)
	equal(t, spawnedAgent(events[5]).ID, child.ref.AgentID)
	equal(t, spawnedAgent(events[5]).Role, "lead")
}

// wantChildTold checks that what the child's agent is handed says where it comes from.
func wantChildTold(t *testing.T, root, child agents.StartParams, brief string) {
	t.Helper()
	startsWith(t, child.Prompt, `[Calin] Brief from the session that dispatched you ("start").`)
	endsWith(t, child.Prompt, brief)
	contains(t, *child.SystemPrompt, "You are a child session", `"start"`, "call the `report` tool")
	// Only an agent that may dispatch is shown the team it chooses from.
	containsNone(t, *child.SystemPrompt, "`dispatch` starts a child session", "## Your team")
	contains(t, *root.SystemPrompt, "`dispatch` starts a child session", "## Your team", "- `coder`: ", "- `reviewer`: ", "Runners:\n- `mock`")
	containsNone(t, *root.SystemPrompt, "You are a child session")
	// The team comes before the role, which the user may rewrite.
	beforeRole, _, _ := strings.Cut(*root.SystemPrompt, "## Your role")
	contains(t, beforeRole, "## Your team")
	equal(t, child.PermissionMode, proto.PermissionModeAutonomous)
}

// wantArtifactOfChild checks that what a child writes is an artifact of its task too, ignored folder
// or not, and says whose it is.
func (f *tree) wantArtifactOfChild(child *played, dir string) {
	t := f.t
	t.Helper()
	writeFile(t, dir, ".gitignore", ".archify/\n")
	writeFile(t, dir, ".archify/graph/graph.html", "<html/>")
	graphsOf := func(id string) (graphs []proto.Artifact) {
		all, err := f.m.Artifacts(f.ctx, id)
		check(t, err)
		for _, artifact := range all {
			if filepath.Base(artifact.Path) == "graph.html" {
				graphs = append(graphs, artifact)
			}
		}
		return graphs
	}
	graphs := graphsOf(f.root.id)
	equal(t, len(graphs), 1)
	equal(t, []string{graphs[0].SessionID, graphs[0].SessionTitle}, []string{child.id, "Write the docs"})
	equal(t, graphsOf(child.id), graphs)
	check(t, os.Remove(inDir(dir, ".gitignore")))
	check(t, os.RemoveAll(inDir(dir, ".archify")))
}

func TestDispatchingIsLimitedAndValidated(t *testing.T) {
	f := newTree(t)
	root := f.root
	for _, wanted := range []proto.AttachRepoRequest{
		attach(f.register(f.clones, "web")), attachIn(f.register(f.clones, "docs"), proto.RepoModeRead),
	} {
		_, err := f.m.AttachRepo(f.ctx, root.id, wanted)
		check(t, err)
	}
	dispatch := func(title, brief string, repos ...string) error {
		_, err := f.m.AgentDispatch(f.ctx, root.ref, title, brief, repos, ChildSpec{})
		return err
	}

	// What is asked for must make sense before anything is created.
	refused(t, dispatch(" ", "brief"), core.Invalid, "")
	refused(t, dispatch("two\nlines", "brief"), core.Invalid, "")
	refused(t, dispatch("title", " \n"), core.Invalid, "")
	unknown := dispatch("title", "brief", "api", "nope")
	refusedSaying(t, unknown, core.Missing, "no repository named nope", "api, web and docs")
	refusedSaying(t, dispatch("title", "brief", "docs"), core.Invalid, "docs is attached to this session in read mode")
	f.wantSessions(1)
	equal(t, len(sentIn(f.log(root.id))), 0)

	// A subset, every `write` repo by default, or none at all.
	onlyWeb, first := f.dispatchWith("one", "brief", []string{"web", "web"})
	equal(t, namesOf(onlyWeb.Repos), []string{"web"})
	both, second := f.dispatchWith("two", "brief", nil)
	equal(t, namesOf(both.Repos), []string{"api", "web"})
	none, third := f.dispatchWith("three", "brief", []string{})
	equal(t, len(none.Repos), 0)
	equal(t, filepath.Base(third.params.Cwd), "work")
	equal(t, len(f.get(third.id).Repos), 0)
	repos := f.get(first.id).Repos
	equal(t, len(repos), 1)
	equal(t, repos[0].Primary, true)
	equal(t, repos[0].Name, "web")

	// A child without the planner role cannot dispatch.
	f.dispatchRefused(first, nil, "whose role may not dispatch")

	// Four at a time.
	f.dispatch("four")
	refusedSaying(t, dispatch("five", "brief"), core.Conflict, "4 child sessions of this session are still running")
	f.wantSessions(5)
	// One of them comes to rest: there is room again.
	second.endLastTurn()
	f.dispatch("five")
	f.wantSessions(6)
}

func TestAChildCanBeDispatchedOnAnotherRunnerAndModel(t *testing.T) {
	f := newTree(t)
	dispatch := func(title string, on ChildSpec) (*Dispatched, error) {
		return f.m.AgentDispatch(f.ctx, f.root.ref, title, "Do it.", nil, on)
	}
	child, err := dispatch("Same runner", ChildSpec{Model: new(" big "), Effort: new(proto.EffortHigh)})
	check(t, err)
	equal(t, child.Session.Runner, "puppet")
	equal(t, child.Session.Model, new("big"))
	equal(t, child.Session.Effort, new(proto.EffortHigh))
	agent := f.agent()
	equal(t, agent.params.Model, new("big"))
	equal(t, agent.params.Effort, new(proto.EffortHigh))

	// Another runner: the mock runs it, on its own default unless named.
	child, err = dispatch("Other runner", ChildSpec{Runner: new("mock")})
	check(t, err)
	equal(t, child.Session.Runner, "mock")
	equal(t, child.Session.Model, (*string)(nil))
	_, err = dispatch("Nowhere", ChildSpec{Runner: new("acp")})
	refusedSaying(t, err, core.Invalid, "unknown runner acp")
}

func TestOnlyAChildWhoseRoleMayDispatchCan(t *testing.T) {
	f := newTree(t)
	planner := f.dispatchIn(f.root.ref, "Plan", "planner")
	coder := f.dispatchIn(f.root.ref, "Code", "coder")
	bare := f.dispatch("No role")
	for _, agent := range []*played{coder, bare} {
		f.dispatchRefused(agent, new("coder"), "whose role may not dispatch", "Do the work yourself")
	}
	f.wantSessions(4)

	// The planner, the lead role, may: what it starts is a child of its own.
	nested := f.get(f.dispatchIn(planner.ref, "Nested", "coder").id).Session
	equal(t, nested.ParentSessionID, &planner.id)
	equal(t, nested.RootSessionID, f.root.id)

	// Any role the user allows may too.
	roles := f.m.DefaultRoles()
	for i := range roles {
		if roles[i].Name == "coder" {
			roles[i].CanDispatch = new(true)
		}
	}
	f.configure(proto.Settings{Roles: &roles})
	allowed := f.get(f.dispatchIn(coder.ref, "Sub", "tester").id).Session
	equal(t, allowed.ParentSessionID, &coder.id)
}

func TestTheSettingsSetHowManyChildrenRunAtOnce(t *testing.T) {
	f := newTree(t)
	f.configure(proto.Settings{MaxChildren: new(uint32(2))})
	f.dispatch("one")
	f.dispatch("two")
	f.dispatchRefused(f.root, nil, "2 child sessions of this session are still running")
}

func TestASessionThreeLevelsBelowTheTaskCannotDispatch(t *testing.T) {
	f := newTree(t)
	first := f.dispatchIn(f.root.ref, "Level 1", "planner")
	second := f.dispatchIn(first.ref, "Level 2", "planner")
	third := f.dispatchIn(second.ref, "Level 3", "planner")
	f.wantSessions(4)
	f.dispatchRefused(third, new("coder"), "3 levels below the task", "Do the work yourself")
	f.wantSessions(4)
}

func TestAChildPlannerIsToldHowToDispatchAndACoderThatItCannot(t *testing.T) {
	f := newTree(t)
	planner := f.dispatchIn(f.root.ref, "Plan", "planner")
	coder := f.dispatchIn(f.root.ref, "Code", "coder")
	contains(t, *planner.params.SystemPrompt, "You are a child session", "call the `report` tool",
		"`dispatch` starts a child session", "`send_message` sends a note to a child")
	containsNone(t, *planner.params.SystemPrompt, "cannot dispatch")
	contains(t, *coder.params.SystemPrompt, "You cannot dispatch child sessions")
	containsNone(t, *coder.params.SystemPrompt, "`dispatch` starts a child session")
}

func TestStoppingASessionStopsItsRunningChildrenFirstAndInterruptDoesNot(t *testing.T) {
	f := newTree(t)
	root := f.root
	busy, rested := f.dispatch("Busy"), f.dispatch("Rested")
	// One child is done and waits in review; its report waits at the parent.
	rested.emit(t, agents.TurnEnded{})
	f.untilLabel(root.id, 0, "message_received:report")

	// An interrupt is for the one session.
	check(t, f.m.Interrupt(f.ctx, root.id))
	root.wantInput(t, agents.Interrupt{})
	root.emit(t, agents.TurnEnded{})
	// The report that waited runs at once, in a turn of its own.
	contains(t, root.message(), "Rested")
	root.endLastTurn()
	f.wantStatus(busy.id, proto.SessionStatusRunning)
	busy.wantNoInput(t)

	// The child that is still at work is told first, then the parent.
	f.stopObeyed(root.id, busy, root)
	f.wantStatus(busy.id, proto.SessionStatusCancelled)
	f.wantStatus(root.id, proto.SessionStatusCancelled)
	// The one that had come to rest is left as it is, for the user to read.
	f.wantStatus(rested.id, proto.SessionStatusReview)
	rested.wantNoInput(t)

	busyEvents, rootEvents := f.log(busy.id), f.log(root.id)
	equal(t, busyEvents[len(busyEvents)-1].ID < rootEvents[len(rootEvents)-1].ID, true)
	// A stopped child reports nothing.
	equal(t, len(sentIn(busyEvents)), 0)
	equal(t, len(receivedIn(rootEvents)), 1)
	// Stopping it again is refused, as for any session that is over.
	refused(t, f.m.Stop(f.ctx, root.id), core.Conflict, "")
}

func TestStoppingTheRootStopsEveryLevelDeepestFirstAndNobodyReports(t *testing.T) {
	f := newTree(t)
	planner := f.dispatchIn(f.root.ref, "Plan", "planner")
	coder := f.dispatchIn(planner.ref, "Code", "coder")
	f.stopObeyed(f.root.id, coder, planner, f.root)
	for _, stopped := range []*played{coder, planner, f.root} {
		f.wantStatus(stopped.id, proto.SessionStatusCancelled)
	}
	equal(t, len(sentIn(f.log(coder.id))), 0)
	sent := sentIn(f.log(planner.id))
	equal(t, len(sent), 1)
	equal(t, sent[0].message.Kind, proto.MessageKindDispatch)
	equal(t, len(receivedIn(f.log(f.root.id))), 0)
}

func TestASessionWhoseChildIsStillAtWorkIsNotArchived(t *testing.T) {
	f := newTree(t)
	root := f.root
	child := f.dispatch("Still going")
	root.emit(t, exitedWith("gone"))
	f.until(root.id, 0, proto.SessionStatusFailed)
	// The root is over, its child is not: it would report into a session out of sight.
	refused(t, f.m.SetArchived(f.ctx, root.id, true), core.Conflict, "")
	f.stepOver(child.id)
	child.wantNoInput(t)
	child.endLastTurn()
	check(t, f.m.SetArchived(f.ctx, root.id, true))
	refused(t, f.m.Resume(f.ctx, root.id), core.Conflict, "")
}

func TestArchivingATaskLetsGoOfTheAgentsAtEveryLevelBelowIt(t *testing.T) {
	f := newTree(t)
	planner, coder := f.restingTeam()
	check(t, f.m.SetArchived(f.ctx, f.root.id, true))
	for _, one := range []*played{f.root, planner, coder} {
		one.obeyStop(t)
		eventually(t, "the driver ended", func() bool { return !f.m.hasDriver(one.id) })
		wantNoneRunning(t, f.get(one.id))
	}
	f.wantStatus(f.root.id, proto.SessionStatusDone)
	f.wantStatus(planner.id, proto.SessionStatusReview)
	f.wantStatus(coder.id, proto.SessionStatusReview)
}

func TestAChildWhoseTaskWasArchivedGoesOnWithItsConversation(t *testing.T) {
	f := newTree(t)
	child := f.dispatch("Fix the parser")
	child.emit(t, agents.NativeSession{ID: "talk"})
	child.endLastTurn()
	f.root.hearsReport()
	check(t, f.m.SetArchived(f.ctx, f.root.id, true))
	child.obeyStop(t)
	f.root.obeyStop(t)
	eventually(t, "the driver ended", func() bool { return !f.m.hasDriver(child.id) })
	check(t, f.m.SetArchived(f.ctx, f.root.id, false))
	f.send(child.id, "go on")
	equal(t, orEmpty(f.play().params.Resume), "talk")
}

func TestAnArchivedTasksChildKeepsItsAgentUntilItsBackgroundWorkEnds(t *testing.T) {
	f := newTree(t)
	child := f.dispatch("Fix the parser")
	child.emit(t, agents.SubagentStart{Key: "s1", Role: agents.CommandRole, Description: "sleep 600"})
	child.endLastTurn()
	f.root.hearsReport()
	check(t, f.m.SetArchived(f.ctx, f.root.id, true))
	f.stepOver(child.id)
	child.wantNoInput(t)
	child.emit(t, agents.SubagentEnded{Key: "s1", OK: true})
	child.obeyStop(t)
}

func TestUnarchivingATaskKeepsTheAgentOfAChildStillAtBackgroundWork(t *testing.T) {
	f := newTree(t)
	planner := f.dispatchIn(f.root.ref, "Plan", "planner")
	coder := f.dispatchIn(planner.ref, "Code", "coder")
	for _, one := range []*played{planner, coder} {
		one.emit(t, agents.SubagentStart{Key: "s1", Role: agents.CommandRole, Description: "sleep 600"})
	}
	coder.endLastTurn()
	planner.hearsReport()
	f.root.hearsReport()
	check(t, f.m.SetArchived(f.ctx, f.root.id, true))
	check(t, f.m.SetArchived(f.ctx, f.root.id, false))
	for _, one := range []*played{planner, coder} {
		after := f.head(one.id)
		one.emit(t, agents.SubagentEnded{Key: "s1", OK: true})
		f.untilLabel(one.id, after, "agent_status:done")
		f.stepOver(one.id)
		one.wantNoInput(t)
	}
}

func TestUnarchivingATaskStillLetsGoOfWhatAnArchivedChildCovers(t *testing.T) {
	f := newTree(t)
	planner := f.dispatchIn(f.root.ref, "Plan", "planner")
	coder := f.dispatchIn(planner.ref, "Code", "coder")
	coder.emit(t, agents.SubagentStart{Key: "s1", Role: agents.CommandRole, Description: "sleep 600"})
	coder.endLastTurn()
	planner.hearsReport()
	f.root.hearsReport()
	check(t, f.m.SetArchived(f.ctx, planner.id, true))
	planner.obeyStop(t)
	check(t, f.m.SetArchived(f.ctx, f.root.id, true))
	check(t, f.m.SetArchived(f.ctx, f.root.id, false))
	coder.emit(t, agents.SubagentEnded{Key: "s1", OK: true})
	coder.obeyStop(t)
}

func TestASessionBelowAnArchivedOneTakesNoMessage(t *testing.T) {
	f := newTree(t)
	planner, coder := f.restingTeam()
	check(t, f.m.SetArchived(f.ctx, f.root.id, true))
	// A message let in just before the archive.
	direct := func(id string) error {
		_, err := ask(f.ctx, f.m, id, func(d *driver) (*proto.IdleOffer, error) { return d.message("go on", nil, nil) })
		return err
	}
	for _, one := range []*played{planner, coder} {
		one.obeyStop(t)
		refused(t, f.message(one.id, "go on"), core.Conflict, "")
		refused(t, direct(one.id), core.Conflict, "")
	}
	check(t, f.m.SetArchived(f.ctx, f.root.id, false))
	f.send(coder.id, "go on")
	f.play()
}

func TestANoteToASessionBelowAnArchivedOneIsSaidToStayUnread(t *testing.T) {
	f := newTree(t)
	planner := f.dispatchIn(f.root.ref, "Plan", "planner")
	coder := f.dispatchIn(planner.ref, "Code", "coder")
	coder.endLastTurn()
	planner.hearsReport()
	check(t, f.m.SetArchived(f.ctx, planner.id, true))
	equal(t, f.note(f.root, coder.id, "Use tabs."), NoteOutcome{NoteUnread, proto.SessionStatusReview})
}

func TestAChildWhoseTaskIsLostStillOpens(t *testing.T) {
	f := newTree(t)
	child := f.dispatch("Fix the parser")
	child.endLastTurn()
	f.root.hearsReport()
	f.shutdown()
	check(t, os.RemoveAll(filepath.Join(f.dir, "sessions", f.root.id)))
	check(t, os.Remove(filepath.Join(f.dir, "calin.db")))
	next := f.restart(options{})
	_, err := next.m.Get(next.ctx, f.root.id)
	refused(t, err, core.NotFound, "")
	next.send(child.id, "go on")
	next.agent()
}

func TestATurnThatOvertookTheArchiveStillLetsGoOfItsAgent(t *testing.T) {
	f := newTree(t)
	child := f.dispatch("Fix the parser")
	child.endLastTurn()
	f.root.hearsReport()
	f.send(child.id, "go on")
	equal(t, child.message(), "go on")
	f.archiveUnchecked(f.root.id)
	child.emit(t, agents.TurnEnded{})
	child.obeyStop(t)
}

func TestAReportThatArrivesOnceItsTaskIsArchivedWakesNobody(t *testing.T) {
	f := newTree(t)
	planner := f.dispatchIn(f.root.ref, "Plan", "planner")
	coder := f.dispatchIn(planner.ref, "Code", "coder")
	planner.endLastTurn()
	f.root.hearsReport()
	f.archiveUnchecked(f.root.id)
	planner.obeyStop(t)
	coder.emit(t, agents.TurnEnded{})
	coder.obeyStop(t)
	f.untilLabel(planner.id, 0, "message_received:report")
	f.stepOver(planner.id)
	f.wantStatus(planner.id, proto.SessionStatusReview)
}

func TestUnarchivingAChildOfAnArchivedTaskLetsNoAgentStay(t *testing.T) {
	f := newTree(t)
	planner := f.dispatchIn(f.root.ref, "Plan", "planner")
	coder := f.dispatchIn(planner.ref, "Code", "coder")
	coder.emit(t, agents.SubagentStart{Key: "s1", Role: agents.CommandRole, Description: "sleep 600"})
	coder.endLastTurn()
	planner.hearsReport()
	f.root.hearsReport()
	check(t, f.m.SetArchived(f.ctx, planner.id, true))
	planner.obeyStop(t)
	check(t, f.m.SetArchived(f.ctx, f.root.id, true))
	check(t, f.m.SetArchived(f.ctx, planner.id, false))
	coder.emit(t, agents.SubagentEnded{Key: "s1", OK: true})
	coder.obeyStop(t)
}

// archiveUnchecked archives the session as if those below it had been at rest when that was decided.
func (f *fixture) archiveUnchecked(id string) {
	f.t.Helper()
	check(f.t, f.m.tell(f.ctx, id, func(d *driver) error {
		_, err := d.append(byCalin(&proto.EventSessionArchived{Archived: true}, nil))
		return err
	}))
	f.m.releaseAgentsBelow(f.ctx, id)
}

func (f *tree) restingTeam() (planner, coder *played) {
	planner = f.dispatchIn(f.root.ref, "Plan", "planner")
	coder = f.dispatchIn(planner.ref, "Code", "coder")
	coder.endLastTurn()
	planner.hearsReport()
	f.root.hearsReport()
	return planner, coder
}

// hearsReport ends the turn, then the one the agent has with its child's report.
func (p *played) hearsReport() {
	p.f.t.Helper()
	p.endTurn()
	p.message()
	p.endLastTurn()
}
