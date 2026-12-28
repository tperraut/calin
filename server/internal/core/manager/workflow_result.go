package manager

import (
	"fmt"
	"strings"
	"unicode"

	"calin/internal/core"
	"calin/internal/workflow"
)

// nodeDone is a node's result and the one line its `finished` event says about it.
type nodeDone struct {
	result  workflow.NodeResult
	outcome *string
}

func nodeLeft(node, port, outcome string) *nodeDone {
	return &nodeDone{workflow.NewResult(node, port), filled(outcome)}
}

func (n *nodeDone) with(output, value string) *nodeDone {
	n.result = n.result.With(output, value)
	return n
}

func filled(line string) *string {
	if line == "" {
		return nil
	}
	return &line
}

// agentResult is the result of an `agent` node from the text its agent ended on: `done`, or the
// port of the verdict the text ends with (workflows spec, section 3).
func agentResult(node string, verdicts []string, summary string) *nodeDone {
	if len(verdicts) == 0 {
		return nodeLeft(node, "done", core.Excerpt(summary)).with("summary", summary)
	}
	verdict := workflow.ExtractVerdict(summary, verdicts)
	line := verdict.Word
	if line == "" {
		line = "no verdict in the answer"
	}
	return nodeLeft(node, verdict.Port(), line).with("summary", summary).with("verdict", verdict.Word)
}

// childReport is what a child session said when it ended.
type childReport struct {
	body  string
	ended childEnd
}

// childWait is a child session a node waits for.
type childWait struct {
	sessionID string
	// label is the branch of a `parallel` node it runs; the node's id for a fresh agent.
	label  string
	report *childReport
}

// keep takes the report of a child the node waits for. It is true once every child has reported:
// the node is over. A later report of a child nobody waits for any more changes nothing.
func (w *childrenWait) keep(sessionID string, report childReport) bool {
	kept, all := false, true
	for i := range w.children {
		child := &w.children[i]
		if !kept && child.sessionID == sessionID && child.report == nil {
			child.report, kept = &report, true
		}
		all = all && child.report != nil
	}
	return kept && all
}

// result is that of the node once every child has reported. A child that failed makes it leave
// through `failed`, with what its report says first.
func (w *childrenWait) result() *nodeDone {
	var failed []string
	for _, child := range w.children {
		if child.report.ended == childFailed {
			failed = append(failed, child.label+": "+core.Excerpt(child.report.body))
		}
	}
	if w.parallel {
		return w.joined(failed)
	}
	summary := w.children[0].report.body
	if len(failed) == 0 {
		return agentResult(w.node, w.verdicts, summary)
	}
	return nodeLeft(w.node, "failed", core.Excerpt(summary)).with("summary", summary)
}

// joined is the result of a `parallel` node: every branch's report under its label.
func (w *childrenWait) joined(failed []string) *nodeDone {
	sections := make([]string, len(w.children))
	for i, child := range w.children {
		sections[i] = "## " + child.label + "\n\n" + strings.TrimRightFunc(child.report.body, unicode.IsSpace)
	}
	done := nodeLeft(w.node, "done", fmt.Sprintf("%d branches done", len(w.children)))
	if len(failed) > 0 {
		done = nodeLeft(w.node, "failed", "failed: "+strings.Join(failed, "; "))
	}
	return done.with("summary", strings.Join(sections, "\n\n"))
}

// dollars is an amount of money in a sentence: cents, or more digits when it has them.
func dollars(amount float64) string {
	exact := fmt.Sprintf("%.4f", amount)
	trimmed := strings.TrimRight(exact, "0")
	return "$" + exact[:max(len(trimmed), len(exact)-2)]
}
