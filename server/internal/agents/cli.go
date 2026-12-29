package agents

import (
	"cmp"
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"calin/internal/proto"
)

const (
	ClaudeID  = "claude"
	CodexID   = "codex"
	noAdvisor = "CLAUDE_CODE_DISABLE_ADVISOR_TOOL"
)

type ClaudeRunner struct {
	Bin                string
	DefaultModel       *string
	StopGrace          *time.Duration
	AdvisorOffInServer bool
	Output             *OutputLimits
}

type CodexRunner struct {
	Bin          string
	DefaultModel *string
	StopGrace    *time.Duration
	Tap          string
}

func (ClaudeRunner) ID() string { return ClaudeID }

func (CodexRunner) ID() string { return CodexID }

func (r ClaudeRunner) Model() *string { return r.DefaultModel }

func (r CodexRunner) Model() *string { return r.DefaultModel }

func (ClaudeRunner) TakesInputMidTurn() bool { return true }

func (CodexRunner) TakesInputMidTurn() bool { return false }

func (r ClaudeRunner) AdvisorProblem() *string {
	if r.AdvisorOffInServer {
		return new(noAdvisor + "=1 is set in the environment of this server, so no agent has an advisor")
	}
	return nil
}

func (CodexRunner) AdvisorProblem() *string { return nil }

func (r ClaudeRunner) Binary() string { return cmp.Or(r.Bin, ClaudeID) }

func (r CodexRunner) Binary() string { return cmp.Or(r.Bin, CodexID) }

func (r CodexRunner) Start(ctx context.Context, p StartParams) (*Handle, error) {
	if p.Model == nil {
		p.Model = r.DefaultModel
	}
	return launch(ctx, p, CodexID, r.Binary(), []string{"app-server"}, p.Env, r.StopGrace, r.Tap, newCodex(p, fmt.Sprintf("codex-%d", p.StartSeq)))
}

func (r ClaudeRunner) Start(ctx context.Context, p StartParams) (*Handle, error) {
	output := DefaultOutputLimits()
	if r.Output != nil {
		output = *r.Output
	}
	args, env := r.command(p, output.forStart(p.Cwd))
	return launch(ctx, p, ClaudeID, r.Binary(), args, env, r.StopGrace, "", newClaude(p.Cwd, fmt.Sprintf("claude-%d", p.StartSeq)))
}

func (r ClaudeRunner) command(p StartParams, l OutputLimits) ([]string, []string) {
	mode := "default"
	if p.PermissionMode == proto.PermissionModeAcceptEdits {
		mode = "acceptEdits"
	}
	args := []string{"-p", "--input-format", "stream-json", "--output-format", "stream-json", "--verbose", "--include-partial-messages", "--replay-user-messages", "--permission-prompt-tool", "stdio", "--permission-mode", mode}
	if p.Model == nil {
		p.Model = r.DefaultModel
	}
	if p.Model != nil {
		args = append(args, "--model", *p.Model)
	}
	if p.Effort != nil {
		args = append(args, "--effort", string(*p.Effort))
	}
	if p.Agent != nil {
		args = append(args, "--agent", *p.Agent)
	}
	if p.Resume != nil {
		args = append(args, "--resume", *p.Resume)
	}
	for _, dir := range p.AddDirs {
		args = append(args, "--add-dir", dir)
	}
	if p.ToolEndpoint != nil {
		args = append(args, "--mcp-config", string(raw(obj{"mcpServers": obj{"calin": obj{"type": "http", "url": p.ToolEndpoint}}})))
	}
	if p.SystemPrompt != nil && *p.SystemPrompt != "" {
		args = append(args, "--append-system-prompt", *p.SystemPrompt)
	}
	if l.BashChars > 0 {
		args = append(args, "--settings", string(raw(obj{"bashOutputMaxChars": l.BashChars})))
	}
	var env []string
	if !p.Advisor {
		env = append(env, noAdvisor+"=1")
	}
	if l.MCPTokens > 0 {
		env = append(env, fmt.Sprint("MAX_MCP_OUTPUT_TOKENS=", l.MCPTokens))
	}
	return args, append(env, p.Env...)
}

type OutputLimits struct {
	BashChars, MCPTokens uint32
	ConfigDir            string
}

func DefaultOutputLimits() OutputLimits { return OutputLimits{BashChars: 16000, MCPTokens: 10000} }

func ClaudeConfigDir() string {
	if dir := os.Getenv("CLAUDE_CONFIG_DIR"); dir != "" {
		return dir
	}
	if dir, err := os.UserHomeDir(); err == nil {
		return filepath.Join(dir, ".claude")
	}
	return ""
}

func limitEnv(key string, fallback uint32) uint32 {
	s := os.Getenv(key)
	if s == "" {
		return fallback
	}
	n, err := strconv.ParseUint(strings.TrimSpace(s), 10, 32)
	if err != nil {
		slog.Warn("not a number of 0 or more; the default applies", "variable", key)
		return fallback
	}
	return uint32(n)
}

func outputFromEnv() OutputLimits {
	l := DefaultOutputLimits()
	l.ConfigDir = ClaudeConfigDir()
	l.BashChars = limitEnv("CALIN_BASH_OUTPUT_CHARS", l.BashChars)
	if l.BashChars != 0 {
		l.BashChars = max(4000, min(128000, l.BashChars))
	}
	l.MCPTokens = limitEnv("CALIN_MCP_OUTPUT_TOKENS", l.MCPTokens)
	if os.Getenv("BASH_MAX_OUTPUT_LENGTH") != "" {
		l.BashChars = 0
	}
	if os.Getenv("MAX_MCP_OUTPUT_TOKENS") != "" {
		l.MCPTokens = 0
	}
	return l
}

func (l OutputLimits) forStart(cwd string) OutputLimits {
	files := []string{filepath.Join(cwd, ".claude/settings.json"), filepath.Join(cwd, ".claude/settings.local.json")}
	if l.ConfigDir != "" {
		files = append(files, filepath.Join(l.ConfigDir, "settings.json"))
	}
	for _, path := range files {
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		m := object(parse(string(data)))
		env := m.child("env")
		if m.has("bashOutputMaxChars") || env.has("BASH_MAX_OUTPUT_LENGTH") {
			l.BashChars = 0
		}
		if env.has("MAX_MCP_OUTPUT_TOKENS") {
			l.MCPTokens = 0
		}
	}
	return l
}
