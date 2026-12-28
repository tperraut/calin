package agents

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"calin/internal/proto"
)

func TestCLIArgs(t *testing.T) {
	config := ClaudeRunner{DefaultModel: new("fallback")}
	with, env := config.command(StartParams{Advisor: true, Resume: new("resume"), Effort: new(proto.EffortXhigh)}, OutputLimits{})
	without, _ := config.command(StartParams{Resume: new("resume"), Effort: new(proto.EffortXhigh)}, OutputLimits{})
	if !slices.Equal(with, without) || len(env) != 0 || !strings.HasSuffix(strings.Join(with, " "), "--model fallback --effort xhigh --resume resume") {
		t.Fatal(with, without, env)
	}
	base := strings.Fields("-p --input-format stream-json --output-format stream-json --verbose --include-partial-messages --replay-user-messages --permission-prompt-tool stdio --permission-mode default")
	for _, mode := range []proto.PermissionMode{proto.PermissionModeAsk, proto.PermissionModeAutonomous, proto.PermissionModeAcceptEdits} {
		p := StartParams{PermissionMode: mode}
		if mode == proto.PermissionModeAcceptEdits {
			base[len(base)-1] = "acceptEdits"
		}
		args, env := ClaudeRunner{}.command(p, OutputLimits{})
		if !slices.Equal(args, base) || !slices.Equal(env, []string{"CLAUDE_CODE_DISABLE_ADVISOR_TOOL=1"}) {
			t.Fatal(args, env)
		}
	}
	p := StartParams{Cwd: t.TempDir(), Advisor: true, Agent: new("Agent 1"), Model: new("m"), Resume: new("resume"), Effort: new(proto.EffortHigh), AddDirs: []string{"one two", "three"}, ToolEndpoint: new("http://x/secret"), SystemPrompt: new("some text")}
	for _, format := range []string{"%v", "%#v", "%+v", "%s"} {
		if s := fmt.Sprintf(format, p); strings.Contains(s, "secret") || !strings.Contains(s, "<redacted>") {
			t.Fatal("endpoint shown")
		}
	}
	base[len(base)-1] = "default"
	want := append(base, "--model", "m", "--effort", "high", "--agent", "Agent 1", "--resume", "resume", "--add-dir", "one two", "--add-dir", "three", "--mcp-config", `{"mcpServers":{"calin":{"type":"http","url":"http://x/secret"}}}`, "--append-system-prompt", "some text", "--settings", `{"bashOutputMaxChars":16000}`)
	args, env := config.command(p, DefaultOutputLimits())
	if !slices.Equal(args, want) || !slices.Equal(env, []string{"MAX_MCP_OUTPUT_TOKENS=10000"}) {
		t.Fatal(args, env)
	}
}

func TestCLIEnv(t *testing.T) {
	for _, key := range []string{"CALIN_HOME", "CALIN_INSTANCE", "CALIN_ARTIFACTS_DIR", "CALIN_SESSION_ID"} {
		t.Setenv(key, "private")
	}
	t.Setenv("CLAUDE_CODE_DISABLE_ADVISOR_TOOL", "")
	for _, agent := range []string{"claude", "advisor", "codex"} {
		bin := script(t, `pwd > folder; printf '%s\n' "$@" > args; env > vars; cat >/dev/null`)
		var r interface {
			Start(context.Context, StartParams) (*Handle, error)
		} = ClaudeRunner{Bin: bin}
		if agent == "codex" {
			r = CodexRunner{Bin: bin}
		}
		dir := filepath.Dir(bin)
		h, err := r.Start(t.Context(), StartParams{Cwd: dir, Advisor: agent == "advisor", Env: []string{"CALIN_ARTIFACTS_DIR=/data/artifacts"}})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(h.Close)
		send(t, h, Stop{})
		exitOK(t, h)
		env := lines(t, dir+"/vars")
		if !slices.Contains(env, "CALIN_ARTIFACTS_DIR=/data/artifacts") || slices.Contains(env, "CLAUDE_CODE_DISABLE_ADVISOR_TOOL=1") != (agent == "claude") {
			t.Fatal(agent)
		}
		for _, s := range env {
			if strings.HasPrefix(s, "CALIN_") && strings.HasSuffix(s, "=private") {
				t.Fatal(s)
			}
		}
		if lines(t, dir+"/folder")[0] != dir {
			t.Fatal("wrong folder")
		}
		args := lines(t, dir+"/args")
		if agent == "codex" && !slices.Equal(args, []string{"app-server"}) || agent != "codex" && args[0] != "-p" {
			t.Fatal(args)
		}
	}
}

func TestOutputLimits(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	if ClaudeConfigDir() != dir+"/.claude" {
		t.Fatal("wrong fallback")
	}
	t.Setenv("CLAUDE_CONFIG_DIR", dir)
	for _, key := range []string{"BASH_MAX_OUTPUT_LENGTH", "MAX_MCP_OUTPUT_TOKENS", "CALIN_BASH_OUTPUT_CHARS", "CALIN_MCP_OUTPUT_TOKENS"} {
		t.Setenv(key, "")
	}
	for _, tc := range []struct {
		bash, mcp    string
		wantB, wantM uint32
	}{{"bad", "-1", 16000, 10000}, {"0", "0", 0, 0}, {"12", "33", 4000, 33}, {"999999", "42", 128000, 42}} {
		t.Setenv("CALIN_BASH_OUTPUT_CHARS", tc.bash)
		t.Setenv("CALIN_MCP_OUTPUT_TOKENS", tc.mcp)
		l := outputFromEnv()
		if l.BashChars != tc.wantB || l.MCPTokens != tc.wantM || l.ConfigDir != dir {
			t.Fatal(l)
		}
	}
	l := outputFromEnv()
	if err := os.WriteFile(dir+"/settings.json", []byte(`{"bashOutputMaxChars":null}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dir+"/.claude", 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dir+"/.claude/settings.local.json", []byte(`{"env":{"MAX_MCP_OUTPUT_TOKENS":"100"}}`), 0600); err != nil {
		t.Fatal(err)
	}
	if applied := l.forStart(dir); applied.BashChars != 0 || applied.MCPTokens != 0 {
		t.Fatal(applied)
	}
	t.Setenv("BASH_MAX_OUTPUT_LENGTH", "1")
	if v := outputFromEnv(); v.BashChars != 0 || v.MCPTokens != 42 {
		t.Fatal(v)
	}
	t.Setenv("MAX_MCP_OUTPUT_TOKENS", "2")
	if l := outputFromEnv(); l.BashChars != 0 || l.MCPTokens != 0 {
		t.Fatal(l)
	}
	t.Setenv("BASH_MAX_OUTPUT_LENGTH", "")
	if v := outputFromEnv(); v.BashChars != 128000 || v.MCPTokens != 0 {
		t.Fatal(v)
	}
}
