package manager

import (
	"bufio"
	"bytes"
	"encoding/json/v2"
	"flag"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"calin/internal/core"
	"calin/internal/proto"
)

// playedByRust is what `make go-samples` passes: a folder where the Rust example
// `manager_sessions` played the scripts, and the lines it printed in `scenarios.jsonl`.
var playedByRust = flag.String("played-by-rust", "", "record the logs in this folder as those the Go manager is compared with")

const rustLogs = "testdata/rust_logs.jsonl"

// scenario is one line of what the Rust example prints: a scenario and its sessions, in order.
type scenario struct {
	Name     string   `json:"scenario"`
	Sessions []string `json:"sessions"`
}

type player struct {
	*fixture
	repo     proto.Repo
	sessions []string
	seen     []uint64
}

func (p *player) step(step []string) {
	p.t.Helper()
	verb, args := step[0], step[1:]
	at, id := 0, ""
	if len(args) > 0 && verb != "create" {
		var err error
		at, err = strconv.Atoi(args[0])
		check(p.t, err)
		id = p.sessions[at]
	}
	switch verb {
	case "create":
		wanted := requestIn(proto.PermissionMode(args[0]), args[1], "")
		wanted.Repos = []proto.AttachRepoRequest{attach(p.repo)}
		p.add(p.create(wanted).Session.ID)
	case "until":
		p.seen[at] += uint64(len(p.until(id, p.seen[at], proto.SessionStatus(args[1]))))
	case "received":
		p.seen[at] += uint64(len(p.events(id, p.seen[at], func(event *proto.Event) bool {
			_, received := event.Body.(*proto.EventMessageReceived)
			return received
		})))
	case "message":
		p.send(id, args[1])
	case "allow":
		p.answer(id, proto.PermissionDecisionAllow, "")
	case "deny":
		p.answer(id, proto.PermissionDecisionDeny, args[1])
	case "interrupt":
		check(p.t, p.m.Interrupt(p.ctx, id))
	case "stop":
		check(p.t, p.m.Stop(p.ctx, id))
	case "dispatch":
		child, err := p.m.AgentDispatch(p.ctx, p.leadOf(id), args[1], args[2], nil, ChildSpec{})
		check(p.t, err)
		p.add(child.Session.ID)
	case "report":
		check(p.t, p.m.AgentReport(p.ctx, p.leadOf(id), args[1]))
	case "restart":
		p.fixture = p.restart(options{dryRun: true})
	default:
		p.t.Fatalf("no such step: %q", step)
	}
}

func (p *player) add(id string) {
	p.sessions, p.seen = append(p.sessions, id), append(p.seen, 0)
}

func (p *player) leadOf(id string) core.AgentRef {
	return core.AgentRef{SessionID: id, AgentID: p.get(id).Agents[0].ID}
}

func (p *player) answer(id string, decision proto.PermissionDecision, why string) {
	p.t.Helper()
	open, err := p.m.store.OpenPermissions(p.ctx, &id)
	check(p.t, err)
	var message *string
	if why != "" {
		message = &why
	}
	check(p.t, p.m.ResolvePermission(p.ctx, id, open[0].RequestID, decision, message))
}

func TestScriptedSessionsLeaveTheLogsTheRustManagerLeaves(t *testing.T) {
	if *playedByRust != "" {
		recordRustLogs(t, *playedByRust)
	}
	data, err := os.ReadFile("testdata/scripts.json")
	check(t, err)
	var scripts map[string][][]string
	check(t, json.Unmarshal(data, &scripts))
	recorded, err := os.ReadFile(rustLogs)
	check(t, err)
	want := map[string][]string{}
	for line := range strings.Lines(string(recorded)) {
		var one struct{ Scenario string }
		check(t, json.Unmarshal([]byte(line), &one, json.MatchCaseInsensitiveNames(true)))
		want[one.Scenario] = append(want[one.Scenario], line)
	}
	equal(t, slices.Sorted(maps.Keys(want)), slices.Sorted(maps.Keys(scripts)))
	for name, script := range scripts {
		t.Run(name, func(t *testing.T) {
			dir := canonical(t, t.TempDir())
			p := &player{fixture: start(t, dir, options{dryRun: true})}
			p.repo = p.register(filepath.Join(dir, "clones"), "api")
			for _, step := range script {
				p.step(step)
			}
			p.shutdown()
			got := withoutChance(t, dir, scenario{name, p.sessions})
			for at := range max(len(got), len(want[name])) {
				if at >= len(got) || at >= len(want[name]) || got[at] != want[name][at] {
					t.Fatalf("line %d\nGo   %s\nRust %s", at+1, lineAt(got, at), lineAt(want[name], at))
				}
			}
		})
	}
}

func lineAt(lines []string, at int) string {
	if at < len(lines) {
		return lines[at]
	}
	return "nothing\n"
}

func canonical(t *testing.T, dir string) string {
	t.Helper()
	path, err := filepath.EvalSymlinks(dir)
	check(t, err)
	return path
}

func recordRustLogs(t *testing.T, dir string) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, "scenarios.jsonl"))
	check(t, err)
	var recorded strings.Builder
	for line := range bytes.Lines(data) {
		var one scenario
		check(t, json.Unmarshal(line, &one))
		for _, line := range withoutChance(t, canonical(t, dir), one) {
			recorded.WriteString(line)
		}
	}
	check(t, os.WriteFile(rustLogs, []byte(recorded.String()), 0o644))
}

var (
	idInText  = regexp.MustCompile(`[0-7][0-9A-HJKMNP-TV-Z]{25}`)
	commitSHA = regexp.MustCompile(`\b[0-9a-f]{40}\b`)
)

// withoutChance is every event of the scenario's sessions, with what differs from one run to the next
// replaced: ids by the order they appear in, folders and commits by a name, times by nothing.
func withoutChance(t *testing.T, home string, played scenario) []string {
	t.Helper()
	names := map[string]string{}
	named := func(id string) string {
		if names[id] == "" {
			names[id] = fmt.Sprintf("#%d", len(names)+1)
		}
		return names[id]
	}
	// A branch or a folder ends with the id of its session, shortened or not.
	var folders []string
	for at, id := range played.Sessions {
		lower, session := strings.ToLower(id), fmt.Sprintf("-session-%d", at)
		folders = append(folders, "-"+lower, session, "-"+lower[len(lower)-6:], session)
	}
	inText := strings.NewReplacer(folders...)
	var lines []string
	for at, id := range played.Sessions {
		log, err := os.Open(filepath.Join(home, "sessions", id, "events.ndjson"))
		check(t, err)
		defer log.Close()
		events := bufio.NewScanner(log)
		events.Buffer(nil, 1<<20)
		for events.Scan() {
			var event map[string]any
			check(t, json.Unmarshal(events.Bytes(), &event))
			withoutTimes(event)
			written, err := json.Marshal(event, json.Deterministic(true))
			check(t, err)
			text := strings.ReplaceAll(string(written), home, "HOME")
			text = commitSHA.ReplaceAllString(text, "COMMIT")
			text = inText.Replace(idInText.ReplaceAllStringFunc(text, named))
			lines = append(lines, fmt.Sprintf(`{"scenario":%q,"session":%d,"event":%s}`+"\n", played.Name, at, text))
		}
		check(t, events.Err())
	}
	return lines
}

// firstMillisecond is above every number of a log that is not a time.
const firstMillisecond = 1e12

func withoutTimes(value any) {
	switch value := value.(type) {
	case map[string]any:
		for key, field := range value {
			if number, ok := field.(float64); ok && number > firstMillisecond {
				value[key] = "TIME"
			}
			withoutTimes(field)
		}
	case []any:
		for _, item := range value {
			withoutTimes(item)
		}
	}
}
