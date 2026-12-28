package agents

import (
	"slices"
	"testing"

	"calin/internal/proto"
)

func recordedInputs(t *testing.T, path string) uint64 {
	t.Helper()
	counts := map[string]uint64{}
	for _, line := range lines(t, path) {
		m := object(parse(line)).child("msg")
		if m["method"] == "thread/tokenUsage/updated" {
			p := m.child("params")
			counts[p.str("threadId")] = unsigned(p.child("tokenUsage").child("total")["inputTokens"])
		}
	}
	var total uint64
	for _, count := range counts {
		total += count
	}
	return total
}

func TestCodexThreadTotals(t *testing.T) {
	const base = "../../../fixtures/codex/0.179.0/"
	for _, name := range []string{"subagent", "subagent-v1", "parallel-subagents", "nested-subagents", "resume-subagent"} {
		path := base + name + ".jsonl"
		var inputs, outputs []uint64
		for _, o := range replayCodex(t, path) {
			if e, ok := o.(Event); ok {
				if usage, ok := e.Body.(*proto.EventUsage); ok {
					inputs = append(inputs, usage.TokensIn)
					outputs = append(outputs, usage.TokensOut)
				}
			}
		}
		total := recordedInputs(t, path)
		if name == "resume-subagent" {
			total -= recordedInputs(t, base+"stop-subagent.jsonl")
			if !slices.Equal(inputs, []uint64{0, total}) {
				t.Fatal(name, inputs, total)
			}
		}
		if !slices.IsSorted(inputs) || !slices.IsSorted(outputs) || inputs[len(inputs)-1] != total {
			t.Fatal(name, inputs, outputs, total)
		}
	}
}

func TestCodexReportedTokens(t *testing.T) {
	usage := func(in, cached, out int) obj {
		return obj{"inputTokens": in, "cachedInputTokens": cached, "cacheWriteInputTokens": 0, "outputTokens": out}
	}
	for _, before := range []uint64{0, 850} {
		reported := TokenTotals{Input: 1900, Output: 190}
		if before > 0 {
			reported.CacheRead = &before
			reported.CacheWrite = new(uint64)
		}
		c := newCodex(StartParams{ReportedTokens: reported}, "codex-1")
		reading := func(total, last obj) *proto.EventUsage {
			p := obj{"threadId": "t", "turnId": "u0", "tokenUsage": obj{"total": total, "last": last}}
			return notify(c, "thread/tokenUsage/updated", p).outputs[0].(Event).Body.(*proto.EventUsage)
		}
		repeated := reading(usage(1000, 400, 100), usage(300, 100, 20))
		answered := reading(usage(1500, 700, 150), usage(500, 300, 50))
		if repeated.TokensIn != 1900 || repeated.TokensOut != 190 || *repeated.CacheRead != before || *repeated.CacheWrite != 0 {
			t.Fatal(repeated)
		}
		if answered.TokensIn != 2400 || answered.TokensOut != 240 || *answered.CacheRead != before+300 || *answered.CacheWrite != 0 {
			t.Fatal(answered)
		}
	}
}
