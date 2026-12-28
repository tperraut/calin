package agents

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"calin/internal/proto"
	"calin/internal/testkit"
)

func TestMain(m *testing.M) { testkit.Main(m) }

func script(t *testing.T, body string) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "fake")
	if err := os.WriteFile(path, []byte("#!/bin/sh\necho $$ >> '"+dir+"/pids'\n"+body+"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		data, _ := os.ReadFile(dir + "/pids")
		for _, s := range strings.Fields(string(data)) {
			checkGroupGone(t, s)
		}
	})
	return path
}

func checkGroupGone(t *testing.T, s string) {
	pid, err := strconv.Atoi(s)
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for testkit.Alive(pid) {
		if time.Now().After(deadline) {
			t.Fatal("leaked process", pid)
		}
		runtime.Gosched()
	}
}

const initLine = `echo '{"type":"system","subtype":"init","session_id":"x"}'`
const callLine = `echo '{"type":"assistant","message":{"content":[{"type":"tool_use","id":"c","name":"Bash","input":{}}]}}'`
const successLine = `echo '{"type":"result","subtype":"success"}'`

func fakeClaude(t *testing.T, body string) *Handle {
	t.Helper()
	bin := script(t, body)
	h, err := ClaudeRunner{Bin: bin, StopGrace: new(50 * time.Millisecond)}.Start(t.Context(), StartParams{Cwd: filepath.Dir(bin), Prompt: "work"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(h.Close)
	return h
}

func next(t *testing.T, h *Handle) Output {
	t.Helper()
	select {
	case o, ok := <-h.Outputs:
		if !ok {
			t.Fatal("agent gone")
		}
		return o
	case <-time.After(10 * time.Second):
		t.Fatal("agent silent")
	}
	return nil
}

func take[T any](t *testing.T, h *Handle) T {
	t.Helper()
	o := next(t, h)
	v, ok := o.(T)
	if !ok {
		t.Fatalf("wanted %T, got %T %v", v, o, o)
	}
	return v
}

func send(t *testing.T, h *Handle, in Input) {
	t.Helper()
	if err := h.Send(in); err != nil {
		t.Fatal(err)
	}
}

func exitOK(t *testing.T, h *Handle) {
	t.Helper()
	if e := take[Exited](t, h); e.Error != nil {
		t.Fatal(*e.Error)
	}
	h.Wait()
	if h.Send(UserMessage("late")) != ErrGone {
		t.Fatal("accepted after exit")
	}
	if _, ok := <-h.Outputs; ok {
		t.Fatal("output after exit")
	}
}

func TestProcessStop(t *testing.T) {
	h := fakeClaude(t, "trap '' TERM\nsleep 600 &\necho $! >> pids\n"+initLine+"\n"+callLine+"\nwait")
	take[NativeSession](t, h)
	take[Event](t, h)
	start := time.Now()
	send(t, h, Stop{})
	send(t, h, Compact{})
	if take[Event](t, h).Body.(*proto.EventItemCompleted).Item.Status != proto.ItemStatusFailed {
		t.Fatal("open call not failed")
	}
	exitOK(t, h)
	if time.Since(start) < 550*time.Millisecond || time.Since(start) > 4*time.Second {
		t.Fatal("stop took", time.Since(start))
	}
}

func TestProcessCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	bin := script(t, "sleep 600 &\necho $! >> pids\n"+initLine+"\nwait")
	h, err := ClaudeRunner{Bin: bin}.Start(ctx, StartParams{Cwd: filepath.Dir(bin)})
	if err != nil {
		t.Fatal(err)
	}
	take[NativeSession](t, h)
	send(t, h, UserMessage(strings.Repeat("x", 3<<20)))
	cancel()
	h.Wait()
	if h.Send(Stop{}) != ErrGone {
		t.Fatal("still running")
	}
}

func TestProcessDrain(t *testing.T) {
	h := fakeClaude(t, `printf '{"type":"assistant","message":{"content":[{"type":"text","text":"'
 head -c 3145728 /dev/zero | tr '\000' x
 printf '"}]}}\n'
 i=0
 while [ $i -lt 250 ];do echo '{"type":"system","subtype":"init","session_id":"'$i'"}'; i=$((i+1)); done
 printf '{"type":"result","subtype":"success"}'`)
	take[Event](t, h)
	if n := len(take[Event](t, h).Body.(*proto.EventItemCompleted).Item.Content.(*proto.ContentText).Text); n != 3<<20 {
		t.Fatal(n)
	}
	for i := range 250 {
		if got := take[NativeSession](t, h); got.ID != strconv.Itoa(i) {
			t.Fatal(got)
		}
	}
	take[Event](t, h)
	take[InputTaken](t, h)
	take[TurnEnded](t, h)
	exitOK(t, h)
}

func TestProcessFailure(t *testing.T) {
	silent := fakeClaude(t, "exit 9")
	if e := take[Exited](t, silent); e.Error == nil || *e.Error != "claude ended unexpectedly (exit status: 9)" {
		t.Fatal(e)
	}
	for _, tc := range []struct{ script, want string }{
		{"exit 9", "claude ended unexpectedly (exit status: 9)"},
		{"echo 'fatal: melted' >&2; exit 3", "fatal: melted"},
		{"head -c 200000 /dev/zero | tr '\\000' x >&2;echo last >&2;exit 1", strings.Repeat("x", 4091) + "last"},
	} {
		h := fakeClaude(t, callLine+"\n"+tc.script)
		take[Event](t, h)
		if item := take[Event](t, h).Body.(*proto.EventItemCompleted).Item; item.Status != proto.ItemStatusFailed {
			t.Fatal(item)
		}
		e := take[Exited](t, h)
		if e.Error == nil || *e.Error != tc.want || len(*e.Error) > 4096 {
			t.Fatalf("exit %v", e.Error)
		}
	}
}

func TestProcessReaderBackPressure(t *testing.T) {
	h := fakeClaude(t, "while :; do "+callLine+"; "+initLine+"; echo '{\"type\":\"system\",\"subtype\":\"init\",\"session_id\":\"y\"}';done")
	deadline := time.Now().Add(5 * time.Second)
	for len(h.Outputs) < 64 && time.Now().Before(deadline) {
		runtime.Gosched()
	}
	if cap(h.Outputs) != 64 || len(h.Outputs) != 64 {
		t.Fatal(fmt.Sprint("output queue ", len(h.Outputs)))
	}
	for range 500 {
		send(t, h, UserMessage("queued"))
	}
	h.Close()
}

func TestHeldPipe(t *testing.T) {
	if os.Getenv("CALIN_TEST_HOLD_PIPE") == "1" {
		cmd := exec.Command("sleep", "60")
		cmd.Stdout = os.Stdout
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		if err := cmd.Start(); err != nil {
			panic(err)
		}
		fmt.Printf("{\"type\":\"system\",\"subtype\":\"init\",\"session_id\":\"%d\"}\n", cmd.Process.Pid)
		fmt.Println(`{"type":"result","subtype":"success"}`)
		os.Exit(0)
	}
	bin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("CALIN_TEST_HOLD_PIPE", "1")
	t.Setenv("GORACE", "atexit_sleep_ms=0")
	start := time.Now()
	h := fakeClaude(t, "exec '"+bin+"' -test.run=^TestHeldPipe$")
	pid, err := strconv.Atoi(take[NativeSession](t, h).ID)
	if err != nil || pid <= 0 {
		t.Fatal(pid, err)
	}
	defer syscall.Kill(pid, syscall.SIGKILL)
	collectTurn(t, h, proto.PermissionDecisionAllow)
	exitOK(t, h)
	if !testkit.Alive(pid) || time.Since(start) < 250*time.Millisecond {
		t.Fatal("did not drain the open pipe")
	}
}

const readInput = `IFS= read -r line || exit 1; printf '%s\n' "$line" >> input`

func TestProcessCompaction(t *testing.T) {
	bin := script(t, strings.Join([]string{readInput, readInput, `echo '{"type":"system","subtype":"init","session_id":"x","slash_commands":["compact"]}'`, successLine, readInput, readInput, `echo '{"type":"system","subtype":"compact_boundary"}'`, successLine, readInput, readInput, successLine, readInput, "cat >/dev/null"}, "\n"))
	h, err := ClaudeRunner{Bin: bin}.Start(t.Context(), StartParams{Cwd: filepath.Dir(bin), Prompt: "first"})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	if !take[CompactionAvailable](t, h) {
		t.Fatal("compact unavailable")
	}
	collectTurn(t, h, proto.PermissionDecisionAllow)
	send(t, h, Compact{})
	if take[Event](t, h).Body.(*proto.EventCompaction).Action != proto.CompactionActionObserved {
		t.Fatal("missing compaction")
	}
	collectTurn(t, h, proto.PermissionDecisionAllow)
	send(t, h, UserMessage("second"))
	collectTurn(t, h, proto.PermissionDecisionAllow)
	send(t, h, Stop{})
	exitOK(t, h)
	got := lines(t, filepath.Dir(bin)+"/input")
	if len(got) != 7 {
		t.Fatal(got)
	}
	for i, s := range []string{"first", "/compact", "second"} {
		equalJSON(t, claudeUser(s), got[2*i+1])
	}
	for i := range 4 {
		equalJSON(t, control(fmt.Sprintf("calin-context-%d", i+1), "get_context_usage"), got[2*i])
	}
}

func TestProcessMidTurn(t *testing.T) {
	const replay = `echo '{"type":"user","isReplay":true}'`
	const result = `echo '{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"c"}]}}'`
	for _, tc := range []struct{ steps, marks string }{
		{result + "\n" + replay + "\n" + successLine, "TE"},
		{successLine + "\n" + replay + "\n" + successLine, "ETE"},
	} {
		bin := script(t, strings.Join([]string{readInput, readInput, replay, callLine, readInput, tc.steps}, "\n"))
		h, err := ClaudeRunner{Bin: bin}.Start(t.Context(), StartParams{Cwd: filepath.Dir(bin), Prompt: "first"})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(h.Close)
		take[InputTaken](t, h)
		take[Event](t, h)
		send(t, h, UserMessage("second"))
		marks := ""
		var got []Output
		for o := range h.Outputs {
			got = append(got, o)
			if _, ok := o.(InputTaken); ok {
				marks += "T"
			}
			if _, ok := o.(TurnEnded); ok {
				marks += "E"
			}
		}
		if marks != tc.marks {
			t.Fatal(marks)
		}
		if got[len(got)-1] != (Exited{}) {
			t.Fatal(got)
		}
		if items := completedItems(got); len(items) != 1 || items[0].Content.(*proto.ContentTool).Name != "Bash" || tc.marks == "TE" && items[0].Status != proto.ItemStatusCompleted {
			t.Fatal(items)
		}
		inputs := lines(t, filepath.Dir(bin)+"/input")
		equalJSON(t, claudeUser("first"), inputs[1])
		equalJSON(t, claudeUser("second"), inputs[2])
	}
	h := fakeClaude(t, initLine+"\n"+successLine+"\n"+successLine)
	if first := collectTurn(t, h, proto.PermissionDecisionAllow); len(first) != 4 || first[2] != (InputTaken{}) {
		t.Fatal(first)
	}
	take[Event](t, h)
	exitOK(t, h)
}

func TestProcessInterrupt(t *testing.T) {
	h := fakeClaude(t, strings.Join([]string{readInput, readInput, initLine, readInput, `case "$line" in *calin-interrupt-1*) ;; *) exit 2;; esac`, `echo '{"type":"result","is_error":true,"terminal_reason":"aborted"}'`, readInput, readInput, successLine}, "\n"))
	take[NativeSession](t, h)
	send(t, h, Interrupt{})
	for i := range 2 {
		if i == 1 {
			send(t, h, UserMessage("again"))
		}
		if len(collectTurn(t, h, proto.PermissionDecisionAllow)) != 3 {
			t.Fatal("unexpected turn output")
		}
	}
	exitOK(t, h)
}

func TestProcessRecordings(t *testing.T) {
	for _, tc := range []struct {
		file        string
		turns, asks int
		decision    proto.PermissionDecision
	}{
		{"codex/0.172.0/edit-file", 1, 2, proto.PermissionDecisionAllow},
		{"claude/2.1.332/two-turns-with-permission", 2, 1, proto.PermissionDecisionAllow},
		{"claude/2.1.332/deny-permission", 1, 2, proto.PermissionDecisionDeny},
		{"claude/2.1.332/interrupt", 2, 1, proto.PermissionDecisionAllow},
		{"claude/2.1.332/resume-missing", 1, 0, proto.PermissionDecisionAllow},
	} {
		t.Run(tc.file, func(t *testing.T) {
			codex := strings.HasPrefix(tc.file, "codex")
			interrupt := strings.HasSuffix(tc.file, "/interrupt")
			var inputs []obj
			var body strings.Builder
			var prompts []string
			var chunks [][]byte
			for i, line := range lines(t, "../../../fixtures/"+tc.file+".jsonl") {
				rec := object(parse(line))
				m := rec.child("msg")
				if rec["dir"] == "out" {
					fmt.Fprintf(&body, "cat \"$0.%d\"\n", len(chunks))
					chunks = append(chunks, append(raw(m), '\n'))
					continue
				}
				if m.child("request")["subtype"] == "interrupt" {
					m["request_id"] = "calin-interrupt-1"
				}
				inputs = append(inputs, m)
				if m["method"] == "turn/start" {
					prompts = append(prompts, turnText(m.child("params")))
				}
				if m["type"] == "user" {
					prompts = append(prompts, object(array(m.child("message")["content"])[0]).str("text"))
				}
				if !codex && i == 0 {
					body.WriteString(readInput + "\n")
				}
				if !codex && m["type"] == "user" && len(prompts) > 1 {
					body.WriteString(readInput + "\n")
				}
				body.WriteString(readInput + "\n")
			}
			missing := strings.Contains(tc.file, "missing")
			const missingMessage = "No conversation found with session ID: 00000000-0000-4000-8000-000000000000"
			if missing {
				body.WriteString("echo '" + missingMessage + "' >&2;exit 1\n")
			} else {
				body.WriteString("cat >> input\n")
			}
			bin := script(t, body.String())
			dir := filepath.Dir(bin)
			for i, b := range chunks {
				if err := os.WriteFile(fmt.Sprintf("%s.%d", bin, i), b, 0600); err != nil {
					t.Fatal(err)
				}
			}
			var r Runner = ClaudeRunner{Bin: bin}
			if codex {
				r = CodexRunner{Bin: bin, Tap: bin + ".tap"}
			}
			h, err := r.Start(t.Context(), StartParams{Cwd: dir, Prompt: prompts[0], StartSeq: 1, Model: new("gpt-6-luna")})
			if err != nil {
				t.Fatal(err)
			}
			defer h.Close()
			asks := 0
			declined := 0
			var got []Output
			send(t, h, Decision{RequestID: "no-such-request", Decision: proto.PermissionDecisionDeny})
			for i := range tc.turns {
				if i > 0 {
					send(t, h, Interrupt{})
					send(t, h, UserMessage(prompts[i]))
				}
				for {
					o := next(t, h)
					if _, taken := o.(InputTaken); !taken || strings.Contains(tc.file, "two-turns") {
						got = append(got, o)
					}
					if ask, ok := o.(PermissionAsk); ok {
						asks++
						send(t, h, Decision{RequestID: ask.Request.ID, Decision: tc.decision, Message: new("Not in this directory.")})
						if interrupt {
							send(t, h, Interrupt{})
						}
					}
					if e, ok := o.(Event); ok {
						if v, ok := e.Body.(*proto.EventItemCompleted); ok && v.Item.Status == proto.ItemStatusDeclined {
							declined++
						}
					}
					if _, ended := o.(TurnEnded); ended {
						break
					}
				}
			}
			if !codex {
				c := newClaude(dir, "claude-1")
				var mapped []Output
				for _, line := range chunks {
					mapped = append(mapped, c.line(string(line)).outputs...)
				}
				if !reflect.DeepEqual(got, mapped) {
					t.Fatalf("driver events differ from replay: %v vs %v", got, mapped)
				}
			}
			if asks != tc.asks || tc.decision == proto.PermissionDecisionDeny && declined != asks {
				t.Fatal(asks, declined)
			}
			if missing {
				if got[len(got)-2].(Event).Body.(*proto.EventError).Message != "No conversation found with session ID: uuid-0001" {
					t.Fatal(got)
				}
				if e := take[Exited](t, h); e.Error == nil || *e.Error != missingMessage {
					t.Fatal(e)
				}
				return
			}
			send(t, h, Stop{})
			exitOK(t, h)
			var sent []obj
			var contexts []bool
			for _, line := range lines(t, dir+"/input") {
				m := object(parse(line))
				contextRequest := m.child("request")["subtype"] == "get_context_usage"
				contexts = append(contexts, contextRequest)
				if !contextRequest {
					sent = append(sent, m)
				}
			}
			if !codex {
				equalJSON(t, sent, string(raw(inputs)))
			}
			if strings.Contains(tc.file, "two-turns") {
				equalJSON(t, contexts, "[true,false,false,true,false,true]")
			}
			if codex {
				info, err := os.Stat(bin + ".tap")
				if err != nil || info.Mode().Perm() != 0600 || len(lines(t, dir+"/input")) != 6 || len(lines(t, bin+".tap")) != len(chunks)+6 {
					t.Fatal(info, err)
				}
			}
		})
	}
}
