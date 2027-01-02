package manager

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"calin/internal/agents"
	"calin/internal/core"
	"calin/internal/core/store"
	"calin/internal/git"
	"calin/internal/process"
	"calin/internal/proto"
	"calin/internal/testkit"
)

func TestMain(m *testing.M) { testkit.Main(m) }

const (
	patience = 20 * time.Second
	// livePuppet is the puppet runner whose agents take input during a turn, as Claude Code does.
	livePuppet = "live"
	unknownID  = "01ARZ3NDEKTSV4RRFFQ69G5FAV"
)

// bare is a runner that can say nothing of itself: neither its models nor its plan's limits.
type bare struct{ agents.MockRunner }

func (bare) Model() *string { return nil }

func (bare) Discover(context.Context) agents.Discovery { return agents.Discovery{} }

func (bare) LimitsNow(context.Context) (agents.Limits, error) {
	return nil, errors.New("this runner cannot report its limits")
}

// puppet is a runner the test plays by hand: every start hands over the agent's end.
type puppet struct {
	bare
	id      string
	midTurn bool
	starts  chan *puppetAgent
}

func (p puppet) ID() string              { return p.id }
func (p puppet) TakesInputMidTurn() bool { return p.midTurn }

func (p puppet) Start(ctx context.Context, params agents.StartParams) (*agents.Handle, error) {
	agent := &puppetAgent{params: params, over: make(chan struct{})}
	started := make(chan struct{})
	agent.handle = agents.NewHandle(ctx, func(ctx context.Context, io *agents.AgentIO) {
		agent.io = io
		close(started)
		select {
		case <-ctx.Done():
		case <-agent.over:
		}
		if agent.deaf.Load() {
			<-agent.over
		}
		agent.gone.Store(true)
	})
	<-started
	p.starts <- agent
	return agent.handle, nil
}

// puppetAgent is an agent's end of its handle.
type puppetAgent struct {
	params agents.StartParams
	io     *agents.AgentIO
	handle *agents.Handle
	over   chan struct{}
	deaf   atomic.Bool
	// gone is true once the agent takes no more input and says nothing more.
	gone atomic.Bool
}

// vanish ends the agent without a word.
func (a *puppetAgent) vanish() { close(a.over) }

// deafen makes the agent take no more input, while its output stays open until it vanishes.
func (a *puppetAgent) deafen() {
	a.deaf.Store(true)
	go a.handle.Close()
	for a.handle.Send(agents.Interrupt{}) == nil {
		time.Sleep(time.Millisecond)
	}
}

func (a *puppetAgent) emit(t *testing.T, outputs ...agents.Output) {
	t.Helper()
	for _, output := range outputs {
		for !a.io.Emit(output) {
			if !a.deaf.Load() {
				t.Fatalf("the agent is over: it cannot say %#v", output)
			}
		}
	}
}

func (a *puppetAgent) event(t *testing.T, bodies ...proto.EventBody) {
	t.Helper()
	for _, body := range bodies {
		a.emit(t, agents.Event{Body: body})
	}
}

func (a *puppetAgent) input(t *testing.T) agents.Input {
	t.Helper()
	select {
	case <-a.io.Ready():
		return a.io.Receive()
	case <-time.After(patience):
		t.Fatal("the agent was told nothing")
		return nil
	}
}

func (a *puppetAgent) wantInput(t *testing.T, want agents.Input) {
	t.Helper()
	if got := a.input(t); !reflect.DeepEqual(got, want) {
		t.Fatalf("the agent was told %#v, not %#v", got, want)
	}
}

// wantNoInput looks at what the agent was told so far; it does not wait.
func (a *puppetAgent) wantNoInput(t *testing.T) {
	t.Helper()
	select {
	case <-a.io.Ready():
		t.Fatalf("the agent was told %#v", a.io.Receive())
	default:
	}
}

func (a *puppetAgent) obeyStop(t *testing.T) {
	t.Helper()
	a.wantInput(t, agents.Stop{})
	a.emit(t, agents.Exited{})
}

func (a *puppetAgent) artifactsDir(t *testing.T) string {
	t.Helper()
	dir, named := strings.CutPrefix(a.params.Env[0], "CALIN_ARTIFACTS_DIR=")
	if !named {
		t.Fatalf("no artifacts folder in %q", a.params.Env)
	}
	return dir
}

// broken is a runner whose agents never start.
type broken struct{ bare }

func (broken) ID() string { return "broken" }

func (broken) Start(context.Context, agents.StartParams) (*agents.Handle, error) {
	return nil, errors.New("the agent could not be started: no such binary")
}

type fixture struct {
	t      *testing.T
	ctx    context.Context
	dir    string
	m      *Manager
	starts chan *puppetAgent
	closed bool
}

// inParallel are the tests that said they run beside others, which a test may say once.
var inParallel sync.Map

type options struct {
	dryRun bool
	// puppetID is `puppet` unless the puppet is to be taken for another runner by name.
	puppetID string
	// noPuppets leaves the mock alone.
	noPuppets bool
	mockDelay time.Duration
	config    func(*Config)
	runners   []agents.Runner
}

func newFixture(t *testing.T) *fixture { return start(t, t.TempDir(), options{}) }

// start runs a manager on dir. The GitHub CLI is one that does not exist: no test may run the one
// this machine has, and no pull of the home repo runs on its own.
func start(t *testing.T, dir string, with options) *fixture {
	t.Helper()
	if _, known := inParallel.LoadOrStore(t, true); !known {
		t.Parallel()
	}
	s, err := store.Open(core.NewHome(dir))
	check(t, err)
	registry := agents.NewRegistry(t.Context(), agents.RegistryConfig{DryRun: with.dryRun, Mock: agents.MockRunner{Delay: &with.mockDelay}})
	starts := make(chan *puppetAgent, 100)
	if !with.noPuppets {
		id := with.puppetID
		if id == "" {
			id = "puppet"
		}
		registry.Register(puppet{id: livePuppet, midTurn: true, starts: starts})
		registry.Register(puppet{id: id, starts: starts})
		registry.Register(broken{})
	}
	for _, runner := range with.runners {
		registry.Register(runner)
	}
	config := testConfig()
	if with.config != nil {
		with.config(&config)
	}
	m, err := Start(context.Background(), s, registry, config)
	check(t, err)
	f := &fixture{t: t, ctx: context.Background(), dir: dir, m: m, starts: starts}
	t.Cleanup(f.shutdown)
	return f
}

func testConfig() Config {
	config := DefaultConfig()
	config.GHBin = "/nonexistent/calin/gh"
	config.HomePullPoll = 0
	return config
}

// shutdown ends the server as a clean exit does.
func (f *fixture) shutdown() {
	if f.closed {
		return
	}
	f.closed = true
	f.m.Shutdown()
	check(f.t, f.m.store.Close())
}

// restart is the next process on the same data directory.
func (f *fixture) restart(with options) *fixture {
	f.t.Helper()
	f.shutdown()
	return start(f.t, f.dir, with)
}

// agent is the next one the puppet runner is asked to start.
func (f *fixture) agent() *puppetAgent {
	f.t.Helper()
	select {
	case agent := <-f.starts:
		return agent
	case <-time.After(patience):
		f.t.Fatal("no agent was started")
		return nil
	}
}

func (f *fixture) wantNoStart() {
	f.t.Helper()
	select {
	case agent := <-f.starts:
		f.t.Fatalf("an agent was started on %q", agent.params.Prompt)
	default:
	}
}

func (f *fixture) create(request proto.CreateSessionRequest) *proto.SessionDetail {
	f.t.Helper()
	detail, err := f.m.CreateSession(f.ctx, request)
	check(f.t, err)
	return detail
}

// session is the id of a new session on that runner.
func (f *fixture) session(prompt, runner string) string {
	f.t.Helper()
	return f.create(request(prompt, runner)).Session.ID
}

// puppet is a new session on the puppet runner, with its agent.
func (f *fixture) puppet(prompt string) (string, *puppetAgent) {
	f.t.Helper()
	id := f.session(prompt, "puppet")
	return id, f.agent()
}

func (f *fixture) get(id string) *proto.SessionDetail {
	f.t.Helper()
	detail, err := f.m.Get(f.ctx, id)
	check(f.t, err)
	return detail
}

func (f *fixture) send(id, text string) {
	f.t.Helper()
	check(f.t, f.message(id, text))
}

func (f *fixture) message(id, text string) error {
	_, err := f.m.SendMessage(f.ctx, id, text, nil, nil)
	return err
}

// events are the session's after a sequence number, up to the first that last accepts.
func (f *fixture) events(id string, after uint64, last func(*proto.Event) bool) []*proto.Event {
	f.t.Helper()
	ctx, cancel := context.WithTimeout(f.ctx, patience)
	defer cancel()
	subscription, err := f.m.store.Subscribe(ctx, id, after)
	check(f.t, err)
	defer subscription.Live.Close()
	var events []*proto.Event
	for _, event := range subscription.Backlog {
		events = append(events, event)
		if last(event) {
			return events
		}
	}
	for {
		event, err := subscription.Live.Next(ctx)
		if err != nil {
			f.t.Fatalf("no such event: %v, after\n%s", err, strings.Join(labels(events), "\n"))
		}
		events = append(events, event)
		if last(event) {
			return events
		}
	}
}

// until is events up to a status of the session.
func (f *fixture) until(id string, after uint64, status proto.SessionStatus) []*proto.Event {
	f.t.Helper()
	return f.events(id, after, isStatus(status))
}

// log is every event of the session so far.
func (f *fixture) log(id string) []*proto.Event {
	f.t.Helper()
	events, err := f.m.backlog(f.ctx, id)
	check(f.t, err)
	return events
}

// register makes a clone parent/name with one commit, registered under its folder name.
func (f *fixture) register(parent, name string) proto.Repo {
	f.t.Helper()
	repo, err := f.m.RegisterRepo(f.ctx, proto.RegisterRepoRequest{Path: gitRepo(f.t, parent, name)})
	check(f.t, err)
	return repo
}

// async runs a command that waits on what the test does next.
func async(run func() error) <-chan error {
	done := make(chan error, 1)
	go func() { done <- run() }()
	return done
}

func finish(t *testing.T, done <-chan error) error {
	t.Helper()
	select {
	case err := <-done:
		return err
	case <-time.After(patience):
		t.Fatal("the command did not end")
		return nil
	}
}

// eventually waits for something nothing announces.
func eventually(t *testing.T, what string, holds func() bool) {
	t.Helper()
	deadline := time.Now().Add(patience)
	for !holds() {
		if time.Now().After(deadline) {
			t.Fatalf("still not so: %s", what)
		}
		time.Sleep(time.Millisecond)
	}
}

// request never waits for the user: the mock asks nothing in `autonomous` mode, and the puppet only
// asks when a test makes it. No runner is the server's default one.
func request(prompt, runner string) proto.CreateSessionRequest {
	return requestIn(proto.PermissionModeAutonomous, prompt, runner)
}

func requestIn(mode proto.PermissionMode, prompt, runner string) proto.CreateSessionRequest {
	wanted := proto.CreateSessionRequest{Prompt: prompt, PermissionMode: &mode}
	if runner != "" {
		wanted.Runner = &runner
	}
	return wanted
}

func attach(repo proto.Repo) proto.AttachRepoRequest { return proto.AttachRepoRequest{RepoID: repo.ID} }

func attachIn(repo proto.Repo, mode proto.RepoMode) proto.AttachRepoRequest {
	return proto.AttachRepoRequest{RepoID: repo.ID, Mode: &mode}
}

// worktreeIn is where a session's worktree of repo is made: in the repo's own `.worktrees/`
// (workspace spec, section 2), canonical as stored.
func worktreeIn(t *testing.T, repo proto.Repo, title, sessionID string) string {
	t.Helper()
	path, err := git.SessionWorktreePath(repo.Path, git.SessionFolderName(title, sessionID))
	check(t, err)
	if canonical, err := filepath.EvalSymlinks(path); err == nil {
		return canonical
	}
	return path
}

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// refused checks a refusal: its kind, and its words unless they are empty.
func refused(t *testing.T, err error, kind core.ErrorKind, words string) {
	t.Helper()
	if !core.IsKind(err, kind) || words != "" && err.Error() != words {
		t.Fatalf("got %v, not a refusal of kind %d: %s", err, kind, words)
	}
}

func equal(t *testing.T, got, want any) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got  %s\nwant %s", shown(got), shown(want))
	}
}

func shown(value any) string {
	if written, err := json.Marshal(value, json.Deterministic(true)); err == nil {
		return string(written)
	}
	return fmt.Sprintf("%#v", value)
}

func runGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(process.Environ("GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE"),
		"LC_ALL=C", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %q failed in %s: %s", args, dir, out)
	}
	return strings.TrimSpace(string(out))
}

func writeFile(t *testing.T, dir, name, content string) {
	t.Helper()
	path := filepath.Join(dir, name)
	check(t, os.MkdirAll(filepath.Dir(path), 0o755))
	check(t, os.WriteFile(path, []byte(content), 0o644))
}

// gitRepo is a repo parent/name on `main` with one commit. The code under test commits here with
// its own git, which reads no test environment: the identity lives in the repo.
func gitRepo(t *testing.T, parent, name string) string {
	t.Helper()
	path := filepath.Join(parent, name)
	check(t, os.MkdirAll(path, 0o755))
	runGit(t, path, "init", "-q", "-b", "main")
	runGit(t, path, "config", "user.name", "Calin Test")
	runGit(t, path, "config", "user.email", "test@calin.invalid")
	runGit(t, path, "config", "maintenance.auto", "false")
	writeFile(t, path, "README.md", "# readme\n")
	runGit(t, path, "add", "-A")
	runGit(t, path, "commit", "-q", "-m", "initial")
	canonical, err := filepath.EvalSymlinks(path)
	check(t, err)
	return canonical
}

func isStatus(status proto.SessionStatus) func(*proto.Event) bool {
	return func(event *proto.Event) bool {
		body, ok := event.Body.(*proto.EventSessionStatus)
		return ok && body.Status == status
	}
}

// isLabel accepts the event label writes that way.
func isLabel(wanted string) func(*proto.Event) bool {
	return func(event *proto.Event) bool { return label(event) == wanted }
}

func joinedWords(name string) string { return strings.ReplaceAll(name, "_", "") }

// label is an event as a sequence of them is compared: its type, and what tells it from another of
// that type.
func label(event *proto.Event) string {
	switch body := event.Body.(type) {
	case *proto.EventSessionStatus:
		return "session_status:" + string(body.Status)
	case *proto.EventAgentStatus:
		return "agent_status:" + string(body.Status)
	case *proto.EventUserMessage:
		return "user_message:" + body.Text
	case *proto.EventInputQueued:
		if body.Written != nil && *body.Written {
			return "input_queued:" + joinedWords(string(body.Until)) + ":written"
		}
		return "input_queued:" + joinedWords(string(body.Until))
	case *proto.EventCompaction:
		return "compaction:" + string(body.Action)
	case *proto.EventSessionArchived:
		return fmt.Sprintf("session_archived:%t", body.Archived)
	case *proto.EventSessionPinned:
		return fmt.Sprintf("session_pinned:%t", body.Pinned)
	case *proto.EventModelChanged:
		return "model_changed:" + orEmpty(body.Model)
	case *proto.EventEffortChanged:
		if body.Effort == nil {
			return "effort_changed:"
		}
		return "effort_changed:" + string(*body.Effort)
	case *proto.EventAutoResumeChanged:
		return fmt.Sprintf("auto_resume_changed:%t", body.Enabled)
	case *proto.EventAdvisorChanged:
		return fmt.Sprintf("advisor_changed:%t", body.Enabled)
	case *proto.EventAutoResumeArmed:
		return fmt.Sprintf("auto_resume_armed:%d", body.At)
	case *proto.EventStepsSet:
		return fmt.Sprintf("steps_set:%d", len(body.Steps))
	case *proto.EventTodoChanged:
		return "todo_changed:" + body.Todo.ID
	case *proto.EventSessionRenamed:
		return "session_renamed:" + body.Title
	case *proto.EventAttachmentsDeleted:
		return "attachments_deleted:" + strings.Join(body.AttachmentIDs, ",")
	case *proto.EventBranchDeleted:
		return "branch_deleted:" + body.Branch
	case *proto.EventError:
		return "error:" + body.Message
	case *proto.EventRepoAttached:
		return "repo_attached:" + body.Repo.Name
	case *proto.EventPermissionRequested:
		return "permission_requested:" + body.Request.ToolName
	case *proto.EventPermissionResolved:
		return "permission_resolved:" + joinedWords(string(body.Decision)) + ":" + string(body.By)
	case *proto.EventFileChanged:
		return "file_changed:" + string(body.Op)
	case *proto.EventMessageSent:
		return "message_sent:" + string(body.Message.Kind)
	case *proto.EventMessageReceived:
		return "message_received:" + string(body.Message.Kind)
	case *proto.EventQuestionAsked:
		return "question_asked:" + body.Question.Text
	case *proto.EventQuestionAnswered:
		return "question_answered:" + body.Answer + ":" + string(body.By)
	case *proto.EventWorkflowNode:
		return "workflow_node:" + body.NodeID + ":" + string(body.Phase)
	case *proto.EventWorkflowFinished:
		return "workflow_finished:" + string(body.Status)
	case *proto.EventAgentSession, *proto.EventAgentSpawned, *proto.EventBuildFoldersFreed,
		*proto.EventContextUsage, *proto.EventIdleReturn, *proto.EventIgnored,
		*proto.EventInputHanded, *proto.EventInputWithdrawn, *proto.EventItemCompleted,
		*proto.EventItemDelta, *proto.EventItemStarted, *proto.EventLimits, *proto.EventPlanUpdated,
		*proto.EventRepoCommandsProposed, *proto.EventToolOutputMeasured, *proto.EventUsage,
		*proto.EventWorkLinked, *proto.EventWorkUnlinked, *proto.EventWorkflowStarted,
		*proto.EventWorktreeRemoved, *proto.EventWorktreeRestored:
	}
	return typeName(event)
}

// typeName is the event's type on the wire.
func typeName(event *proto.Event) string {
	var tagged struct {
		Type string `json:"type"`
	}
	written, err := json.Marshal(event.Body)
	if err == nil {
		err = json.Unmarshal(written, &tagged)
	}
	if err != nil || tagged.Type == "" {
		return fmt.Sprintf("%T", event.Body)
	}
	return tagged.Type
}

func labels(events []*proto.Event) []string {
	all := make([]string, len(events))
	for i, event := range events {
		all[i] = label(event)
	}
	return all
}

func wantLabels(t *testing.T, events []*proto.Event, want ...string) {
	t.Helper()
	if got := labels(events); !slices.Equal(got, want) {
		t.Fatalf("got\n\t%s\nwant\n\t%s", strings.Join(got, "\n\t"), strings.Join(want, "\n\t"))
	}
}

// bodiesOf are the bodies of one type, in order.
func bodiesOf[T proto.EventBody](events []*proto.Event) []T {
	var found []T
	for _, event := range events {
		if body, ok := event.Body.(T); ok {
			found = append(found, body)
		}
	}
	return found
}

func textItem(id string) proto.Item {
	return proto.Item{ID: id, Status: proto.ItemStatusRunning, Content: &proto.ContentText{}}
}

func toolItem(id string, kind proto.ToolKind, status proto.ItemStatus, locations ...string) proto.Item {
	return proto.Item{ID: id, Status: status, Content: &proto.ContentTool{
		Name: "Tool", ToolKind: kind, Title: id, Input: []byte("{}"), Locations: append([]string{}, locations...),
	}}
}

// startItem says that a text item with that id started.
func startItem(id string) agents.Event {
	return agents.Event{Body: &proto.EventItemStarted{Item: textItem(id)}}
}

// askFor is a permission request for a shell command, about an item unless itemID is empty.
func askFor(id, itemID string) agents.PermissionAsk {
	wanted := proto.PermissionRequest{
		ID: id, ToolName: "Bash", ToolKind: proto.ToolKindExecute, Title: "cargo test",
		Input: []byte(`{"command":"cargo test"}`),
	}
	if itemID != "" {
		wanted.ItemID = &itemID
	}
	return agents.PermissionAsk{Request: wanted, Access: agents.ToolAccess{Kind: agents.Other}}
}

// waitingRequest is the open request the session waits on, with the event that recorded it, and
// everything up to there.
func (f *fixture) waitingRequest(id string, after uint64) ([]*proto.Event, *proto.Event, proto.PermissionRequest) {
	f.t.Helper()
	events := f.until(id, after, proto.SessionStatusWaiting)
	equal(f.t, events[len(events)-1].Body, proto.EventBody(&proto.EventSessionStatus{
		Status: proto.SessionStatusWaiting, Reason: new("permission"),
	}))
	asked := events[len(events)-2]
	body, ok := asked.Body.(*proto.EventPermissionRequested)
	if !ok {
		f.t.Fatalf("waiting must follow a request, not %s", label(asked))
	}
	// A request that waits for the user says so: only then does a client draw a question.
	equal(f.t, body.Request.AsksUser, new(true))
	return events, asked, body.Request
}

func leadIn(t *testing.T, events []*proto.Event) string {
	t.Helper()
	spawned := bodiesOf[*proto.EventAgentSpawned](events)
	if len(spawned) == 0 {
		t.Fatal("no agent was spawned")
	}
	return spawned[0].Agent.ID
}

// reindexed is a store whose index is rebuilt from a copy of the logs under home.
func reindexed(t *testing.T, home string) *store.Store {
	t.Helper()
	copied := t.TempDir()
	logs, err := filepath.Glob(filepath.Join(home, "sessions", "*", "*"))
	check(t, err)
	for _, from := range logs {
		if name := filepath.Base(from); name != "session.json" && name != "events.ndjson" {
			continue
		}
		data, err := os.ReadFile(from)
		check(t, err)
		rel, err := filepath.Rel(home, from)
		check(t, err)
		writeFile(t, copied, rel, string(data))
	}
	rebuilt, err := store.Open(core.NewHome(copied))
	check(t, err)
	t.Cleanup(func() { check(t, rebuilt.Close()) })
	return rebuilt
}
