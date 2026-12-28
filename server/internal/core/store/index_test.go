package store

import (
	"testing"

	"calin/internal/core"
	"calin/internal/proto"
)

func TestReportedTokensAreWhatTheAgentSaidLast(t *testing.T) {
	s := open(t, t.TempDir())
	id := create(s, "p").ID
	same(t, must(s.ReportedTokens(ctx, id, "a")), TokenTotals{})
	add(s, id, "a", &proto.EventUsage{TokensIn: 100, TokensOut: 10, CacheRead: new(uint64(70))})
	add(s, id, "b", &proto.EventUsage{TokensIn: 7})
	add(s, id, "a", &proto.EventUsage{TokensIn: 40, TokensOut: 4, CacheRead: new(uint64(30))})
	same(t, must(s.ReportedTokens(ctx, id, "a")), TokenTotals{Input: 40, Output: 4, CacheRead: new(uint64(30))})
}

func TestACompactionIsOpenFromItsRequestToItsOutcome(t *testing.T) {
	s := open(t, t.TempDir())
	id := create(s, "p").ID
	compaction := func(action proto.CompactionAction) *proto.Event {
		return add(s, id, "a", &proto.EventCompaction{Action: action})
	}
	compaction(proto.CompactionActionSuggested)
	same(t, must(s.OpenCompactions(ctx)), map[string]OpenCompaction{})
	compaction(proto.CompactionActionRequested)
	again := compaction(proto.CompactionActionRequested)
	same(t, must(s.OpenCompactions(ctx)), map[string]OpenCompaction{id: {EventID: again.ID, AgentID: new("a")}})
	compaction(proto.CompactionActionFailed)
	same(t, must(s.OpenCompactions(ctx)), map[string]OpenCompaction{})
}

func TestAllowedToolsAreThoseOfTheWholeSessionByName(t *testing.T) {
	s := open(t, t.TempDir())
	id := create(s, "p").ID
	for i, c := range []struct {
		tool     string
		decision proto.PermissionDecision
	}{
		{"Write", proto.PermissionDecisionAllowSession}, {"Bash", proto.PermissionDecisionAllowSession},
		{"Bash", proto.PermissionDecisionAllowSession}, {"Read", proto.PermissionDecisionAllow},
	} {
		asked := permissionRequested(string(rune('a' + i))).(*proto.EventPermissionRequested)
		asked.Request.ToolName = c.tool
		add(s, id, "", asked)
		add(s, id, "", &proto.EventPermissionResolved{
			RequestID: asked.Request.ID, Decision: c.decision, By: proto.DecisionSourceUser,
		})
	}
	same(t, must(s.AllowedTools(ctx, id)), []string{"Bash", "Write"})
}

func TestPullRequestsAndBranchesAreFoundByRepo(t *testing.T) {
	s := open(t, t.TempDir())
	first, second := create(s, "one").ID, create(s, "two").ID
	pull := func(sessionID string, number uint32, updatedAt int64) proto.PullRequest {
		pull := proto.PullRequest{
			SessionRepoID: sessionID + "-web", Number: number, URL: "https://example.com/1", Title: "Fix",
			State: proto.PullRequestStateOpen, Checks: proto.CheckStateNone, Review: proto.ReviewStateNone,
			UpdatedAt: updatedAt,
		}
		add(s, sessionID, "", &proto.EventPullRequestOpened{PullRequest: pull})
		return pull
	}
	for _, id := range []string{first, second} {
		add(s, id, "", attached(sessionRepo(id, "web", false)))
		add(s, id, "", attached(sessionRepo(id, "api", true)))
	}
	branch := new("calin/topic-abc123")
	older, newer := pull(second, 1, 10), pull(first, 2, 20)
	same(t, must(s.RecordedPullRequests(ctx, "repo-web")),
		[]RecordedPullRequest{{first, newer, branch}, {second, older, branch}})
	same(t, must(s.RecordedPullRequests(ctx, "repo-api")), []RecordedPullRequest{})
	same(t, must(s.SessionsOnBranch(ctx, "repo-web", *branch)), []string{first, second})
	same(t, must(s.SessionsOnBranch(ctx, "repo-api", *branch)), []string{})

	links := must(s.Links(ctx, LinkFilter{RepoID: new("repo-web"), Branch: branch, Number: new(uint32(2))}))
	if len(links) != 1 || links[0].SessionID != first {
		t.Errorf("got %s", wire(links))
	}
}

func TestAWorkflowRunIsWhatItsEventsLeft(t *testing.T) {
	s := open(t, t.TempDir())
	id := create(s, "p").ID
	if run := must(s.WorkflowRun(ctx, id)); run != nil {
		t.Errorf("a run without a workflow: %s", wire(run))
	}
	_, err := s.WorkflowRun(ctx, unknownID)
	wantKind(t, err, core.NotFound)

	again := proto.WorkflowEdge{From: "loop", Port: "again", To: "work"}
	graph := proto.WorkflowGraph{
		Nodes: []proto.WorkflowNodeInfo{
			{ID: "loop", Kind: "loop", Label: "Up to 2 times", Ports: []proto.WorkflowPort{{Name: "again"}}},
			{ID: "work", Kind: "agent", Label: "Work", Ports: []proto.WorkflowPort{{Name: "done"}}},
		},
		Edges: []proto.WorkflowEdge{again, {From: "work", Port: "done", To: "loop"}},
	}
	add(s, id, "", spawned(agent("a", id)))
	add(s, id, "a", reported(0.5, 10, 1))
	add(s, id, "", &proto.EventWorkflowStarted{WorkflowID: "w", Name: "Flow", Graph: graph, BudgetUSD: new(2.5)})
	want := &proto.WorkflowRun{
		WorkflowID: "w", Name: "Flow", Graph: graph, Status: proto.WorkflowStatusRunning, BudgetUSD: new(2.5), CostUSD: 0.5,
		Nodes: []proto.WorkflowNodeRun{
			{ID: "loop", State: proto.NodeRunStateIdle, Iteration: new(uint32(0)), Max: new(uint32(2))},
			{ID: "work", State: proto.NodeRunStateIdle},
		},
		Taken: []proto.WorkflowEdge{},
	}
	same(t, must(s.WorkflowRun(ctx, id)), want)

	for range 3 {
		add(s, id, "", &proto.EventWorkflowNode{NodeID: "loop", Phase: proto.NodePhaseStarted})
	}
	add(s, id, "", &proto.EventWorkflowNode{NodeID: "loop", Phase: proto.NodePhaseFinished, Port: new("again")})
	add(s, id, "", &proto.EventWorkflowNode{NodeID: "work", Phase: proto.NodePhaseStarted})
	want.Nodes = []proto.WorkflowNodeRun{
		{
			ID: "loop", State: proto.NodeRunStateFinished, Runs: 3, LastPort: new("again"),
			Iteration: new(uint32(2)), Max: new(uint32(2)),
		},
		{ID: "work", State: proto.NodeRunStateActive, Runs: 1},
	}
	want.Taken = []proto.WorkflowEdge{again}
	same(t, must(s.WorkflowRun(ctx, id)), want)

	add(s, id, "", &proto.EventWorkflowFinished{Status: proto.WorkflowStatusFailed, Reason: new("budget")})
	want.Status, want.Reason = proto.WorkflowStatusFailed, new("budget")
	want.Nodes[1].State = proto.NodeRunStateFinished
	same(t, must(s.WorkflowRun(ctx, id)), want)
}
