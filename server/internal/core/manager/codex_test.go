package manager

import (
	"encoding/json/v2"
	"fmt"
	"math"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"calin/internal/agents"
	"calin/internal/core/store"
	"calin/internal/proto"
)

// What a Codex session is charged with, from what its app-server says to the usage report: the
// real runner, over a CLI that plays a script.

// fakeCodex plays, for each start for a session, the next file beside the script, then exits. Calin
// also asks the CLI for its plan limits and models: those questions open with request 0, a session
// with request 1.
const fakeCodex = `#!/bin/sh
read -r opening
case "$opening" in *'"id":1,'*) ;; *) exit 0 ;; esac
for play in "$0".*.play; do
  cat "$play"
  rm "$play"
  exit 0
done
`

// writeFakeCodex leaves the writing to a child process: a file this process has open for writing
// may be inherited by a process another test is forking, and running it then fails with "text file
// busy".
func writeFakeCodex(t *testing.T, path string) {
	t.Helper()
	writer := exec.Command("/bin/sh", "-c", `cat > "$0" && chmod 755 "$0"`, path)
	writer.Stdin = strings.NewReader(fakeCodex)
	if out, err := writer.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
}

type fields = map[string]any

// codexTokens are input, cached input and output tokens.
type codexTokens struct{ input, cached, output uint64 }

func (c codexTokens) usage() fields {
	return fields{"inputTokens": c.input, "cachedInputTokens": c.cached, "cacheWriteInputTokens": 0, "outputTokens": c.output}
}

func codexSays(method string, params fields) fields {
	return fields{"method": method, "params": params}
}

func codexTurn(thread, turn, phase string) fields {
	return codexSays("turn/"+phase, fields{"threadId": thread, "turn": fields{"id": turn, "status": "completed"}})
}

// codexSpent says that the thread spent total since it exists, last of it in its newest answer.
func codexSpent(thread, turn string, total, last codexTokens) fields {
	return codexSays("thread/tokenUsage/updated", fields{
		"threadId": thread, "turnId": turn,
		"tokenUsage": fields{"total": total.usage(), "last": last.usage()},
	})
}

func codexGivesTask(id string) fields {
	return codexSays("item/completed", fields{"threadId": "lead", "item": fields{
		"type": "subAgentActivity", "id": id, "kind": "started", "agentPath": "/root/quick", "agentThreadId": "child",
	}})
}

// codexOpens is how a process of the lead's thread begins.
func codexOpens() []fields {
	return []fields{
		{"id": 1, "result": fields{}},
		{"id": 2, "result": fields{"thread": fields{"id": "lead"}, "model": "base"}},
	}
}

// codexRuns is the one turn of the lead a process runs, in which said happens.
func codexRuns(turn string, said ...fields) []fields {
	return slices.Concat(
		[]fields{{"id": 3, "result": fields{"turn": fields{"id": turn}}}, codexTurn("lead", turn, "started")},
		said,
		[]fields{codexTurn("lead", turn, "completed")},
	)
}

// codexResumed is the lead's thread, 1000 tokens in, going on in a new process: it repeats what it
// spent first.
func codexResumed() []fields {
	return slices.Concat(codexOpens(),
		[]fields{codexSpent("lead", "l1", codexTokens{1000, 400, 100}, codexTokens{300, 100, 20})},
		codexRuns("l2", codexSpent("lead", "l2", codexTokens{1500, 700, 150}, codexTokens{500, 300, 50})))
}

func codexLeadAlone() []fields {
	return slices.Concat(codexOpens(), codexRuns("l1",
		codexSpent("lead", "l1", codexTokens{700, 300, 80}, codexTokens{700, 300, 80}),
		codexSpent("lead", "l1", codexTokens{1000, 400, 100}, codexTokens{300, 100, 20}),
	))
}

// codexWithASubagent is a lead that spends 1000 tokens in and its subagent 900, in two tasks.
func codexWithASubagent() []fields {
	return slices.Concat(codexOpens(), codexRuns("l1",
		codexSpent("lead", "l1", codexTokens{700, 300, 80}, codexTokens{700, 300, 80}),
		codexGivesTask("call-1"),
		codexTurn("child", "c1", "started"),
		codexSpent("child", "c1", codexTokens{600, 200, 60}, codexTokens{600, 200, 60}),
		codexTurn("child", "c1", "completed"),
		codexGivesTask("call-2"),
		codexTurn("child", "c2", "started"),
		codexSpent("child", "c2", codexTokens{900, 450, 90}, codexTokens{300, 250, 30}),
		codexTurn("child", "c2", "completed"),
		codexSpent("lead", "l1", codexTokens{1000, 400, 100}, codexTokens{300, 100, 20}),
	))
}

// codexMetrics runs one session through processes, a message to each, and reports what it used.
// recorded is appended to its log after the first, unless it is nil.
func codexMetrics(t *testing.T, recorded proto.EventBody, processes ...[]fields) proto.TaskMetrics {
	t.Helper()
	dir := t.TempDir()
	bin := filepath.Join(dir, "codex")
	writeFakeCodex(t, bin)
	for i, lines := range processes {
		var play strings.Builder
		for _, line := range lines {
			written, err := json.Marshal(line)
			check(t, err)
			play.Write(append(written, '\n'))
		}
		writeFile(t, dir, fmt.Sprintf("codex.%d.play", i), play.String())
	}
	f := start(t, filepath.Join(dir, "home"), options{noPuppets: true, runners: []agents.Runner{&agents.CodexRunner{Bin: bin}}})
	catalog := `{"openai":{"models":{"base":{"cost":{"input":2,"cache_read":1,"cache_write":3,"output":8}}}}}`
	check(t, f.m.Store().SetModelPrices(f.ctx, []byte(catalog)))

	id := f.session("go", "codex")
	var seen uint64
	for i := range processes {
		if i > 0 {
			f.send(id, "more")
		}
		rested := lastSeq(f.until(id, seen, proto.SessionStatusReview))
		seen = lastSeq(f.events(id, rested, isLabel("agent_status:done")))
		if i == 0 && recorded != nil {
			lead := f.get(id).Agents[0].ID
			event, err := f.m.Store().Append(f.ctx, id, store.EventDraft{Body: recorded, AgentID: &lead})
			check(t, err)
			seen = event.Seq
		}
	}
	report, err := f.m.Usage(f.ctx, new(int64(0)), new(time.Now().UnixMilli()+60_000), proto.UsageBySession, store.UsageFilter{})
	check(t, err)
	return report.Analytics.Current
}

// wantCharged fails unless exactly those tokens were counted, at their price, with no reset.
func wantCharged(t *testing.T, metrics proto.TaskMetrics, tokens codexTokens) {
	t.Helper()
	equal(t, []uint64{metrics.TokensIn, metrics.TokensOut}, []uint64{tokens.input, tokens.output})
	equal(t, metrics.CacheRead, &tokens.cached)
	equal(t, metrics.CounterResets, uint64(0))
	price := float64((tokens.input-tokens.cached)*2+tokens.cached+tokens.output*8) / 1e6
	if metrics.CostUSD == nil || math.Abs(*metrics.CostUSD-price) >= 1e-12 {
		t.Fatalf("the cost is %s, not %v", shown(metrics.CostUSD), price)
	}
}

func TestAResumedSessionIsChargedWhatItsThreadSpent(t *testing.T) {
	wantCharged(t, codexMetrics(t, nil, codexLeadAlone(), codexResumed()), codexTokens{1500, 700, 150})
}

func TestSubagentsAreChargedOnceInTheProcessThatRanThem(t *testing.T) {
	wantCharged(t, codexMetrics(t, nil, codexWithASubagent()), codexTokens{1900, 850, 190})
}

func TestAResumedSessionKeepsTheChargeOfItsSubagents(t *testing.T) {
	wantCharged(t, codexMetrics(t, nil, codexWithASubagent(), codexResumed()), codexTokens{2400, 1150, 240})
}

// The runner used to report the lead's thread alone, whatever its subagents spent.
func TestASessionRecordedBeforeSubagentsCountedGoesOnFromItsLog(t *testing.T) {
	recorded := &proto.EventUsage{TokensIn: 1000, TokensOut: 100, CacheRead: new(uint64(400)), CacheWrite: new(uint64(0))}
	silent := slices.Concat(codexOpens(), codexRuns("l1"))
	wantCharged(t, codexMetrics(t, recorded, silent, codexResumed()), codexTokens{1500, 700, 150})
}
