package manager

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"calin/internal/agents"
	"calin/internal/git"
	"calin/internal/proto"
)

// shell is a session on the puppet runner, its first turn running, whose agent changes files without
// a tool call that names them.
type shell struct {
	*fixture
	id     string
	agent  *puppetAgent
	clones string
}

func shellIn(t *testing.T, choose func(f *fixture, clones string) []proto.AttachRepoRequest) *shell {
	t.Helper()
	s := &shell{fixture: newFixture(t), clones: t.TempDir()}
	s.id = s.createIn("work", choose(s.fixture, s.clones)...)
	s.agent = s.fixture.agent()
	s.events(s.id, 0, isLabel("agent_spawned"))
	return s
}

// newShell is one with a `write` repo `api` whose base has those files.
func newShell(t *testing.T, files map[string]string) *shell {
	t.Helper()
	return shellIn(t, func(f *fixture, clones string) []proto.AttachRepoRequest {
		api := f.register(clones, "api")
		for path, content := range files {
			writeFile(t, api.Path, path, content)
		}
		if len(files) > 0 {
			runGit(t, api.Path, "add", "-A")
			runGit(t, api.Path, "commit", "-q", "-m", "files")
		}
		return []proto.AttachRepoRequest{attach(api)}
	})
}

func (s *shell) repo(name string) proto.SessionRepo {
	s.t.Helper()
	repos := s.get(s.id).Repos
	at := slices.IndexFunc(repos, func(repo proto.SessionRepo) bool { return repo.Name == name })
	if at < 0 {
		s.t.Fatalf("no repo %s", name)
	}
	return repos[at]
}

func (s *shell) head() uint64 {
	s.t.Helper()
	return s.get(s.id).Session.HeadSeq
}

// endTurn ends the running turn, and gives its events from the agent's idle status to the session's
// review.
func (s *shell) endTurn() []*proto.Event {
	s.t.Helper()
	after := s.head()
	s.agent.emit(s.t, agents.TurnEnded{})
	events := s.until(s.id, after, proto.SessionStatusReview)
	idle := slices.IndexFunc(events, isLabel("agent_status:idle"))
	if idle < 0 {
		s.t.Fatalf("a turn ends with the agent idle, not\n%s", strings.Join(labels(events), "\n"))
	}
	return events[idle:]
}

// nextTurn sends a message and waits until the agent has it: its turn has begun.
func (s *shell) nextTurn() {
	s.t.Helper()
	s.send(s.id, "more")
	s.agent.wantInput(s.t, agents.UserMessage("more"))
}

// toolEdit reports an edit of api's file by a tool call, and waits until it is on record.
func (s *shell) toolEdit(itemID, path string) {
	s.t.Helper()
	after := s.head()
	location := filepath.Join(s.repo("api").Path, path)
	s.agent.event(s.t, completedTool(itemID, proto.ToolKindEdit, proto.ItemStatusCompleted, location))
	s.events(s.id, after, isLabel("file_changed:edit"))
}

// continueQuietly goes on with a session that is over: the agent starts again and its turn ends at
// once.
func (s *shell) continueQuietly() []*proto.Event {
	s.t.Helper()
	s.send(s.id, "go on")
	s.agent = s.fixture.agent()
	return s.endTurn()
}

func changeIn(repo proto.SessionRepo, path string, op proto.FileOp) *proto.EventFileChanged {
	return &proto.EventFileChanged{SessionRepoID: &repo.ID, Path: path, Op: op}
}

func wantChanges(t *testing.T, events []*proto.Event, want ...*proto.EventFileChanged) {
	t.Helper()
	equal(t, bodiesOf[*proto.EventFileChanged](events), want)
}

// wantCausedBy checks that the one change among events is the lead's, caused by the event with that
// label, which is the lead's too.
func (s *shell) wantCausedBy(events []*proto.Event, ended string) {
	s.t.Helper()
	at := slices.IndexFunc(events, isLabel(ended))
	changed := slices.DeleteFunc(slices.Clone(events), func(event *proto.Event) bool { return typeName(event) != "file_changed" })
	if at < 0 || len(changed) != 1 {
		s.t.Fatalf("not one change after %s in\n%s", ended, strings.Join(labels(events), "\n"))
	}
	equal(s.t, changed[0].ParentID, &events[at].ID)
	equal(s.t, changed[0].AgentID, &s.agent.params.AgentID)
	equal(s.t, events[at].AgentID, &s.agent.params.AgentID)
}

func TestAModelChangeKeepsTrackingShellEditsInTheNextTurn(t *testing.T) {
	s := newShell(t, map[string]string{"a.txt": "a\n"})
	api := s.repo("api")
	s.endTurn()
	check(t, s.m.SetModel(s.ctx, s.id, new("sonnet")))
	sending := async(func() error { return s.message(s.id, "more") })
	s.agent.obeyStop(t)
	check(t, finish(t, sending))
	s.agent = s.fixture.agent()
	writeFile(t, api.Path, "a.txt", "changed\n")
	wantChanges(t, s.endTurn(), changeIn(api, "a.txt", proto.FileOpEdit))
}

func TestAShellEditOfATrackedFileIsReportedOnceByTheLeadCausedByItsIdle(t *testing.T) {
	s := newShell(t, map[string]string{"src/lib.rs": "fn a() {}\n"})
	api := s.repo("api")
	writeFile(t, api.Path, "src/lib.rs", "fn a() {}\nfn b() {}\n")
	events := s.endTurn()
	wantLabels(t, events, "agent_status:idle", "file_changed:edit", "session_status:review")
	wantChanges(t, events, changeIn(api, "src/lib.rs", proto.FileOpEdit))
	s.wantCausedBy(events, "agent_status:idle")
}

func TestCreatingDeletingAndRenamingAreToldApart(t *testing.T) {
	s := newShell(t, map[string]string{"a.txt": "a\n", "b.txt": "b\nb\nb\n"})
	api := s.repo("api")
	writeFile(t, api.Path, "new.txt", "new\n")
	check(t, os.Remove(filepath.Join(api.Path, "a.txt")))
	runGit(t, api.Path, "mv", "b.txt", "c.txt")
	wantChanges(t, s.endTurn(),
		changeIn(api, "a.txt", proto.FileOpDelete),
		changeIn(api, "c.txt", proto.FileOpRename),
		changeIn(api, "new.txt", proto.FileOpCreate),
	)
}

func TestAnEditThatKeepsTheLineCountsIsFoundAndAQuietTurnReportsNothing(t *testing.T) {
	s := newShell(t, map[string]string{"conf.txt": "x = 1\n"})
	api := s.repo("api")
	writeFile(t, api.Path, "conf.txt", "x = 2\n")
	writeFile(t, api.Path, "notes.txt", "one\n")
	wantChanges(t, s.endTurn(),
		changeIn(api, "conf.txt", proto.FileOpEdit),
		changeIn(api, "notes.txt", proto.FileOpCreate),
	)

	// Same size, same counts against the base, other content.
	s.nextTurn()
	writeFile(t, api.Path, "conf.txt", "x = 3\n")
	writeFile(t, api.Path, "notes.txt", "two\n")
	wantChanges(t, s.endTurn(),
		changeIn(api, "conf.txt", proto.FileOpEdit),
		changeIn(api, "notes.txt", proto.FileOpEdit),
	)

	// Nothing changed: nothing to say. Staging is not a change of a file.
	s.nextTurn()
	runGit(t, api.Path, "add", "-A")
	wantLabels(t, s.endTurn(), "agent_status:idle", "session_status:review")

	// Another file: only that one.
	s.nextTurn()
	writeFile(t, api.Path, "other.txt", "other\n")
	wantChanges(t, s.endTurn(), changeIn(api, "other.txt", proto.FileOpCreate))
}

func TestAFileAToolCallReportedIsReportedAgainOnlyIfTheShellChangedItAfter(t *testing.T) {
	s := newShell(t, nil)
	api := s.repo("api")
	writeFile(t, api.Path, "kept.txt", "by the tool\n")
	s.toolEdit("e1", "kept.txt")
	writeFile(t, api.Path, "again.txt", "by the tool\n")
	s.toolEdit("e2", "again.txt")
	// The shell, after the call: same line count, other bytes.
	writeFile(t, api.Path, "again.txt", "by the shell\n")
	events := s.endTurn()
	wantLabels(t, events, "agent_status:idle", "file_changed:create", "session_status:review")
	wantChanges(t, events, changeIn(api, "again.txt", proto.FileOpCreate))
	s.wantCausedBy(events, "agent_status:idle")
}

func TestRevertingAFileToTheBaseIsAnEditAndRemovingANewOneADelete(t *testing.T) {
	s := newShell(t, nil)
	api := s.repo("api")
	writeFile(t, api.Path, "README.md", "# changed\n")
	writeFile(t, api.Path, "scratch.txt", "scratch\n")
	wantChanges(t, s.endTurn(),
		changeIn(api, "README.md", proto.FileOpEdit),
		changeIn(api, "scratch.txt", proto.FileOpCreate),
	)
	s.nextTurn()
	runGit(t, api.Path, "checkout", "--", "README.md")
	check(t, os.Remove(filepath.Join(api.Path, "scratch.txt")))
	wantChanges(t, s.endTurn(),
		changeIn(api, "README.md", proto.FileOpEdit),
		changeIn(api, "scratch.txt", proto.FileOpDelete),
	)
}

func TestTheUsersSavesAreNeverTheAgents(t *testing.T) {
	s := newShell(t, nil)
	api := s.repo("api")
	saveReadme := func(text string) {
		t.Helper()
		readme, err := s.files(s.id).ReadFile(api.ID, "README.md")
		check(t, err)
		_, err = s.save(s.id, api.ID, "README.md", text, &readme.Hash)
		check(t, err)
	}
	// Mid-turn: the user's save is recorded as the user's, and the turn's end does not see it again.
	saveReadme("# mine\n")
	_, err := s.save(s.id, api.ID, "mine.txt", "mine\n", nil)
	check(t, err)
	wantLabels(t, s.endTurn(), "agent_status:idle", "session_status:review")

	// Between turns, likewise.
	saveReadme("# mine again\n")
	s.nextTurn()
	writeFile(t, api.Path, "theirs.txt", "theirs\n")
	wantChanges(t, s.endTurn(), changeIn(api, "theirs.txt", proto.FileOpCreate))
	byUser := 0
	for _, event := range s.log(s.id) {
		if typeName(event) == "file_changed" && event.AgentID == nil {
			byUser++
		}
	}
	equal(t, byUser, 3)
}

func TestEachRepoIsTrackedOnItsOwnAndReadReposAreNot(t *testing.T) {
	s := shellIn(t, func(f *fixture, clones string) []proto.AttachRepoRequest {
		api, web, docs := f.register(clones, "api"), f.register(clones, "web"), f.register(clones, "docs")
		// Already there when the agent starts: not its doing.
		writeFile(t, web.Path, "before.txt", "before\n")
		return []proto.AttachRepoRequest{attach(api), attachIn(web, proto.RepoModeLive), attachIn(docs, proto.RepoModeRead)}
	})
	api, web, docs := s.repo("api"), s.repo("web"), s.repo("docs")
	writeFile(t, api.Path, "README.md", "# api\n")
	writeFile(t, web.Path, "README.md", "# web\n")
	writeFile(t, docs.Path, "README.md", "# docs\n")
	wantChanges(t, s.endTurn(),
		changeIn(api, "README.md", proto.FileOpEdit),
		changeIn(web, "README.md", proto.FileOpEdit),
	)
}

func TestARepoAttachedMidSessionIsTrackedFromItsAttach(t *testing.T) {
	s := newShell(t, nil)
	web := s.register(s.clones, "web")
	writeFile(t, web.Path, "dirty.txt", "before the attach\n")
	attached, err := s.m.AttachRepo(s.ctx, s.id, attachIn(web, proto.RepoModeLive))
	check(t, err)
	writeFile(t, attached.Path, "later.txt", "after the attach\n")
	wantChanges(t, s.endTurn(), changeIn(attached, "later.txt", proto.FileOpCreate))
}

func TestATurnThatChangesTooManyFilesReportsTheFirstOnesAndSaysHowManyMore(t *testing.T) {
	s := newShell(t, nil)
	api := s.repo("api")
	const extra = 3
	for n := range maxChangesPerTurn + extra {
		writeFile(t, api.Path, fmt.Sprintf("gen/f%04d.txt", n), "x\n")
	}
	events := s.endTurn()
	found := bodiesOf[*proto.EventFileChanged](events)
	equal(t, len(found), maxChangesPerTurn)
	equal(t, found[0].Path, "gen/f0000.txt")
	equal(t, found[len(found)-1].Path, "gen/f0499.txt")
	var failures []*proto.Event
	for _, event := range events {
		if typeName(event) == "error" {
			failures = append(failures, event)
		}
	}
	equal(t, len(failures), 1)
	equal(t, label(failures[0]), "error:3 more files changed in api during this turn than are listed one by one; the Changes view shows them all.")
	equal(t, failures[0].AgentID, &s.agent.params.AgentID)
	equal(t, failures[0].ParentID, &events[0].ID)
}

func TestARepoThatCannotBeReadIsSkippedAndTheTurnEndsAsUsual(t *testing.T) {
	s := shellIn(t, func(f *fixture, clones string) []proto.AttachRepoRequest {
		return []proto.AttachRepoRequest{attach(f.register(clones, "api")), attach(f.register(clones, "web"))}
	})
	web := s.repo("web")
	check(t, os.RemoveAll(s.repo("api").Path))
	writeFile(t, web.Path, "still.txt", "here\n")
	wantChanges(t, s.endTurn(), changeIn(web, "still.txt", proto.FileOpCreate))
	equal(t, s.get(s.id).Session.Status, proto.SessionStatusReview)
}

func TestAnAgentThatExitsMidTurnHasItsChangesFoundToo(t *testing.T) {
	s := newShell(t, nil)
	api := s.repo("api")
	writeFile(t, api.Path, "last.txt", "last words\n")
	after := s.head()
	s.agent.emit(t, agents.Exited{})
	events := s.until(s.id, after, proto.SessionStatusReview)
	wantChanges(t, events, changeIn(api, "last.txt", proto.FileOpCreate))
	s.wantCausedBy(events, "agent_status:done")
}

func TestTheMockAgentsEditIsReportedOncePerTurn(t *testing.T) {
	f := start(t, t.TempDir(), options{dryRun: true})
	api := f.register(t.TempDir(), "api")
	wanted := request("Make a note", "")
	wanted.Repos = []proto.AttachRepoRequest{attach(api)}
	id := f.create(wanted).Session.ID
	first := f.until(id, 0, proto.SessionStatusReview)
	note := changeIn(f.get(id).Repos[0], "calin-mock-notes.md", proto.FileOpEdit)
	wantChanges(t, first, note)

	head := f.get(id).Session.HeadSeq
	f.send(id, "Another")
	wantChanges(t, f.until(id, head, proto.SessionStatusReview), note)
}

func TestAnInterruptedTurnHasItsShellChangesFound(t *testing.T) {
	s := newShell(t, nil)
	api := s.repo("api")
	writeFile(t, api.Path, "half.txt", "half done\n")
	after := s.head()
	check(t, s.m.Interrupt(s.ctx, s.id))
	s.agent.wantInput(t, agents.Interrupt{})
	s.agent.emit(t, agents.TurnEnded{})
	events := s.until(s.id, after, proto.SessionStatusReview)
	s.wantCausedBy(events, "agent_status:idle")
	wantChanges(t, events, changeIn(api, "half.txt", proto.FileOpCreate))

	// Nothing changed since: the next turn finds nothing.
	s.nextTurn()
	wantChanges(t, s.endTurn())
}

func TestAStoppedTurnHasItsShellChangesFoundBeforeTheSessionIsCancelled(t *testing.T) {
	s := newShell(t, nil)
	api := s.repo("api")
	writeFile(t, api.Path, "half.txt", "half done\n")
	after := s.head()
	stopping := async(func() error { return s.m.Stop(s.ctx, s.id) })
	s.agent.obeyStop(t)
	check(t, finish(t, stopping))
	events := s.until(s.id, after, proto.SessionStatusCancelled)
	wantLabels(t, events[len(events)-3:], "agent_status:stopped", "file_changed:create", "session_status:cancelled")
	s.wantCausedBy(events, "agent_status:stopped")
	wantChanges(t, events, changeIn(api, "half.txt", proto.FileOpCreate))

	// Continued, with nothing changed: nothing is said twice.
	wantChanges(t, s.continueQuietly())
}

func TestATurnWhoseAgentFailsHasItsShellChangesFound(t *testing.T) {
	s := newShell(t, map[string]string{"src/lib.rs": "fn a() {}\n"})
	edited := changeIn(s.repo("api"), "src/lib.rs", proto.FileOpEdit)
	writeFile(t, s.repo("api").Path, "src/lib.rs", "fn a() { b() }\n")
	after := s.head()
	s.agent.emit(t, exitedWith("the agent crashed"))
	events := s.until(s.id, after, proto.SessionStatusFailed)
	wantLabels(t, events[len(events)-4:],
		"error:the agent crashed", "agent_status:failed", "file_changed:edit", "session_status:failed")
	s.wantCausedBy(events, "agent_status:failed")
	wantChanges(t, events, edited)

	wantChanges(t, s.continueQuietly())
	wantChanges(t, s.log(s.id), edited)
}

func TestWhatChangedBetweenTwoSnapshotsIsNamedByWhatItIsNow(t *testing.T) {
	added := changeKind{status: proto.ChangeStatusAdded}
	modified := changeKind{status: proto.ChangeStatusModified}
	deleted := changeKind{status: proto.ChangeStatusDeleted}
	renamed := changeKind{status: proto.ChangeStatusRenamed, oldPath: "old.rs"}
	file := func(content string) git.FileState { return git.FileRegular{SHA256: content} }
	before := snapshot{
		"same.rs":        {modified, file("a")},
		"edited.rs":      {modified, file("a")},
		"deleted.rs":     {modified, file("a")},
		"moved.rs":       {added, file("a")},
		"still_moved.rs": {renamed, file("a")},
		"reverted.rs":    {modified, file("a")},
		"removed.rs":     {added, file("a")},
		"unread.rs":      {modified, file("a")},
	}
	after := snapshot{
		"same.rs":        {modified, file("a")},
		"edited.rs":      {modified, file("b")},
		"deleted.rs":     {deleted, file("")},
		"moved.rs":       {renamed, file("a")},
		"still_moved.rs": {renamed, file("b")},
		"created.rs":     {added, file("c")},
		"touched.rs":     {modified, file("c")},
		"gone.rs":        {deleted, file("")},
		"arrived.rs":     {renamed, file("c")},
	}
	left := map[string]git.FileState{"reverted.rs": file("base"), "removed.rs": git.FileAbsent{}}
	want := []fileOp{
		{"arrived.rs", proto.FileOpRename},
		{"created.rs", proto.FileOpCreate},
		{"deleted.rs", proto.FileOpDelete},
		{"edited.rs", proto.FileOpEdit},
		{"gone.rs", proto.FileOpDelete},
		{"moved.rs", proto.FileOpRename},
		{"removed.rs", proto.FileOpDelete},
		{"reverted.rs", proto.FileOpEdit},
		{"still_moved.rs", proto.FileOpEdit},
		{"touched.rs", proto.FileOpEdit},
	}
	wantOps := func(reported map[string]git.FileState, want []fileOp) {
		t.Helper()
		got := unreportedChanges(before, after, left, func(path string) git.FileState { return reported[path] })
		if !slices.Equal(got, want) {
			t.Fatalf("got  %v\nwant %v", got, want)
		}
	}
	wantOps(nil, want)
	// What a tool call reported in the state it is in now is left out; in another state it is not.
	reported := map[string]git.FileState{"edited.rs": file("b"), "removed.rs": git.FileAbsent{}}
	unsaid := slices.DeleteFunc(want, func(change fileOp) bool { return reported[change.path] != nil })
	equal(t, len(unsaid), 8)
	later := maps.Clone(reported)
	later["created.rs"] = file("old")
	wantOps(later, unsaid)
}
