package store

import (
	"calin/internal/core"
	"calin/internal/proto"
)

func treeUsage(db *database, sessionID string) (used proto.SessionUsage, err error) {
	_, err = db.queryOne(`SELECT COALESCE(SUM(a.cost_usd), 0.0), COALESCE(SUM(a.tokens_in + a.tokens_out), 0) 
         FROM agents a JOIN sessions s ON s.id = a.session_id 
         WHERE s.root_session_id = (SELECT root_session_id FROM sessions WHERE id = ?1)`,
		func(r *row) { used = proto.SessionUsage{CostUSD: r.double(0), Tokens: r.unsigned(1)} }, text(sessionID))
	return used, err
}

func readWorkflowRun(db *database, sessionID string) (*proto.WorkflowRun, error) {
	at, err := indexedUpTo(db, sessionID)
	if err != nil {
		return nil, err
	}
	if at == nil {
		return nil, core.SessionNotFound(sessionID)
	}
	session := text(sessionID)
	var run proto.WorkflowRun
	var graph string
	found, err := db.queryOne(`SELECT workflow_id, name, graph, budget_usd, status, reason FROM workflow_runs 
         WHERE session_id = ?1`, func(r *row) {
		run.WorkflowID, run.Name, graph = r.text(0), r.text(1), r.text(2)
		run.BudgetUSD, run.Status, run.Reason = r.optionalDouble(3), proto.WorkflowStatus(r.text(4)), r.optionalText(5)
	}, session)
	if err != nil || !found {
		return nil, err
	}
	if run.Graph, err = proto.Unmarshal[proto.WorkflowGraph]([]byte(graph)); err != nil {
		return nil, core.EncodingFailure(err)
	}
	run.Nodes, err = queryAll(db, `SELECT node_id, state, runs, last_port, outcome, is_loop, max FROM workflow_nodes 
         WHERE session_id = ?1 ORDER BY position`, nodeRunFromRow, session)
	if err != nil {
		return nil, err
	}
	run.Taken, err = queryAll(db, "SELECT from_node, port, to_node FROM workflow_edges WHERE session_id = ?1 ORDER BY seq",
		func(r *row) proto.WorkflowEdge {
			return proto.WorkflowEdge{From: r.text(0), Port: r.text(1), To: r.text(2)}
		}, session)
	if err != nil {
		return nil, err
	}
	used, err := treeUsage(db, sessionID)
	run.CostUSD = used.CostUSD
	return &run, err
}

func nodeRunFromRow(r *row) proto.WorkflowNodeRun {
	node := proto.WorkflowNodeRun{
		ID: r.text(0), State: proto.NodeRunState(r.text(1)), Runs: r.number(2),
		LastPort: r.optionalText(3), Outcome: r.optionalText(4), Max: r.optionalNumber(6),
	}
	// A loop counts its entries up to its limit (workflows spec, section 3).
	if r.boolean(5) {
		entered := node.Runs
		if node.Max != nil {
			entered = min(entered, *node.Max)
		}
		node.Iteration = &entered
	}
	return node
}
