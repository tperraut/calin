package manager

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"calin/internal/agents"
	"calin/internal/core"
	"calin/internal/proto"
)

const toolsURL = "http://127.0.0.1:4680/api/v1/mcp"

// played is one session on the puppet runner: who its agent is, and the agent's end.
type played struct {
	*puppetAgent
	f   *fixture
	id  string
	ref core.AgentRef
}

// tree is a root session ("start") with `api` attached for writing, its agent started and its first
// turn still running; children are dispatched from it.
type tree struct {
	*fixture
	clones string
	root   *played
}

func newTree(t *testing.T) *tree { return newTreeIn(t, proto.PermissionModeAutonomous) }

func newTreeIn(t *testing.T, mode proto.PermissionMode) *tree {
	t.Helper()
	return newFixture(t).tree(mode)
}

func (f *fixture) tree(mode proto.PermissionMode) *tree {
	f.t.Helper()
	f.m.SetToolEndpoint(toolsURL)
	clones := f.t.TempDir()
	wanted := requestIn(mode, "start", "puppet")
	wanted.Repos = []proto.AttachRepoRequest{attach(f.register(clones, "api"))}
	f.create(wanted)
	return &tree{fixture: f, clones: clones, root: f.play()}
}

// play takes the agent the puppet runner was just asked to start, once its start is on record.
func (f *fixture) play() *played {
	f.t.Helper()
	agent := f.agent()
	ref := core.AgentRef{SessionID: agent.params.SessionID, AgentID: agent.params.AgentID}
	f.stepOver(ref.SessionID)
	return &played{agent, f, ref.SessionID, ref}
}

// restartTree is the next process on the same data directory, with its tools served again.
func (f *fixture) restartTree(with options) *fixture {
	f.t.Helper()
	next := f.restart(with)
	next.m.SetToolEndpoint(toolsURL)
	return next
}

// dispatchWith dispatches a child of the root and takes its agent.
func (f *tree) dispatchWith(title, brief string, repos []string) (*Dispatched, *played) {
	f.t.Helper()
	dispatched, err := f.m.AgentDispatch(f.ctx, f.root.ref, title, brief, repos, ChildSpec{})
	check(f.t, err)
	child := f.play()
	equal(f.t, child.id, dispatched.Session.ID)
	return dispatched, child
}

// dispatch dispatches a child of the root with every `write` repo and takes its agent, whose first
// turn is still running.
func (f *tree) dispatch(title string) *played {
	f.t.Helper()
	_, child := f.dispatchWith(title, "Do the thing.", nil)
	return child
}

// dispatchIn dispatches a child of parent's session in that role and takes its agent, whose first
// turn is still running.
func (f *fixture) dispatchIn(parent core.AgentRef, title, role string) *played {
	f.t.Helper()
	dispatched, err := f.m.AgentDispatch(f.ctx, parent, title, "Do the thing.", nil, ChildSpec{Role: &role})
	check(f.t, err)
	child := f.play()
	equal(f.t, child.id, dispatched.Session.ID)
	return child
}

func (f *fixture) head(id string) uint64 {
	f.t.Helper()
	return f.get(id).Session.HeadSeq
}

func (f *fixture) wantStatus(id string, want proto.SessionStatus) {
	f.t.Helper()
	equal(f.t, f.get(id).Session.Status, want)
}

// untilLabel is the session's events after a sequence number, up to the first label writes that way.
func (f *fixture) untilLabel(id string, after uint64, wanted string) []*proto.Event {
	f.t.Helper()
	return f.events(id, after, isLabel(wanted))
}

// stepOver waits for the end of what the session's driver is doing: all that follows from it is on
// record, and with the agent.
func (f *fixture) stepOver(id string) {
	f.t.Helper()
	check(f.t, f.m.tell(f.ctx, id, func(*driver) error { return nil }))
}

// endTurn ends the agent's turn.
func (p *played) endTurn() {
	p.f.t.Helper()
	after := p.f.head(p.id)
	p.emit(p.f.t, agents.TurnEnded{})
	p.f.untilLabel(p.id, after, "agent_status:idle")
	p.f.stepOver(p.id)
}

// endLastTurn ends a turn that nothing follows: the session comes to rest.
func (p *played) endLastTurn() {
	p.f.t.Helper()
	after := p.f.head(p.id)
	p.emit(p.f.t, agents.TurnEnded{})
	p.f.until(p.id, after, proto.SessionStatusReview)
	p.f.stepOver(p.id)
}

// message is what the agent is handed next.
func (p *played) message() string {
	p.f.t.Helper()
	given := p.input(p.f.t)
	text, ok := given.(agents.UserMessage)
	if !ok {
		p.f.t.Fatalf("expected a message for the agent, got %#v", given)
	}
	p.f.stepOver(p.id)
	return string(text)
}

// say makes the agent say text, as one finished item.
func (p *played) say(id, text string) {
	p.f.t.Helper()
	p.event(p.f.t, &proto.EventItemStarted{Item: textItem(id)}, &proto.EventItemCompleted{Item: saidItem(id, text)})
}

func saidItem(id, text string) proto.Item {
	return proto.Item{ID: id, Status: proto.ItemStatusCompleted, Content: &proto.ContentText{Text: text}}
}

// stopObeyed stops a session whose tree's agents obey in that order.
func (f *fixture) stopObeyed(id string, inOrder ...*played) {
	f.t.Helper()
	stopping := async(func() error { return f.m.Stop(f.ctx, id) })
	for _, agent := range inOrder {
		agent.obeyStop(f.t)
	}
	check(f.t, finish(f.t, stopping))
}

// post is a message between agents, with the event that recorded it.
type post struct {
	event   *proto.Event
	message proto.AgentMessage
}

func sentIn(events []*proto.Event) []post {
	var found []post
	for _, event := range events {
		if body, ok := event.Body.(*proto.EventMessageSent); ok {
			found = append(found, post{event, body.Message})
		}
	}
	return found
}

func receivedIn(events []*proto.Event) []post {
	var found []post
	for _, event := range events {
		if body, ok := event.Body.(*proto.EventMessageReceived); ok {
			found = append(found, post{event, body.Message})
		}
	}
	return found
}

func (f *fixture) repoNamed(id, name string) proto.SessionRepo {
	f.t.Helper()
	repos := f.get(id).Repos
	at := slices.IndexFunc(repos, func(repo proto.SessionRepo) bool { return repo.Name == name })
	if at < 0 {
		f.t.Fatalf("%s has no repo %s", id, name)
	}
	return repos[at]
}

// commitFile commits a new file of the checkout and gives the commit.
func commitFile(t *testing.T, dir, file, message string) string {
	t.Helper()
	writeFile(t, dir, file, "content\n")
	runGit(t, dir, "add", "-A")
	runGit(t, dir, "commit", "-q", "-m", message)
	return runGit(t, dir, "rev-parse", "HEAD")
}

// refusedSaying checks a refusal: its kind, and that it says each part.
func refusedSaying(t *testing.T, err error, kind core.ErrorKind, parts ...string) {
	t.Helper()
	refused(t, err, kind, "")
	contains(t, err.Error(), parts...)
}

func contains(t *testing.T, text string, parts ...string) {
	t.Helper()
	for _, part := range parts {
		if !strings.Contains(text, part) {
			t.Fatalf("%q is missing from:\n%s", part, text)
		}
	}
}

func containsNone(t *testing.T, text string, parts ...string) {
	t.Helper()
	for _, part := range parts {
		if strings.Contains(text, part) {
			t.Fatalf("%q must not be in:\n%s", part, text)
		}
	}
}

func startsWith(t *testing.T, text, start string) {
	t.Helper()
	if !strings.HasPrefix(text, start) {
		t.Fatalf("got\n%s\nwhich does not start with\n%s", text, start)
	}
}

func endsWith(t *testing.T, text, end string) {
	t.Helper()
	if !strings.HasSuffix(text, end) {
		t.Fatalf("got\n%s\nwhich does not end with\n%s", text, end)
	}
}

func inDir(dir, name string) string { return filepath.Join(dir, filepath.FromSlash(name)) }

func wantNoneRunning(t *testing.T, detail *proto.SessionDetail) {
	t.Helper()
	for _, agent := range detail.Agents {
		if agent.Status == proto.AgentStatusRunning {
			t.Fatalf("still running: %s", shown(agent))
		}
	}
}

func (f *fixture) graph(id string) *proto.Graph {
	f.t.Helper()
	graph, err := f.m.Graph(f.ctx, id, nil)
	check(f.t, err)
	return graph
}

func (f *fixture) timeline(id string) *proto.Timeline {
	f.t.Helper()
	timeline, err := f.m.Timeline(f.ctx, id)
	check(f.t, err)
	return timeline
}

func nodeByID(t *testing.T, graph *proto.Graph, id string) proto.GraphNode {
	t.Helper()
	at := slices.IndexFunc(graph.Nodes, func(node proto.GraphNode) bool { return node.ID == id })
	if at < 0 {
		t.Fatalf("no node %s in %s", id, shown(graph.Nodes))
	}
	return graph.Nodes[at]
}

// edgeCount is how many events the edge of that id stands for; 0 when there is none.
func edgeCount(graph *proto.Graph, id string) uint32 {
	at := slices.IndexFunc(graph.Edges, func(edge proto.GraphEdge) bool { return edge.ID == id })
	if at < 0 {
		return 0
	}
	return graph.Edges[at].Count
}

// lanesOf are the agents of the timeline's lanes.
func lanesOf(timeline *proto.Timeline) []string {
	var lanes []string
	for _, lane := range timeline.Lanes {
		lanes = append(lanes, lane.Agent.ID)
	}
	return lanes
}

func arrowsOf(timeline *proto.Timeline) []proto.EdgeKind {
	var kinds []proto.EdgeKind
	for _, arrow := range timeline.Arrows {
		kinds = append(kinds, arrow.Kind)
	}
	return kinds
}
