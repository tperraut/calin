package manager

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"calin/internal/agents"
	"calin/internal/core"
	"calin/internal/proto"
	"calin/internal/secret"
)

const toolsAddress = "http://127.0.0.1:4680/api/v1/mcp"

// onAPI is a session on the puppet runner with `api` attached as its primary repo, its agent
// started and its first turn still running.
type onAPI struct {
	*fixture
	clones string
	id     string
	agent  *puppetAgent
	api    proto.Repo
}

func startOnAPI(t *testing.T, mode proto.PermissionMode) *onAPI {
	f := newFixture(t)
	f.m.SetToolEndpoint(toolsAddress)
	clones := t.TempDir()
	api := f.register(clones, "api")
	wanted := requestIn(mode, "start", "puppet")
	wanted.Repos = []proto.AttachRepoRequest{attach(api)}
	id := f.create(wanted).Session.ID
	return &onAPI{fixture: f, clones: clones, id: id, agent: f.spawned(id), api: api}
}

// spawned is the session's first agent once it is on record too, which comes after its start.
func (f *fixture) spawned(id string) *puppetAgent {
	f.t.Helper()
	agent := f.agent()
	f.events(id, 0, isLabel("agent_spawned"))
	return agent
}

func (s *onAPI) repo(name string) proto.Repo {
	s.t.Helper()
	return s.register(s.clones, name)
}

func (s *onAPI) add(wanted proto.AttachRepoRequest) proto.SessionRepo {
	s.t.Helper()
	repo, err := s.tryAdd(wanted)
	check(s.t, err)
	return repo
}

func (s *onAPI) tryAdd(wanted proto.AttachRepoRequest) (proto.SessionRepo, error) {
	return s.attachTo(s.id, wanted)
}

func (f *fixture) attachTo(id string, wanted proto.AttachRepoRequest) (proto.SessionRepo, error) {
	ctx, cancel := context.WithTimeout(f.ctx, patience)
	defer cancel()
	return f.m.AttachRepo(ctx, id, wanted)
}

// agentAdd attaches a repo for the agent, through Calin's tools.
func (s *onAPI) agentAdd(name string, mode *proto.RepoMode) (proto.SessionRepo, error) {
	ctx, cancel := context.WithTimeout(s.ctx, patience)
	defer cancel()
	ref, known := s.m.AgentForToken(tokenOf(s.t, s.agent))
	equal(s.t, known, true)
	attached, err := s.m.AgentAttachRepo(ctx, ref, name, mode)
	if err != nil {
		return proto.SessionRepo{}, err
	}
	return *attached.Attached, nil
}

func (s *onAPI) head() uint64 { return s.headOf(s.id) }

func (f *fixture) headOf(id string) uint64 {
	f.t.Helper()
	return f.get(id).Session.HeadSeq
}

func (s *onAPI) wantStatus(want proto.SessionStatus) {
	s.t.Helper()
	equal(s.t, s.get(s.id).Session.Status, want)
}

// after are the events after a sequence number: every command of these tests is answered only once
// its events are written.
func (f *fixture) after(id string, seq uint64) []*proto.Event {
	f.t.Helper()
	return f.log(id)[seq:]
}

// settleTurn ends the turn of that agent and waits until its session is in review.
func (f *fixture) settleTurn(agent *puppetAgent) {
	f.t.Helper()
	id := agent.params.SessionID
	after := f.headOf(id)
	agent.emit(f.t, agents.TurnEnded{})
	f.until(id, after, proto.SessionStatusReview)
}

// exitAgent lets the agent exit between turns and waits until that is on record.
func (f *fixture) exitAgent(agent *puppetAgent) {
	f.t.Helper()
	id := agent.params.SessionID
	after := f.headOf(id)
	agent.emit(f.t, agents.Exited{})
	f.events(id, after, isLabel("agent_status:done"))
}

func (s *onAPI) breakAgent() {
	s.t.Helper()
	after := s.head()
	s.agent.emit(s.t, exitedWith("boom"))
	s.until(s.id, after, proto.SessionStatusFailed)
}

func (s *onAPI) stopSession() {
	s.t.Helper()
	stopping := async(func() error { return s.m.Stop(s.ctx, s.id) })
	s.agent.obeyStop(s.t)
	check(s.t, finish(s.t, stopping))
}

// fileAccessAsk is a permission request of the agent to read or write those files.
func fileAccessAsk(id string, write bool, paths ...string) agents.PermissionAsk {
	tool, kind := "Read", proto.ToolKindRead
	if write {
		tool, kind = "Edit", proto.ToolKindEdit
	}
	input, err := json.Marshal(map[string]string{"file_path": paths[0]})
	if err != nil {
		panic(err)
	}
	return agents.PermissionAsk{
		Request: proto.PermissionRequest{ID: id, ToolName: tool, ToolKind: kind, Title: strings.Join(paths, " "), Input: input},
		Access:  agents.ToolAccess{Kind: agents.Files, Paths: paths, Write: write},
	}
}

func allowedOpening(id string, opened ...proto.SessionRepo) agents.Decision {
	allowed := decided(id, proto.PermissionDecisionAllow, nil)
	for _, repo := range opened {
		allowed.Grants = append(allowed.Grants, agents.DirGrant{Dir: repo.Path, Write: repo.Mode != proto.RepoModeRead})
	}
	return allowed
}

// wantToldNo checks a denial that comes with words for the agent, and gives them.
func (a *puppetAgent) wantToldNo(t *testing.T, requestID string) string {
	t.Helper()
	got, ok := a.input(t).(agents.Decision)
	if !ok || got.Message == nil {
		t.Fatalf("the agent was told %#v, not a denial with its reason", got)
	}
	equal(t, got, decided(requestID, proto.PermissionDecisionDeny, got.Message))
	return *got.Message
}

func tokenOf(t *testing.T, agent *puppetAgent) secret.Secret {
	t.Helper()
	if agent.params.ToolEndpoint == nil {
		t.Fatal("no tool endpoint")
	}
	token, based := strings.CutPrefix(*agent.params.ToolEndpoint, toolsAddress+"/")
	equal(t, based, true)
	return secret.New(token)
}

func (f *fixture) wantDeadToken(token secret.Secret) {
	f.t.Helper()
	if agent, live := f.m.AgentForToken(token); live {
		f.t.Fatalf("the token is still that of %v", agent)
	}
}

func wantIn(t *testing.T, text string, parts ...string) {
	t.Helper()
	for _, part := range parts {
		if !strings.Contains(text, part) {
			t.Fatalf("no %q in:\n%s", part, text)
		}
	}
}

func modesOf(repos []proto.SessionRepo) []string {
	var modes []string
	for _, repo := range repos {
		modes = append(modes, repo.Name+":"+string(repo.Mode))
	}
	return modes
}

func readBack(t *testing.T, path ...string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(path...))
	check(t, err)
	return string(data)
}

func TestARepoAttachedByTheUserIsReadyAtOnceAndTheAgentIsToldWithTheNextMessage(t *testing.T) {
	s := startOnAPI(t, proto.PermissionModeAutonomous)
	web, docs := s.repo("web"), s.repo("docs")
	webHead := runGit(t, web.Path, "rev-parse", "HEAD")
	before := s.head()

	// While the turn is running: a worktree on the session's branch.
	attached := s.add(attach(web))
	detail := s.get(s.id)
	branch := detail.Session.Branch
	worktree := worktreeIn(t, web, detail.Session.Title, s.id)
	equal(t, attached, proto.SessionRepo{
		ID:        attached.ID,
		SessionID: s.id,
		RepoID:    web.ID,
		Name:      "web",
		Mode:      proto.RepoModeWrite,
		Path:      worktree,
		Branch:    branch,
		BaseRef:   &webHead,
		// The agent already works somewhere.
		Primary: false,
	})
	equal(t, runGit(t, worktree, "rev-parse", "--abbrev-ref", "HEAD"), *branch)
	equal(t, len(detail.Repos), 2)
	equal(t, detail.Repos[1], attached)
	s.wantStatus(proto.SessionStatusRunning)

	// One event, by nobody in particular: the user did it.
	events := s.after(s.id, before)
	wantLabels(t, events, "repo_attached:web")
	equal(t, events[0].AgentID, (*string)(nil))
	equal(t, events[0].Body, proto.EventBody(&proto.EventRepoAttached{Repo: attached}))

	// What the agent writes there shows in the session's changes.
	writeFile(t, worktree, "src/new.rs", "pub fn new() {}\n")
	changes := s.changes(s.id)
	equal(t, len(changes), 2)
	equal(t, changes[1].SessionRepoID, attached.ID)
	equal(t, changes[1].Files[0].Path, "src/new.rs")

	// In review, in the other two modes: the clone itself.
	s.settleTurn(s.agent)
	live := s.add(attachIn(docs, proto.RepoModeLive))
	equal(t, live.Mode, proto.RepoModeLive)
	equal(t, live.Path, docs.Path)
	equal(t, live.Branch, (*string)(nil))
	notes := s.repo("notes")
	read := s.add(attachIn(notes, proto.RepoModeRead))
	equal(t, read.Mode, proto.RepoModeRead)
	equal(t, read.Path, notes.Path)
	equal(t, exists(filepath.Join(docs.Path, ".git/worktrees")), false)

	// The next message carries one note per repo, ahead of the user's text; the transcript holds the
	// text as the user wrote it.
	s.send(s.id, "go on\nplease")
	s.agent.wantInput(t, agents.UserMessage(fmt.Sprintf(
		"[Calin] The user attached the repository `web` to this session in write mode. It is at %s\n"+
			"[Calin] The user attached the repository `docs` to this session in live mode. It is at %s\n"+
			"[Calin] The user attached the repository `notes` to this session in read mode. It is at %s\n"+
			"\ngo on\nplease", attached.Path, docs.Path, notes.Path)))
	said := bodiesOf[*proto.EventUserMessage](s.after(s.id, before))
	equal(t, len(said), 1)
	equal(t, said[0].Text, "go on\nplease")

	// Told once: the message after that is the user's text alone.
	s.settleTurn(s.agent)
	s.send(s.id, "and then?")
	s.agent.wantInput(t, agents.UserMessage("and then?"))
}

func TestANoteWaitsForAMessageThatWasQueuedBehindTheTurn(t *testing.T) {
	s := startOnAPI(t, proto.PermissionModeAutonomous)
	web := s.repo("web")
	// Queued first, then the repo: the message is delivered after both.
	s.send(s.id, "next")
	attached := s.add(attach(web))
	s.agent.emit(t, agents.TurnEnded{})
	delivered, ok := s.agent.input(t).(agents.UserMessage)
	equal(t, ok, true)
	equal(t, strings.HasPrefix(string(delivered), "[Calin] The user attached the repository `web`"), true)
	wantIn(t, string(delivered), attached.Path)
	equal(t, strings.HasSuffix(string(delivered), "\n\nnext"), true)
}

func TestAttachingIsRefusedOutsideTheStatesAndCasesTheContractAllows(t *testing.T) {
	s := startOnAPI(t, proto.PermissionModeAsk)
	web, docs := s.repo("web"), s.repo("docs")
	wantConflict := func(wanted proto.AttachRepoRequest) {
		t.Helper()
		_, err := s.tryAdd(wanted)
		refused(t, err, core.Conflict, "")
	}

	// Unknown session, unknown repo, a repo that is already attached.
	_, err := s.attachTo(unknownID, attach(web))
	refused(t, err, core.NotFound, "")
	_, err = s.tryAdd(proto.AttachRepoRequest{RepoID: "nope"})
	refused(t, err, core.Missing, "")
	wantConflict(attachIn(s.api, proto.RepoModeRead))

	// Waiting on a permission request is a state that takes repos.
	s.agent.emit(t, askFor("p1", ""))
	s.waitingRequest(s.id, 0)
	s.add(attach(web))
	wantConflict(attach(web))
	s.wantStatus(proto.SessionStatusWaiting)

	// Cancelled, and failed: no.
	s.stopSession()
	s.wantStatus(proto.SessionStatusCancelled)
	wantConflict(attach(docs))
	s.send(s.id, "again")
	s.agent = s.fixture.agent()
	s.breakAgent()
	wantConflict(attach(docs))
	equal(t, len(s.get(s.id).Repos), 2)
}

func TestARepoWithoutACloneCannotBeAttachedOrStartedWith(t *testing.T) {
	s := startOnAPI(t, proto.PermissionModeAutonomous)
	home := gitRepo(t, s.clones, "home")
	writeFile(t, home, ".calin/repos.yaml", "repos:\n  far: { url: git@github.com:you/far.git }\n")
	s.configure(proto.Settings{HomeRepo: &home})
	repos := s.m.ListRepos()
	far := repoCalled(t, repos, "far")
	equal(t, far.Available, false)

	_, err := s.tryAdd(attach(far))
	refused(t, err, core.Conflict, "")
	wanted := request("needs far", "puppet")
	wanted.Repos = []proto.AttachRepoRequest{attach(far)}
	_, err = s.m.CreateSession(s.ctx, wanted)
	refused(t, err, core.Conflict, "")
	// The home repo itself attaches like any other clone.
	equal(t, s.add(attachIn(repos[0], proto.RepoModeLive)).Path, home)
}

func repoCalled(t *testing.T, repos []proto.Repo, name string) proto.Repo {
	t.Helper()
	at := slices.IndexFunc(repos, func(repo proto.Repo) bool { return repo.Name == name })
	if at < 0 {
		t.Fatalf("no repo is named %s", name)
	}
	return repos[at]
}

func TestAnAttachWhoseWorktreeCannotBeMadeFailsAloneAndTheNextGoesOn(t *testing.T) {
	s := startOnAPI(t, proto.PermissionModeAutonomous)
	web, docs := s.repo("web"), s.repo("docs")
	before := s.head()
	// Something that is not a worktree is where web's would go.
	target := worktreeIn(t, web, s.get(s.id).Session.Title, s.id)
	writeFile(t, filepath.Dir(target), filepath.Base(target), "in the way")

	if _, err := s.tryAdd(attach(web)); err == nil {
		t.Fatal("web was attached over a file")
	}
	equal(t, s.add(attach(docs)).Name, "docs")
	wantLabels(t, s.after(s.id, before), "repo_attached:docs")
	s.wantStatus(proto.SessionStatusRunning)
}

func TestTwoAttachesAtOnceAreMadeOneAfterTheOther(t *testing.T) {
	s := startOnAPI(t, proto.PermissionModeAutonomous)
	web, docs := s.repo("web"), s.repo("docs")
	before := s.head()
	adding := func(repo proto.Repo) <-chan error {
		return async(func() error {
			_, err := s.tryAdd(attach(repo))
			return err
		})
	}
	first, second, again := adding(web), adding(docs), adding(web)
	// The same repo twice: one of the two requests wins.
	one, other := finish(t, first), finish(t, again)
	if one == nil {
		one, other = other, one
	}
	check(t, other)
	refused(t, one, core.Conflict, "")
	check(t, finish(t, second))
	events := labels(s.after(s.id, before))
	slices.Sort(events)
	equal(t, events, []string{"repo_attached:docs", "repo_attached:web"})
	equal(t, len(s.get(s.id).Repos), 3)
}

func TestAnAgentIsStartedWithATokenOfItsOwnThatDiesWithIt(t *testing.T) {
	s := startOnAPI(t, proto.PermissionModeAutonomous)
	token := tokenOf(t, s.agent)
	equal(t, regexp.MustCompile(`^[0-9a-fA-F]{32,}$`).MatchString(token.Reveal()), true)
	lead := core.AgentRef{SessionID: s.id, AgentID: s.get(s.id).Agents[0].ID}
	wantAgent := func(token secret.Secret) {
		t.Helper()
		agent, live := s.m.AgentForToken(token)
		equal(t, live, true)
		equal(t, agent, lead)
	}
	wantAgent(token)
	s.wantDeadToken(secret.New("nope"))
	s.wantDeadToken(secret.New(""))

	// The prompt addition names the repos and the tools.
	wantIn(t, *s.agent.params.SystemPrompt, "running inside Calin", "- api (write, primary) at "+s.agent.params.Cwd, "`attach_repo`")

	// The token outlives turns, not the agent.
	s.settleTurn(s.agent)
	wantAgent(token)
	s.exitAgent(s.agent)
	s.wantDeadToken(token)

	// The same agent started again has another token.
	s.send(s.id, "again")
	s.agent = s.fixture.agent()
	second := tokenOf(t, s.agent)
	equal(t, second.Equal(token), false)
	wantAgent(second)
	s.wantDeadToken(token)

	// Stopped, failed or shut down: revoked each time.
	s.stopSession()
	s.wantDeadToken(second)
	s.send(s.id, "third")
	s.agent = s.fixture.agent()
	third := tokenOf(t, s.agent)
	wantAgent(third)
	s.breakAgent()
	s.wantDeadToken(third)
	s.send(s.id, "fourth")
	fourth := tokenOf(t, s.fixture.agent())
	wantAgent(fourth)
	s.shutdown()
	s.wantDeadToken(fourth)
}

func TestWithoutAKnownAddressAgentsStartWithoutTools(t *testing.T) {
	f := newFixture(t)
	_, agent := f.puppet("no server")
	equal(t, agent.params.ToolEndpoint, (*string)(nil))
	prompt := *agent.params.SystemPrompt
	wantIn(t, prompt, "No repository is attached to this session yet.")
	equal(t, strings.Contains(prompt, "attach_repo"), false)
}

func TestAnAgentAttachesARepoThroughItsTokenAndGetsThePath(t *testing.T) {
	s := startOnAPI(t, proto.PermissionModeAutonomous)
	web := s.repo("web")
	s.repo("docs")
	agent, _ := s.m.AgentForToken(tokenOf(t, s.agent))
	before := s.head()

	// What it can see: every repo, with how it takes part in the session.
	seen, err := s.m.AgentRepos(s.ctx, agent)
	check(t, err)
	var summary []string
	for _, entry := range seen {
		mode := "none"
		if entry.Attached != nil {
			mode = string(entry.Attached.Mode)
		}
		summary = append(summary, entry.Repo.Name+":"+mode)
	}
	equal(t, summary, []string{"api:write", "docs:none", "web:none"})

	attached, err := s.agentAdd("web", nil)
	check(t, err)
	equal(t, attached.RepoID, web.ID)
	equal(t, attached.Mode, proto.RepoModeWrite)
	equal(t, readBack(t, attached.Path, "README.md"), "# readme\n")
	events := s.after(s.id, before)
	wantLabels(t, events, "repo_attached:web")
	// The agent asked: the event is its own, caused by the turn it is in.
	equal(t, events[0].AgentID, &agent.AgentID)
	prompt := s.events(s.id, 0, isLabel("user_message:start"))
	equal(t, events[0].ParentID, &prompt[len(prompt)-1].ID)

	// Refusals the agent can act on.
	_, err = s.agentAdd("nope", nil)
	refused(t, err, core.Missing, "")
	wantIn(t, err.Error(), "nope")
	_, err = s.agentAdd("web", nil)
	refused(t, err, core.Conflict, "")
	wantIn(t, err.Error(), attached.Path)
	_, err = s.agentAdd("docs", new(proto.RepoModeLive))
	refused(t, err, core.Invalid, "")
	read, err := s.agentAdd("docs", new(proto.RepoModeRead))
	check(t, err)
	equal(t, read.Mode, proto.RepoModeRead)

	// The tool's result told the agent: no note with the next message.
	s.settleTurn(s.agent)
	s.send(s.id, "thanks")
	s.agent.wantInput(t, agents.UserMessage("thanks"))
}

func TestARepoAttachedReadOnlyCanBeAttachedAgainInWriteMode(t *testing.T) {
	s := startOnAPI(t, proto.PermissionModeAcceptEdits)
	docs, other := s.repo("docs"), s.repo("web")
	read, err := s.agentAdd("docs", new(proto.RepoModeRead))
	check(t, err)
	_, err = s.agentAdd("docs", new(proto.RepoModeRead))
	refused(t, err, core.Conflict, "")
	s.add(attach(other))

	written, err := s.agentAdd("docs", nil)
	check(t, err)
	equal(t, written.RepoID, docs.ID)
	equal(t, written.Mode, proto.RepoModeWrite)
	equal(t, written.Path == read.Path, false)
	equal(t, readBack(t, written.Path, "README.md"), "# readme\n")
	detail := s.get(s.id)
	equal(t, written.Branch, detail.Repos[0].Branch)
	// In the place the read entry had.
	equal(t, modesOf(detail.Repos), []string{"api:write", "docs:write", "web:write"})

	// Every other repeat is refused: write again, or write to read.
	for _, mode := range []*proto.RepoMode{nil, new(proto.RepoModeRead), new(proto.RepoModeWrite)} {
		_, err := s.agentAdd("docs", mode)
		refused(t, err, core.Conflict, "")
		wantIn(t, err.Error(), written.Path)
	}
	_, err = s.tryAdd(attachIn(other, proto.RepoModeRead))
	refused(t, err, core.Conflict, "")

	// The worktree is inside the clone the read entry named: only the write entry decides, and an
	// edit there is allowed.
	s.agent.emit(t, fileAccessAsk("w1", true, written.Path+"/README.md"))
	s.agent.wantInput(t, allowedOpening("w1", written))
}

func TestAPrimaryRepoAttachedReadOnlyCannotBeAttachedAgainInWriteMode(t *testing.T) {
	f := newFixture(t)
	api := f.register(t.TempDir(), "api")
	wanted := requestIn(proto.PermissionModeAcceptEdits, "start", "puppet")
	wanted.Repos = []proto.AttachRepoRequest{attachIn(api, proto.RepoModeRead)}
	id := f.create(wanted).Session.ID
	f.agent()
	before := f.get(id).Repos

	_, err := f.attachTo(id, attach(api))
	refused(t, err, core.Conflict, "")
	wantIn(t, err.Error(), "primary")
	equal(t, f.get(id).Repos, before)
}

func TestInAcceptEditsThePolicyAnswersForTheSessionsReposAndOpensEachOnce(t *testing.T) {
	s := startOnAPI(t, proto.PermissionModeAcceptEdits)
	web := s.add(attach(s.repo("web")))
	docs := s.add(attachIn(s.repo("docs"), proto.RepoModeRead))
	before := s.head()

	// The first write in a repo attached after the start opens it.
	s.agent.emit(t, fileAccessAsk("w1", true, web.Path+"/src/new.rs"))
	s.agent.wantInput(t, allowedOpening("w1", web))
	// After that the policy still answers, with nothing left to open.
	s.agent.emit(t, fileAccessAsk("w2", true, web.Path+"/README.md"))
	s.agent.wantInput(t, allowedOpening("w2"))
	// A read-only repo is opened for reading only, by its first read.
	s.agent.emit(t, fileAccessAsk("r1", false, docs.Path+"/README.md"))
	readOnly := decided("r1", proto.PermissionDecisionAllow, nil)
	readOnly.Grants = []agents.DirGrant{{Dir: docs.Path, Write: false}}
	s.agent.wantInput(t, readOnly)
	// Writing there is refused, with words for the agent.
	s.agent.emit(t, fileAccessAsk("w3", true, docs.Path+"/README.md"))
	wantIn(t, s.agent.wantToldNo(t, "w3"), "read-only")
	// The repo the agent was started in needs no opening.
	s.agent.emit(t, fileAccessAsk("w4", true, filepath.Join(s.agent.params.Cwd, "src/lib.rs")))
	s.agent.wantInput(t, allowedOpening("w4"))
	// Calin's own tools are allowed in every mode.
	s.agent.emit(t, agents.PermissionAsk{
		Request: proto.PermissionRequest{
			ID: "t1", ToolName: "mcp__calin__attach_repo", ToolKind: proto.ToolKindOther, Title: "attach_repo",
			Input: []byte(`{"name":"web"}`),
		},
		Access: agents.ToolAccess{Kind: agents.Orchestrator},
	})
	s.agent.wantInput(t, allowedOpening("t1"))

	// Every one of these is on record as the policy's decision.
	events := s.after(s.id, before)
	wantLabels(t, events,
		"permission_requested:Edit", "permission_resolved:allow:policy",
		"permission_requested:Edit", "permission_resolved:allow:policy",
		"permission_requested:Read", "permission_resolved:allow:policy",
		"permission_requested:Edit", "permission_resolved:deny:policy",
		"permission_requested:Edit", "permission_resolved:allow:policy",
		"permission_requested:mcp__calin__attach_repo", "permission_resolved:allow:policy",
	)
	why := events[7].Body.(*proto.EventPermissionResolved).Message
	equal(t, why != nil && strings.Contains(*why, "docs"), true)
	equal(t, events[1].ParentID, &events[0].ID)
	s.wantStatus(proto.SessionStatusRunning)

	// Outside every repo, and for a command, the user is still asked.
	s.agent.emit(t, fileAccessAsk("o1", true, "/etc/hosts"))
	_, _, request := s.waitingRequest(s.id, before)
	equal(t, request.ID, "o1")
	s.agent.emit(t, askFor("b1", ""))
	// On record before o1 is answered: the driver takes output and commands in either order, and b1
	// is what keeps the session waiting.
	s.events(s.id, before, isLabel("permission_requested:Bash"))
	check(t, s.m.ResolvePermission(s.ctx, s.id, "o1", proto.PermissionDecisionDeny, nil))
	s.agent.wantInput(t, decided("o1", proto.PermissionDecisionDeny, nil))
	s.wantStatus(proto.SessionStatusWaiting)
}

func TestInAskModeReadsAreFreeWritesWaitAndTheUsersAllowOpensTheRepo(t *testing.T) {
	s := startOnAPI(t, proto.PermissionModeAsk)
	web := s.add(attach(s.repo("web")))
	docs := s.add(attachIn(s.repo("docs"), proto.RepoModeRead))
	before := s.head()

	// A write inside a write repo waits for the user, as every write does.
	s.agent.emit(t, fileAccessAsk("w1", true, web.Path+"/a.txt"))
	_, _, request := s.waitingRequest(s.id, before)
	equal(t, request.ID, "w1")
	s.allow(s.id, "w1")
	// The user's allow is the first one for that repo, so it opens it.
	s.agent.wantInput(t, allowedOpening("w1", web))
	// A read anywhere in the session's repos is allowed without asking.
	s.agent.emit(t, fileAccessAsk("r1", false, web.Path+"/a.txt"))
	s.agent.wantInput(t, allowedOpening("r1"))
	s.agent.emit(t, fileAccessAsk("r2", false, docs.Path+"/README.md"))
	s.agent.wantInput(t, allowedOpening("r2", docs))
	// A write to the read-only repo never reaches the user.
	s.agent.emit(t, fileAccessAsk("w2", true, docs.Path+"/README.md"))
	s.agent.wantToldNo(t, "w2")
	s.wantStatus(proto.SessionStatusRunning)
	// A user's denial opens nothing.
	extra := s.add(attach(s.repo("extra")))
	after := s.head()
	s.agent.emit(t, fileAccessAsk("w3", true, extra.Path+"/a.txt"))
	s.waitingRequest(s.id, after)
	check(t, s.m.ResolvePermission(s.ctx, s.id, "w3", proto.PermissionDecisionDeny, new("no")))
	s.agent.wantInput(t, decided("w3", proto.PermissionDecisionDeny, new("no")))
}

func TestInAutonomousModeOnlyAWriteToAReadOnlyRepoIsRefused(t *testing.T) {
	s := startOnAPI(t, proto.PermissionModeAutonomous)
	docs := s.add(attachIn(s.repo("docs"), proto.RepoModeRead))
	s.agent.emit(t, fileAccessAsk("w1", true, docs.Path+"/x.md"))
	s.agent.wantToldNo(t, "w1")
	s.agent.emit(t, fileAccessAsk("w2", true, "/etc/hosts"))
	s.agent.wantInput(t, allowedOpening("w2"))
	s.agent.emit(t, askFor("b1", ""))
	s.agent.wantInput(t, allowedOpening("b1"))
}

func TestARestartedAgentIsGivenTheReposAttachedSinceExceptTheReadOnlyOnes(t *testing.T) {
	s := startOnAPI(t, proto.PermissionModeAcceptEdits)
	web := s.add(attach(s.repo("web")))
	docs := s.add(attachIn(s.repo("docs"), proto.RepoModeRead))
	first := s.agent
	equal(t, first.params.AddDirs, []string{first.artifactsDir(t)})
	s.settleTurn(first)
	s.exitAgent(first)
	s.send(s.id, "again")
	again := s.fixture.agent()

	// Same working directory; the write repo is a directory of its own now.
	equal(t, again.params.Cwd, first.params.Cwd)
	equal(t, again.params.AddDirs, []string{web.Path, again.artifactsDir(t)})
	wantIn(t, *again.params.SystemPrompt, "- web (write) at "+web.Path, "- docs (read) at "+docs.Path)
	// The agent starts over knowing its repos: the note is not sent as well.
	equal(t, again.params.Prompt, "again")

	// Nothing to open for the repo it was started with; the read-only one is still opened by its
	// first read.
	again.emit(t, fileAccessAsk("w1", true, web.Path+"/a.txt"))
	again.wantInput(t, allowedOpening("w1"))
	again.emit(t, fileAccessAsk("r1", false, docs.Path+"/README.md"))
	again.wantInput(t, allowedOpening("r1", docs))
}

func TestASessionStartedWithoutReposKeepsItsWorkingDirectoryWhenOneIsAttached(t *testing.T) {
	f := newFixture(t)
	web := f.register(t.TempDir(), "web")
	id, agent := f.puppet("no repos")
	workDir := core.NewHome(f.dir).WorkDir(id)
	equal(t, agent.params.Cwd, workDir)
	attached, err := f.attachTo(id, attach(web))
	check(t, err)
	equal(t, attached.Primary, false)
	equal(t, attached.Path, worktreeIn(t, web, f.get(id).Session.Title, id))

	// A restart must find the conversation where it was left.
	f.settleTurn(agent)
	f.exitAgent(agent)
	f.send(id, "again")
	again := f.agent()
	equal(t, again.params.Cwd, workDir)
	equal(t, again.params.AddDirs, []string{attached.Path, again.artifactsDir(t)})
	equal(t, f.terminalDir(id, nil), workDir)
}

func TestAnAgentThatWorksInAReadOnlyRepoAsksAboutEveryEdit(t *testing.T) {
	f := newFixture(t)
	clones := t.TempDir()
	docs, api := f.register(clones, "docs"), f.register(clones, "api")
	wanted := requestIn(proto.PermissionModeAcceptEdits, "read it", "puppet")
	wanted.Repos = []proto.AttachRepoRequest{attachIn(docs, proto.RepoModeRead), attach(api)}
	id := f.create(wanted).Session.ID
	agent := f.agent()
	// Started where it would otherwise edit without asking: it must ask.
	equal(t, agent.params.Cwd, docs.Path)
	equal(t, agent.params.PermissionMode, proto.PermissionModeAsk)
	detail := f.get(id)
	equal(t, detail.Session.PermissionMode, proto.PermissionModeAcceptEdits)
	worktree := detail.Repos[1].Path
	equal(t, agent.params.AddDirs, []string{worktree, agent.artifactsDir(t)})

	// The session still accepts edits where they are allowed, and refuses them in the read-only repo.
	agent.emit(t, fileAccessAsk("w1", true, worktree+"/a.rs"))
	agent.wantInput(t, allowedOpening("w1"))
	agent.emit(t, fileAccessAsk("w2", true, docs.Path+"/README.md"))
	agent.wantToldNo(t, "w2")
	agent.emit(t, fileAccessAsk("r1", false, docs.Path+"/README.md"))
	agent.wantInput(t, allowedOpening("r1"))
}

func TestARepoIsAttachedInReviewAfterTheAgentHasExited(t *testing.T) {
	s := startOnAPI(t, proto.PermissionModeAutonomous)
	web := s.repo("web")
	s.settleTurn(s.agent)
	s.exitAgent(s.agent)
	attached := s.add(attach(web))
	equal(t, readBack(t, attached.Path, "README.md"), "# readme\n")
	s.wantStatus(proto.SessionStatusReview)
	// No agent to tell: the next start names the repo in its prompt.
	s.send(s.id, "use it")
	again := s.fixture.agent()
	equal(t, again.params.Prompt, "use it")
	equal(t, again.params.AddDirs, []string{attached.Path, again.artifactsDir(t)})
	wantIn(t, *again.params.SystemPrompt, "- web (write) at")
}

// declaring is a manager whose home repo declares `api` as entry says and `plain` with nothing, both
// registered by hand so that they have a clone.
func declaring(t *testing.T, entry string, config func(*Config)) (f *fixture, api proto.Repo) {
	t.Helper()
	f = start(t, t.TempDir(), options{config: config})
	clones := t.TempDir()
	home := gitRepo(t, clones, "home")
	writeFile(t, home, ".calin/repos.yaml", "repos:\n  api: "+entry+"\n  plain: {}\n")
	f.register(clones, "api")
	f.register(clones, "plain")
	f.configure(proto.Settings{HomeRepo: &home})
	return f, repoCalled(t, f.m.ListRepos(), "api")
}

// withSetup declares `api` with that setup command, and how long it may run.
func withSetup(t *testing.T, setup string, limit time.Duration) (f *fixture, api proto.Repo) {
	t.Helper()
	f, api = declaring(t, fmt.Sprintf("{ setup: %q }", setup), func(config *Config) { config.SetupLimit = limit })
	equal(t, api.Setup, &setup)
	return f, api
}

// shortSetup is a limit a slow setup command hits soon.
const shortSetup = 400 * time.Millisecond

// setupItems are the items of a setup as it started and as it ended.
func setupItems(events []*proto.Event) []proto.Item {
	var items []proto.Item
	for _, event := range events {
		if started, ok := event.Body.(*proto.EventItemStarted); ok {
			items = append(items, started.Item)
		}
		if completed, ok := event.Body.(*proto.EventItemCompleted); ok {
			items = append(items, completed.Item)
		}
	}
	return items
}

func setupOutput(t *testing.T, item proto.Item) string {
	t.Helper()
	tool, ok := item.Content.(*proto.ContentTool)
	if !ok || tool.Output == nil {
		t.Fatalf("no output in %s", shown(item))
	}
	return *tool.Output
}

func TestTheSetupCommandRunsInANewWorktreeBeforeTheAgentStarts(t *testing.T) {
	command := "echo fetching; echo ready > setup.txt; echo warned >&2"
	f, api := withSetup(t, command, patience)
	id := f.createIn("with setup", attach(api))
	// The agent starts in a worktree that is set up.
	equal(t, readBack(t, f.agent().params.Cwd, "setup.txt"), "ready\n")

	events := f.events(id, 0, isLabel("agent_spawned"))
	wantLabels(t, events,
		"session_status:queued",
		"user_message:with setup",
		"session_status:preparing",
		"repo_attached:api",
		"item_started",
		"item_completed",
		"session_status:running",
		"agent_spawned",
	)
	// A tool call nobody but the orchestrator made, caused by the prompt.
	for _, event := range events[4:6] {
		equal(t, event.AgentID, (*string)(nil))
		equal(t, event.ParentID, &events[1].ID)
	}
	items := setupItems(events)
	equal(t, len(items), 2)
	started, completed := items[0], items[1]
	equal(t, started.ID, completed.ID)
	equal(t, started.Status, proto.ItemStatusRunning)
	equal(t, completed.Status, proto.ItemStatusCompleted)
	content := *completed.Content.(*proto.ContentTool)
	var input map[string]string
	check(t, json.Unmarshal(content.Input, &input))
	equal(t, input, map[string]string{"command": command, "repo": "api"})
	equal(t, len(content.Locations), 0)
	content.Input, content.Locations = nil, nil
	equal(t, content, proto.ContentTool{
		Name: "setup", ToolKind: proto.ToolKindExecute, Title: command, Output: new("fetching\nwarned\n"),
	})
}

func TestAFailingSetupIsAnErrorInTheTranscriptAndTheSessionGoesOn(t *testing.T) {
	f, api := withSetup(t, "echo no network >&2; exit 7", patience)
	id := f.createIn("broken setup", attach(api))
	f.agent().emit(t, agents.TurnEnded{})
	events := f.until(id, 0, proto.SessionStatusReview)
	wantLabels(t, events[3:8],
		"repo_attached:api",
		"item_started",
		"item_completed",
		"error:the setup command of api failed (exit status: 7)",
		"session_status:running",
	)
	completed := setupItems(events)[1]
	equal(t, completed.Status, proto.ItemStatusFailed)
	equal(t, setupOutput(t, completed), "no network\n")
	equal(t, events[6].AgentID, (*string)(nil))
}

func TestStoppingDuringASetupCancelsItAndKeepsItsEndOnRecord(t *testing.T) {
	f, api := withSetup(t, "sleep 30", patience)
	id := f.createIn("stopped setup", attach(api))
	before := f.events(id, 0, isLabel("item_started"))
	check(t, finish(t, async(func() error { return f.m.Stop(f.ctx, id) })))
	events := f.until(id, 0, proto.SessionStatusCancelled)
	wantLabels(t, events[len(before):], "item_completed", "error:the setup command of api was cancelled", "session_status:cancelled")
	equal(t, setupItems(events)[1].Status, proto.ItemStatusFailed)
	// No agent was ever started.
	f.wantNoStart()
}

func TestASetupThatRunsPastTheLimitIsStopped(t *testing.T) {
	f, api := withSetup(t, "echo slow; sleep 30", shortSetup)
	started := time.Now()
	id := f.createIn("slow setup", attach(api))
	f.agent()
	equal(t, time.Since(started) < 15*time.Second, true)
	events := f.until(id, 0, proto.SessionStatusRunning)
	wantLabels(t, events[5:7], "item_completed", "error:the setup command of api was stopped: it ran longer than 400ms")
	completed := setupItems(events)[1]
	equal(t, completed.Status, proto.ItemStatusFailed)
	equal(t, setupOutput(t, completed), "slow\n")
}

func TestAnAttachMidSessionReturnsAfterItsSetupAndOnlyAWorktreeGetsOne(t *testing.T) {
	f, api := withSetup(t, "pwd > where.txt", patience)
	repos := f.m.ListRepos()
	id := f.createIn("start plain", attach(repoCalled(t, repos, "plain")))
	f.spawned(id)
	before := f.headOf(id)

	attached, err := f.attachTo(id, attach(api))
	check(t, err)
	// Ready means set up: the command has run where the agent will work.
	equal(t, readBack(t, attached.Path, "where.txt"), attached.Path+"\n")
	events := f.after(id, before)
	wantLabels(t, events, "repo_attached:api", "item_started", "item_completed")
	for _, event := range events {
		equal(t, event.AgentID, (*string)(nil))
	}

	// The clone itself is the user's: nothing is run in it.
	before = f.headOf(id)
	_, err = f.attachTo(id, attachIn(repos[0], proto.RepoModeLive))
	check(t, err)
	wantLabels(t, f.after(id, before), "repo_attached:home")
	equal(t, exists(filepath.Join(api.Path, "where.txt")), false)
}

// removeWorktree asks to remove a worktree and gives why it was refused; empty when it was not.
func (f *fixture) removeWorktree(id, sessionRepoID string, discardUnsaved, deleteAttachments bool) string {
	f.t.Helper()
	wanted := proto.WorktreeRef{SessionID: id, SessionRepoID: sessionRepoID}
	result, err := f.m.RemoveWorktrees(f.ctx, proto.RemoveWorktreesRequest{
		Worktrees:         []proto.WorktreeRef{wanted},
		DiscardUnsaved:    discardUnsaved,
		DeleteAttachments: deleteAttachments,
	})
	check(f.t, err)
	if len(result.Refused) == 0 {
		equal(f.t, result.Removed, []proto.WorktreeRef{wanted})
		return ""
	}
	equal(f.t, len(result.Refused)+len(result.Removed), 1)
	equal(f.t, result.Refused[0].Worktree, wanted)
	return result.Refused[0].Reason
}

func TestARecreatedWorktreeIsSetUpAgain(t *testing.T) {
	f, api := withSetup(t, "echo again >> setup.txt", patience)
	id := f.createIn("set up twice", attach(api))
	agent := f.agent()
	f.settleTurn(agent)
	repo := f.get(id).Repos[0]
	equal(t, f.removeWorktree(id, repo.ID, true, false), "")
	before := f.headOf(id)
	_, err := f.m.RestoreWorktree(f.ctx, id, repo.ID)
	check(t, err)
	// A new worktree: the setup ran in it again, its output in a new item.
	equal(t, readBack(t, agent.params.Cwd, "setup.txt"), "again\n")
	events := f.events(id, before, isLabel("item_completed"))
	equal(t, typeName(events[0]), "worktree_restored")
	equal(t, len(setupItems(events)), 2)
}

func TestARecreatedWorktreeShowsItsSetupAsItRunsAndAFailedOneRunsAgain(t *testing.T) {
	// Prints, waits longer than a live record's interval, prints, and fails until the marker exists.
	f, api := withSetup(t, "echo installing; sleep 1; echo done; test -e ok", patience)
	id := f.createIn("set up live", attach(api))
	agent := f.agent()
	// While the agent works, a Retry would hold up the session, Stop included.
	refused(t, f.m.RerunSetup(f.ctx, id, "any"), core.Conflict, "")
	f.settleTurn(agent)
	repo := f.get(id).Repos[0]
	equal(t, f.removeWorktree(id, repo.ID, true, false), "")
	before := f.headOf(id)
	_, err := f.m.RestoreWorktree(f.ctx, id, repo.ID)
	check(t, err)
	// A failed setup is said after its item ends.
	events := f.events(id, before, func(event *proto.Event) bool {
		_, failed := event.Body.(*proto.EventError)
		return failed
	})
	equal(t, slices.ContainsFunc(setupItems(events), func(item proto.Item) bool { return item.Status == proto.ItemStatusFailed }), true)
	// What it printed before it ended reached the item while it ran.
	live := ""
	for _, body := range bodiesOf[*proto.EventItemDelta](events) {
		if output, ok := body.Delta.(*proto.DeltaOutput); ok {
			live += output.Text
		}
	}
	equal(t, strings.HasPrefix(live, "installing\n"), true)

	// Retry, once what it needs is there: it runs again and passes.
	writeFile(t, agent.params.Cwd, "ok", "")
	before = f.headOf(id)
	check(t, f.m.RerunSetup(f.ctx, id, repo.ID))
	ended := setupItems(f.events(id, before, isLabel("item_completed")))
	equal(t, ended[len(ended)-1].Status, proto.ItemStatusCompleted)
	// Without a setup command there is nothing to run again.
	refused(t, f.m.RerunSetup(f.ctx, id, "nope"), core.Missing, "")
}

func TestOneSetupRetryOfASessionAtATime(t *testing.T) {
	var retries retrying
	equal(t, retries.start("s1"), true)
	equal(t, retries.start("s1"), false)
	equal(t, retries.start("s2"), true)
	retries.end("s1")
	equal(t, retries.start("s1"), true)
	equal(t, retries.start("s2"), false)
}
