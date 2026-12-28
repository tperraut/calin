package agents

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"calin/internal/process"
	"calin/internal/proto"
)

func TestStartErrors(t *testing.T) {
	dir := t.TempDir()
	for _, tc := range []struct{ bin, cwd, want string }{
		{dir + "/missing", dir, dir + "/missing"},
		{script(t, "exit 0"), dir + "/not-there", "the working directory " + dir + "/not-there does not exist"},
	} {
		h, err := ClaudeRunner{Bin: tc.bin}.Start(t.Context(), StartParams{Cwd: tc.cwd})
		if h != nil {
			h.Close()
		}
		if err == nil || !strings.Contains(err.Error(), "the agent could not be started: "+tc.want) {
			t.Fatal(err)
		}
	}
}

func TestStopWritesInterruptAndEOF(t *testing.T) {
	bin := script(t, `pwd > folder
printf '%s\n' "$@" > args
printf '%s\n' "$CLAUDE_CODE_DISABLE_ADVISOR_TOOL" "$MAX_MCP_OUTPUT_TOKENS" > vars
cat > input
echo EOF >> input`)
	dir, other := filepath.Dir(bin), t.TempDir()
	h, err := ClaudeRunner{Bin: bin}.Start(t.Context(), StartParams{Cwd: dir, Prompt: "hello", Model: new("haiku"), Resume: new("conversation-0"), PermissionMode: proto.PermissionModeAcceptEdits, AddDirs: []string{other}})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	send(t, h, Stop{})
	exitOK(t, h)
	if got := strings.Join(lines(t, dir+"/args"), " "); got != `-p --input-format stream-json --output-format stream-json --verbose --include-partial-messages --replay-user-messages --permission-prompt-tool stdio --permission-mode acceptEdits --model haiku --resume conversation-0 --add-dir `+other+` --settings {"bashOutputMaxChars":16000}` {
		t.Fatal(got)
	}
	if lines(t, dir+"/folder")[0] != dir || strings.Join(lines(t, dir+"/vars"), ",") != "1,10000" {
		t.Fatal(dir)
	}
	got := lines(t, dir+"/input")
	if len(got) != 4 || got[3] != "EOF" {
		t.Fatal(got)
	}
	equalJSON(t, control("calin-context-1", "get_context_usage"), got[0])
	equalJSON(t, claudeUser("hello"), got[1])
	equalJSON(t, control("calin-interrupt-1", "interrupt"), got[2])
}

func TestProcessNoEcho(t *testing.T) {
	h := fakeClaude(t, strings.Join([]string{readInput, readInput, successLine, readInput, readInput, successLine, "cat >/dev/null"}, "\n"))
	for i := range 2 {
		if i > 0 {
			send(t, h, Interrupt{})
			send(t, h, Compact{})
			take[TurnEnded](t, h)
			send(t, h, UserMessage("second"))
		}
		take[Event](t, h)
		take[InputTaken](t, h)
		take[TurnEnded](t, h)
	}
	send(t, h, Stop{})
	exitOK(t, h)
}

func TestDriverEscalation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := driver{grace: 3 * time.Second}
		start := time.Now()
		d.escalate()
		time.Sleep(time.Second)
		d.escalate()
		<-d.escalation
		if time.Since(start) != 3*time.Second {
			t.Fatal("deadline moved")
		}
	})
}

func TestDriverClosedStdout(t *testing.T) {
	t.Parallel()
	bin := script(t, "trap 'exit 9' TERM\n"+initLine+"\nexec >&-\nexec sleep 600")
	h, err := ClaudeRunner{Bin: bin}.Start(t.Context(), StartParams{Cwd: filepath.Dir(bin)})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	take[NativeSession](t, h)
	start := time.Now()
	e := take[Exited](t, h)
	if e.Error == nil || !strings.Contains(*e.Error, "SIGTERM") || time.Since(start) > 7*time.Second {
		t.Fatal(e.Error, time.Since(start))
	}
}

func TestCodexFatalExit(t *testing.T) {
	const endpoint = "http://127.0.0.1:8080/secret"
	for _, tc := range []struct{ body, want string }{
		{"echo '" + endpoint + "' >&2; exit 1", "<calin tool endpoint>"},
		{`echo '{"id":1,"error":{"message":"bad request"}}'
echo 'other failure' >&2
exec sleep 600`, "bad request"},
	} {
		bin := script(t, readInput+"\n"+tc.body)
		h, err := CodexRunner{Bin: bin, StopGrace: new(50 * time.Millisecond)}.Start(t.Context(), StartParams{Cwd: filepath.Dir(bin), ToolEndpoint: new(endpoint)})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(h.Close)
		if tc.want == "bad request" && take[Event](t, h).Body.(*proto.EventError).Message != tc.want {
			t.Fatal(tc)
		}
		if e := take[Exited](t, h); e.Error == nil || *e.Error != tc.want {
			t.Fatal(tc, e)
		}
	}
}

func TestDriverPipeEnds(t *testing.T) {
	p, err := process.Start(exec.Command("/bin/sh", "-c", "exit 0"), process.Stdin|process.Stdout)
	if err != nil {
		t.Fatal(err)
	}
	defer reap(p)
	<-p.Exited()
	d := driver{AgentIO: &AgentIO{ctx: t.Context()}, child: p, inTurn: true, name: "claude", proto: newClaude("", "")}
	d.write(obj{"method": "too late"})
	if !d.inputClosed {
		t.Fatal("broken stdin left open")
	}
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	stderr := process.NewDrain(reader, func([]byte) bool { return true })
	start := time.Now()
	e := d.exit(stderr, process.NewTail(4096))
	stderr.Wait(context.Background())
	if e.Error == nil || *e.Error != "claude ended unexpectedly (exit status: 0)" || time.Since(start) < 250*time.Millisecond {
		t.Fatal(e, time.Since(start))
	}
}

func TestDriverLossyLine(t *testing.T) {
	p, err := process.Start(exec.Command("/bin/sh", "-c", `printf '\377\n'`), process.Stdout)
	if err != nil {
		t.Fatal(err)
	}
	defer reap(p)
	d := driver{child: p, lines: make(chan string, 1)}
	d.readLines(t.Context())
	if got := <-d.lines; got != "�\n" {
		t.Fatal([]byte(got))
	}
}

type finishBarrier struct {
	*claude
	entered, release chan struct{}
}

func (b *finishBarrier) finish() []Output {
	close(b.entered)
	<-b.release
	return b.claude.finish()
}

func TestDriverKillsGroupBeforeFinish(t *testing.T) {
	bin := script(t, "sleep 600 &\necho $! >> pids\n"+initLine)
	dir := filepath.Dir(bin)
	b := &finishBarrier{newClaude(dir, "x"), make(chan struct{}), make(chan struct{})}
	h, err := launch(t.Context(), StartParams{Cwd: dir}, ClaudeID, bin, nil, nil, nil, "", b)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	defer close(b.release)
	take[NativeSession](t, h)
	select {
	case <-b.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("no finish")
	}
	checkGroupGone(t, lines(t, dir+"/pids")[1])
}

func TestReapStopsRunningProbe(t *testing.T) {
	p, err := process.Start(exec.Command("sleep", "600"), 0)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { reap(p); close(done) }()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		p.Kill()
		<-done
		t.Fatal("probe survived reap")
	}
}
