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
		"unpin":                func() error { return f.m.SetPinned(f.ctx, left.review, false) },
		"same title":           func() error { return f.m.Rename(f.ctx, left.review, review.Session.Title) },
		"interrupt":            func() error { return f.m.Interrupt(f.ctx, left.running) },
		"stop":                 func() error { return f.m.Stop(f.ctx, left.running) },
		"stop in review":       func() error { return f.m.Stop(f.ctx, left.review) },
		"permission": func() error {
			return f.m.ResolvePermission(f.ctx, left.asking, "p1", proto.PermissionDecisionAllow, nil)
		},
		"answer":            func() error { return f.m.AnswerQuestion(f.ctx, left.asking, left.question, "this", nil) },
		"withdraw":          func() error { return only(f.m.WithdrawMessage(f.ctx, left.running, "any")) },
		"attach":            func() error { return only(f.m.AttachRepo(f.ctx, left.review, attach(other))) },
		"delete attachment": func() error { return f.m.DeleteAttachment(f.ctx, left.review, left.attachment) },
		"save through its files": func() error {
			files := f.files(left.review)
			return only(files.WriteFile(worktree.ID, "new.txt", proto.WriteFileRequest{Text: "x"}, func(proto.EventFileChanged) error { return nil }, nil))
		},
		"terminal":           func() error { return only(f.m.TerminalDir(f.ctx, left.review, nil)) },
		"terminal in a repo": func() error { return only(f.m.TerminalDir(f.ctx, left.review, &worktree.ID)) },
		"terminal, no repo":  func() error { return only(f.m.TerminalDir(f.ctx, left.archived, nil)) },
		"terminal of its files": func() error {
			return only(f.files(left.archived).TerminalDir(core.NewHome(f.dir), nil))
		},
		"save a file":         func() error { return only(f.save(left.review, worktree.ID, "new.txt", "x", nil)) },
		"restore a worktree":  func() error { return only(f.m.RestoreWorktree(f.ctx, left.review, worktree.ID)) },
		"run the setup again": func() error { return f.m.RerunSetup(f.ctx, left.review, worktree.ID) },
		"dispatch": func() error {
			return only(f.m.AgentDispatch(f.ctx, agent(left.running), "child", "do it", []string{}, ChildSpec{}))
		},
		"agent's message":  func() error { return only(f.m.AgentSendMessage(f.ctx, agent(left.running), "user", "hello", false)) },
		"agent's question": func() error { return only(f.m.AgentAskUser(f.ctx, agent(left.running), "which?", nil)) },
		"agent's repo":     func() error { return only(f.m.AgentAttachRepo(f.ctx, agent(left.running), "other", nil)) },
		"report":           func() error { return f.m.AgentReport(f.ctx, agent(left.running), "done") },
		"to-do":            func() error { return f.m.SetTodo(f.ctx, left.review, proto.SetTodoRequest{Step: "any"}) },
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

// importedOnAPI is a server with one imported task, whose worktree of the clone `api` is on disk.
func importedOnAPI(t *testing.T) (f *fixture, api proto.Repo, held proto.SessionRepo) {
	t.Helper()
	f = newFixture(t)
	api = f.register(t.TempDir(), "api")
	id := f.createIn("from the Rust server", attach(api))
	f.settleTurn(f.agent())
	f.shutdown()
	writeFile(t, core.NewHome(f.dir).SessionDir(id), "imported.json", "{}")
	f = start(t, f.dir, options{})
	equal(t, f.get(id).Session.Imported, new(true))
	return f, api, f.get(id).Repos[0]
}

func (f *fixture) registerAs(path, name string) proto.Repo {
	f.t.Helper()
	repo, err := f.m.RegisterRepo(f.ctx, proto.RegisterRepoRequest{Path: path, Name: &name})
	check(f.t, err)
	return repo
}

// startOn asks for a task on that repo, on the branch when one is given.
func (f *fixture) startOn(repo proto.Repo, mode proto.RepoMode, branch *string) error {
	wanted := request("mine", "puppet")
	wanted.Repos = []proto.AttachRepoRequest{attachIn(repo, mode)}
	branches := map[string]string{}
	if branch != nil {
		branches[repo.ID] = *branch
	}
	_, err := f.m.create(f.ctx, wanted, nil, branches)
	return err
}

func wantHeld(t *testing.T, err error, path string) {
	t.Helper()
	refused(t, err, core.Conflict, path+" is in the worktree of a task imported from the Rust server")
}

func TestNoTaskWorksInTheWorktreeOfAnImportedOne(t *testing.T) {
	f, _, held := importedOnAPI(t)
	nested := gitRepo(t, held.Path, "vendor")
	before := content(t, held.Path)
	inside := []proto.Repo{f.registerAs(held.Path, "worktree"), f.registerAs(nested, "nested")}
	id, _ := f.puppet("mine")
	sessions, err := f.m.List(f.ctx)
	check(t, err)
	for _, repo := range inside {
		for _, mode := range []proto.RepoMode{proto.RepoModeRead, proto.RepoModeWrite, proto.RepoModeLive} {
			wantHeld(t, f.startOn(repo, mode, nil), repo.Path)
			_, err := f.attachTo(id, attachIn(repo, mode))
			wantHeld(t, err, repo.Path)
		}
	}
	now, err := f.m.List(f.ctx)
	check(t, err)
	equal(t, len(now), len(sessions))
	sameContent(t, before, content(t, held.Path))
}

func TestNoTaskStartsOnTheBranchOfAnImportedOne(t *testing.T) {
	f, api, held := importedOnAPI(t)
	twin := filepath.Join(t.TempDir(), "twin")
	runGit(t, api.Path, "worktree", "add", "-q", "-b", "twin", twin)
	sameClone := f.registerAs(twin, "twin")
	copied := filepath.Join(t.TempDir(), "copy")
	runGit(t, api.Path, "clone", "-q", "-b", *held.Branch, ".", copied)
	otherClone := f.registerAs(copied, "copy")
	wantBranchHeld := func(err error, repo proto.Repo) {
		t.Helper()
		refused(t, err, core.Conflict, "the branch "+*held.Branch+" of "+repo.Name+" is that of a task imported from the Rust server")
	}
	// The branch outlives its worktree, and git alone would let another one have it.
	for _, there := range []bool{true, false} {
		if !there {
			runGit(t, api.Path, "worktree", "remove", held.Path)
		}
		for _, repo := range []proto.Repo{api, sameClone} {
			wantBranchHeld(f.startOn(repo, proto.RepoModeWrite, held.Branch), repo)
		}
	}
	s := f.settledOn(sameClone)
	equal(t, s.remove(false, false), "")
	s.onDriver(func(repo *proto.SessionRepo) { repo.Branch = held.Branch })
	_, restoreErr := f.m.RestoreWorktree(f.ctx, s.id, s.repo.ID)
	wantBranchHeld(restoreErr, sameClone)
	equal(t, exists(s.repo.Path), false)
	// Nor does it matter that the catalog has forgotten the clone.
	check(t, f.m.RemoveRepo(f.ctx, api.ID))
	wantBranchHeld(f.startOn(sameClone, proto.RepoModeWrite, held.Branch), sameClone)
	api = f.registerAs(api.Path, "api again")
	runGit(t, twin, "checkout", "-q", *held.Branch)
	wantBranchHeld(f.startOn(sameClone, proto.RepoModeLive, nil), sameClone)

	// Nor that another repo now stands where its worktree was.
	gitRepo(t, filepath.Dir(held.Path), filepath.Base(held.Path))
	wantBranchHeld(f.startOn(sameClone, proto.RepoModeLive, nil), sameClone)

	// Another branch of that clone, and the same name in another clone, are free.
	check(t, f.startOn(api, proto.RepoModeLive, nil))
	check(t, f.startOn(otherClone, proto.RepoModeLive, nil))
}

func TestASaveNeverLandsInTheWorktreeOfAnImportedTask(t *testing.T) {
	f, api, held := importedOnAPI(t)
	check(t, os.Symlink(held.Path, filepath.Join(api.Path, "link")))
	before := content(t, held.Path)
	id := f.createIn("mine", attachIn(api, proto.RepoModeLive))
	live := f.spawnedRepo(id)
	folder, err := filepath.Rel(api.Path, held.Path)
	check(t, err)
	head := f.headOf(id)
	for path, landsAt := range map[string]string{folder + "/a.txt": "a.txt", "link/a.txt": "a.txt", folder + "/new/deep/a.txt": "new/deep/a.txt"} {
		_, err := f.save(id, live.ID, path, "x", nil)
		wantHeld(t, err, filepath.Join(held.Path, landsAt))
	}
	sameContent(t, before, content(t, held.Path))
	equal(t, f.headOf(id), head)
	_, err = f.save(id, live.ID, ".worktrees/mine.txt", "x", nil)
	check(t, err)
}

// spawnedRepo is the one repo of a session, once its agent is started.
func (f *fixture) spawnedRepo(id string) proto.SessionRepo {
	f.t.Helper()
	f.spawned(id)
	return f.get(id).Repos[0]
}

func TestTheChangesOfAnImportedTaskAreThoseOfItsBranchAndNeverItsUncommittedWork(t *testing.T) {
	f, api, held := importedOnAPI(t)
	commitFile(t, held.Path, "done.txt", "done\n")
	writeFile(t, held.Path, "dirty.txt", "not committed\n")
	writeFile(t, held.Path, "done.txt", "not committed\n")
	wantCommitted := func() {
		t.Helper()
		changes := f.changes(held.SessionID)
		equal(t, len(changes), 1)
		equal(t, len(changes[0].Files), 1)
		equal(t, changes[0].Files[0].Path, "done.txt")
		equal(t, f.diff(held.SessionID, held.ID, "done.txt").New, new("content\n"))
	}
	wantCommitted()
	// So they are when the catalog has forgotten the clone.
	check(t, f.m.RemoveRepo(f.ctx, api.ID))
	wantCommitted()
}

func TestAnAgentIsRefusedEditsInTheWorktreeOfAnImportedTask(t *testing.T) {
	f, api, held := importedOnAPI(t)
	for _, mode := range []proto.PermissionMode{proto.PermissionModeAcceptEdits, proto.PermissionModeAutonomous} {
		wanted := requestIn(mode, "mine", "puppet")
		wanted.Repos = []proto.AttachRepoRequest{attachIn(api, proto.RepoModeLive)}
		f.create(wanted)
		agent := f.agent()
		edit := func(path string) agents.Decision {
			ask := askFor("ask "+path, "")
			ask.Request.ItemID = nil
			ask.Access = agents.ToolAccess{Kind: agents.Files, Paths: []string{path}, Write: true}
			agent.emit(t, ask)
			return agent.input(t).(agents.Decision)
		}
		equal(t, edit(filepath.Join(api.Path, "README.md")).Decision, proto.PermissionDecisionAllow)
		path := filepath.Join(held.Path, "README.md")
		no := edit(path)
		equal(t, no.Decision, proto.PermissionDecisionDeny)
		equal(t, *no.Message, path+" is in the worktree of a task imported from the Rust server")
	}
}

func TestNothingLandsInTheFolderOfAnImportedTask(t *testing.T) {
	workspace := gitRepo(t, t.TempDir(), "workspace")
	f := start(t, filepath.Join(workspace, "data"), options{})
	imported, agent := f.puppet("from the Rust server")
	f.settleTurn(agent)
	f.shutdown()
	folder := f.m.store.Home().SessionDir(imported)
	writeFile(t, folder, "imported.json", "{}")
	nested := gitRepo(t, folder, "work/nested")
	f = start(t, f.dir, options{})
	before := content(t, folder)

	id := f.createIn("mine", attachIn(f.registerAs(workspace, "workspace"), proto.RepoModeLive))
	live := f.spawnedRepo(id)
	path := "data/sessions/" + imported
	log, err := f.files(id).ReadFile(live.ID, path+"/events.ndjson")
	check(t, err)
	_, err = f.save(id, live.ID, path+"/events.ndjson", "x", &log.Hash)
	refused(t, err, core.Conflict, folder+"/events.ndjson is in the folder of a task imported from the Rust server")
	_, err = f.save(id, live.ID, path+"/new.txt", "x", nil)
	refused(t, err, core.Conflict, folder+"/new.txt is in the folder of a task imported from the Rust server")
	_, err = f.attachTo(id, attachIn(f.registerAs(nested, "nested"), proto.RepoModeLive))
	refused(t, err, core.Conflict, nested+" is in the folder of a task imported from the Rust server")
	sameContent(t, before, content(t, folder))

	_, err = f.save(id, live.ID, "data/sessions/"+id+"/new.txt", "x", nil)
	check(t, err)
}

func TestTheHomeRepoIsNeverWrittenInAnImportedTask(t *testing.T) {
	f, api, held := importedOnAPI(t)
	before := content(t, held.Path)
	for _, path := range []string{held.Path, filepath.Join(held.Path, "new")} {
		_, err := f.m.SetUpHome(f.ctx, path)
		wantHeld(t, err, path)
	}
	equal(t, f.m.Settings().HomeRepo == nil, true)
	sameContent(t, before, content(t, held.Path))

	// Settings of before the refusal can name such a folder.
	_, err := f.m.ModifySettings(f.ctx, func(s *proto.Settings) { s.HomeRepo = &held.Path })
	check(t, err)
	_, err = f.m.AddRepos(f.ctx, proto.AddReposRequest{Folder: filepath.Dir(api.Path), Paths: []string{api.Path}})
	wantHeld(t, err, held.Path)
	_, err = f.m.CommitHomeRepos(f.ctx)
	wantHeld(t, err, held.Path)
	_, err = f.m.PullHomeNow(f.ctx)
	wantHeld(t, err, held.Path)
	_, err = f.m.SaveWorkflow(f.ctx, "mine", proto.SaveWorkflowRequest{YAML: "x"})
	wantHeld(t, err, held.Path)
	sameContent(t, before, content(t, held.Path))
}
