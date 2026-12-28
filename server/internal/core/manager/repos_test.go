package manager

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"calin/internal/agents"
	"calin/internal/core"
	"calin/internal/git"
	"calin/internal/proto"
)

func exitedWith(why string) agents.Exited { return agents.Exited{Error: &why} }

// createIn is a new puppet session on those repos.
func (f *fixture) createIn(prompt string, repos ...proto.AttachRepoRequest) string {
	f.t.Helper()
	wanted := request(prompt, "puppet")
	wanted.Repos = repos
	return f.create(wanted).Session.ID
}

func (f *fixture) terminalDir(id string, sessionRepoID *string) string {
	f.t.Helper()
	dir, err := f.m.TerminalDir(f.ctx, id, sessionRepoID)
	check(f.t, err)
	return dir
}

func (f *fixture) changes(id string) []proto.RepoChanges {
	f.t.Helper()
	files, err := f.m.Files(f.ctx, id)
	check(f.t, err)
	changes, err := files.Changes(f.ctx, nil)
	check(f.t, err)
	return changes
}

func rename(t *testing.T, from, to string) {
	t.Helper()
	check(t, os.Rename(from, to))
}

func TestASessionWithoutReposWorksInItsOwnFolder(t *testing.T) {
	f := newFixture(t)
	wanted := requestIn(proto.PermissionModeAsk, "no repo", "puppet")
	wanted.Model = new("  ")
	id := f.create(wanted).Session.ID
	agent := f.agent()
	work := core.NewHome(f.dir).WorkDir(id)
	equal(t, agent.params.Cwd, work)
	equal(t, work, filepath.Join(f.dir, "sessions", id, "work"))
	equal(t, exists(work), true)
	equal(t, agent.params.AddDirs, []string{agent.artifactsDir(t)})
	equal(t, agent.params.PermissionMode, proto.PermissionModeAsk)
	// A blank model is no model: the runner chooses.
	equal(t, agent.params.Model, (*string)(nil))
	equal(t, agent.params.Resume, (*string)(nil))

	agent.emit(t, agents.TurnEnded{})
	events := f.until(id, 0, proto.SessionStatusReview)
	wantLabels(t, events, "session_status:queued", "user_message:no repo", "session_status:running", "agent_spawned", "agent_status:idle", "session_status:review")
	detail := f.get(id)
	equal(t, len(detail.Repos), 0)
	equal(t, detail.Session.Branch, (*string)(nil))
	equal(t, detail.Agents[0].Model, (*string)(nil))
	equal(t, f.terminalDir(id, nil), work)
	equal(t, len(f.changes(id)), 0)
}

func TestASessionWithTwoReposGetsAWorktreeABranchAndItsDirectories(t *testing.T) {
	f := newFixture(t)
	clones := t.TempDir()
	api, web := f.register(clones, "api"), f.register(clones, "web")
	apiHead, webHead := runGit(t, api.Path, "rev-parse", "HEAD"), runGit(t, web.Path, "rev-parse", "HEAD")
	wanted := requestIn(proto.PermissionModeAcceptEdits, "Fix the login bug", "puppet")
	wanted.Model = new("opus")
	wanted.Repos = []proto.AttachRepoRequest{attach(api), attachIn(web, proto.RepoModeLive)}
	created := f.create(wanted)
	// The answer does not wait for git.
	equal(t, created.Session.Status, proto.SessionStatusQueued)
	equal(t, len(created.Repos), 0)
	id := created.Session.ID

	agent := f.agent()
	events := f.events(id, 0, isLabel("agent_spawned"))
	wantLabels(t, events, "session_status:queued", "user_message:Fix the login bug", "session_status:preparing",
		"repo_attached:api", "repo_attached:web", "session_status:running", "agent_spawned")
	// The prompt is the cause of everything that made the session ready.
	for _, event := range events[2:] {
		equal(t, event.ParentID, &events[1].ID)
		equal(t, event.AgentID, (*string)(nil))
	}

	branch := git.SessionBranchName("Fix the login bug", id)
	worktree := worktreeIn(t, api, "Fix the login bug", id)
	detail := f.get(id)
	equal(t, detail.Session.Branch, &branch)
	equal(t, len(detail.Repos), 2)
	first, second := detail.Repos[0], detail.Repos[1]
	equal(t, first, proto.SessionRepo{
		ID: first.ID, SessionID: id, RepoID: api.ID, Name: "api", Mode: proto.RepoModeWrite,
		Path: worktree, Branch: &branch, BaseRef: &apiHead, Primary: true,
	})
	equal(t, second, proto.SessionRepo{
		ID: second.ID, SessionID: id, RepoID: web.ID, Name: "web", Mode: proto.RepoModeLive,
		Path: web.Path, BaseRef: &webHead,
	})
	equal(t, first.ID != second.ID, true)
	// The events carry exactly what the index answers with.
	attached := bodiesOf[*proto.EventRepoAttached](events)
	equal(t, []proto.SessionRepo{attached[0].Repo, attached[1].Repo}, detail.Repos)

	// A real worktree on the session's branch; the clones are where they were.
	equal(t, runGit(t, worktree, "rev-parse", "--abbrev-ref", "HEAD"), branch)
	equal(t, runGit(t, worktree, "rev-parse", "HEAD"), apiHead)
	equal(t, exists(filepath.Join(worktree, "README.md")), true)
	for _, clone := range []string{api.Path, web.Path} {
		equal(t, runGit(t, clone, "rev-parse", "--abbrev-ref", "HEAD"), "main")
	}
	equal(t, exists(filepath.Join(web.Path, ".git/worktrees")), false)

	// The agent starts in the primary repo and is granted the other one.
	equal(t, agent.params.Cwd, worktree)
	equal(t, agent.params.AddDirs, []string{web.Path, agent.artifactsDir(t)})
	equal(t, agent.params.PermissionMode, proto.PermissionModeAcceptEdits)
	equal(t, agent.params.Model, new("opus"))
	equal(t, agent.params.Resume, (*string)(nil))
	equal(t, agent.params.StartSeq, uint64(6))
	equal(t, detail.Agents[0].Model, new("opus"))

	// A terminal starts in the repo it names, else where the agent works.
	equal(t, f.terminalDir(id, nil), worktree)
	equal(t, f.terminalDir(id, &second.ID), web.Path)
	_, err := f.m.TerminalDir(f.ctx, id, new("nope"))
	refused(t, err, core.Missing, "")
}

func TestRetryFinishesPreparationOnceAndOnlyRepeatsATaskNoAgentSaw(t *testing.T) {
	f := newFixture(t)
	clones := t.TempDir()
	repo := f.register(clones, "web")
	away := filepath.Join(clones, "away")
	rename(t, repo.Path, away)
	attachment, err := f.m.StageAttachment("context.txt", []byte("important"))
	check(t, err)
	wanted := request("the original task", "puppet")
	wanted.Attachments = []string{attachment.ID}
	wanted.Repos = []proto.AttachRepoRequest{attach(repo)}
	id := f.create(wanted).Session.ID
	f.until(id, 0, proto.SessionStatusFailed)
	rename(t, away, repo.Path)
	retry := func() error { return f.m.ResumeOn(f.ctx, id, proto.ResumeRequest{Runner: new("puppet")}) }
	check(t, retry())
	first := f.agent()
	equal(t, strings.HasPrefix(first.params.Prompt, "the original task\n\n[Calin]"), true)
	equal(t, strings.Contains(first.params.Prompt, attachment.ID+"/context.txt"), true)
	equal(t, first.params.Cwd, f.get(id).Repos[0].Path)
	first.emit(t, exitedWith("lost"))
	f.until(id, first.params.StartSeq, proto.SessionStatusFailed)
	check(t, retry())
	again := f.agent()
	equal(t, again.params.Prompt, first.params.Prompt)
	equal(t, again.params.Resume, (*string)(nil))
	equal(t, again.params.AgentID, first.params.AgentID)
	refused(t, retry(), core.Conflict, "")
	again.emit(t, agents.NativeSession{ID: "saved"}, exitedWith("lost"))
	f.until(id, again.params.StartSeq, proto.SessionStatusFailed)
	check(t, retry())
	continued := f.agent()
	equal(t, continued.params.Resume, new("saved"))
	equal(t, continued.params.Prompt, "Continue where you stopped.")
}

func TestARepoThatCannotBePreparedFailsTheSessionAndAMessageTriesAgain(t *testing.T) {
	f := newFixture(t)
	clones := t.TempDir()
	api, web := f.register(clones, "api"), f.register(clones, "web")
	// The second clone vanishes between registration and use.
	away := filepath.Join(clones, "web.away")
	rename(t, web.Path, away)
	id := f.createIn("the prompt", attach(api), attach(web))
	events := f.until(id, 0, proto.SessionStatusFailed)
	equal(t, len(events), 6)
	wantLabels(t, events[:4], "session_status:queued", "user_message:the prompt", "session_status:preparing", "repo_attached:api")
	message := events[4].Body.(*proto.EventError).Message
	if !strings.HasPrefix(message, "could not prepare repo web: ") {
		t.Fatal(message)
	}
	equal(t, events[5].Body, proto.EventBody(&proto.EventSessionStatus{Status: proto.SessionStatusFailed, Reason: &message}))
	detail := f.get(id)
	equal(t, []int{len(detail.Agents), len(detail.Repos)}, []int{0, 1})
	f.wantNoStart()
	// A failed session no longer holds its repos.
	refused(t, f.m.Stop(f.ctx, id), core.Conflict, "")

	// With the clone back, a message picks the preparation up where it broke.
	rename(t, away, web.Path)
	f.send(id, "try again")
	agent := f.agent()
	rest := f.events(id, 6, isLabel("agent_spawned"))
	wantLabels(t, rest, "user_message:try again", "session_status:preparing", "repo_attached:web", "session_status:running", "agent_spawned")
	detail = f.get(id)
	equal(t, agent.params.Cwd, worktreeIn(t, api, detail.Session.Title, id))
	equal(t, agent.params.AddDirs, []string{worktreeIn(t, web, detail.Session.Title, id), agent.artifactsDir(t)})
	// No agent had seen the prompt, so this one gets it with the message.
	equal(t, agent.params.Prompt, "the prompt\n\ntry again")
	equal(t, agent.params.Resume, (*string)(nil))
	equal(t, []string{detail.Repos[0].Name, detail.Repos[1].Name}, []string{"api", "web"})
	equal(t, []bool{detail.Repos[0].Primary, detail.Repos[1].Primary}, []bool{true, false})
	equal(t, detail.Repos[0].Branch, detail.Repos[1].Branch)
}

func TestASessionStoppedWhileItsReposArePreparedCanBeContinued(t *testing.T) {
	f := newFixture(t)
	clones := t.TempDir()
	api, web := f.register(clones, "api"), f.register(clones, "web")
	id := f.createIn("stop early", attach(api), attach(web))
	// The stop lands before, between or after the two worktrees.
	check(t, f.m.Stop(f.ctx, id))
	head := uint64(len(f.until(id, 0, proto.SessionStatusCancelled)))
	equal(t, f.get(id).Session.HeadSeq, head)

	f.send(id, "go on")
	agent := f.agent()
	f.until(id, head, proto.SessionStatusRunning)
	repos := f.get(id).Repos
	equal(t, len(repos), 2)
	equal(t, []string{repos[0].Name, repos[1].Name}, []string{"api", "web"})
	equal(t, agent.params.Cwd, repos[0].Path)
	equal(t, agent.params.AddDirs, []string{repos[1].Path, agent.artifactsDir(t)})
	for _, repo := range repos {
		equal(t, exists(filepath.Join(repo.Path, "README.md")), true)
	}
}

func TestTheRepoRegistrySurvivesARestartAndGuardsReposInUse(t *testing.T) {
	f := newFixture(t)
	clones := t.TempDir()
	equal(t, len(f.m.ListRepos()), 0)
	web := f.register(clones, "web")
	api := f.register(clones, "api")
	equal(t, f.m.ListRepos(), []proto.Repo{api, web})
	// The file is the registry; the index knows nothing of it.
	file, err := os.ReadFile(filepath.Join(f.dir, "repos.json"))
	check(t, err)
	equal(t, strings.Contains(string(file), api.ID) && strings.Contains(string(file), web.Path), true)

	_, err = f.m.RegisterRepo(f.ctx, proto.RegisterRepoRequest{Path: api.Path, Name: new("other")})
	refused(t, err, core.Conflict, "")
	_, err = f.m.RegisterRepo(f.ctx, proto.RegisterRepoRequest{Path: clones})
	refused(t, err, core.Invalid, "")

	wanted := request("use the api", "")
	wanted.Repos = []proto.AttachRepoRequest{attachIn(api, proto.RepoModeLive)}
	id := f.create(wanted).Session.ID
	// From the moment the session exists, attached or not yet.
	refused(t, f.m.RemoveRepo(f.ctx, api.ID), core.Conflict, "")
	f.until(id, 0, proto.SessionStatusReview)
	refused(t, f.m.RemoveRepo(f.ctx, api.ID), core.Conflict, "")
	check(t, f.m.RemoveRepo(f.ctx, web.ID))
	refused(t, f.m.RemoveRepo(f.ctx, web.ID), core.Missing, "")

	f.shutdown()
	check(t, os.Remove(filepath.Join(f.dir, "calin.db")))
	f = start(t, f.dir, options{})
	equal(t, f.m.ListRepos(), []proto.Repo{api})
	// Still in review after the restart, so still held.
	refused(t, f.m.RemoveRepo(f.ctx, api.ID), core.Conflict, "")
	check(t, f.m.Stop(f.ctx, id))
	check(t, f.m.RemoveRepo(f.ctx, api.ID))
	equal(t, len(f.m.ListRepos()), 0)
	// Only the entry went: the clone and the session's record of it stay.
	equal(t, exists(filepath.Join(api.Path, ".git")), true)
	equal(t, len(f.get(id).Repos), 1)
}
