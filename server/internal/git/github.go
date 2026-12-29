package git

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os/exec"
	"strings"
	"time"

	"calin/internal/process"
	"calin/internal/text"
)

const (
	githubTimeout = 60 * time.Second

	statusTimeout = 10 * time.Second
)

// GitHub is how to run the `gh` CLI. It brings the user's login, so Calin holds no token.
type GitHub struct {
	program string
	timeout time.Duration
}

// NewGitHub runs program, `gh` on PATH when it is empty.
func NewGitHub(program string) GitHub {
	if program == "" {
		program = "gh"
	}
	return GitHub{program, githubTimeout}
}

func (g GitHub) WithTimeout(timeout time.Duration) GitHub {
	g.timeout = timeout
	return g
}

// Status is "" when pull requests can be opened from this machine, else a short reason for a
// person: `gh` is missing, or nobody is signed in.
func (g GitHub) Status(ctx context.Context) (problem string) {
	quick := g.WithTimeout(min(g.timeout, statusTimeout))
	// `--active`: an old login that went stale next to the one in use must not count against it.
	ran, err := quick.run(ctx, "", nil, "auth", "status", "--active")
	if err == nil && strings.Contains(ran.stderr, "unknown flag") {
		// A `gh` from before accounts could be switched.
		ran, err = quick.run(ctx, "", nil, "auth", "status")
	}
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return fmt.Sprintf("`%s auth status` did not answer within %d seconds", g.program, quick.timeout/time.Second)
	case errors.Is(err, fs.ErrNotExist), errors.Is(err, exec.ErrNotFound):
		return "the GitHub CLI (`" + g.program + "`) was not found on this machine"
	case err != nil:
		return "the GitHub CLI (`" + g.program + "`) cannot be run: " + text.OSError(err)
	case !ran.status.Success():
		return "the GitHub CLI is not signed in: run `" + g.program + " auth login` on this machine"
	}
	return ""
}

// Viewer is the login `gh` is signed in as: what "mine" means on a list.
func (g GitHub) Viewer(ctx context.Context) (string, error) {
	out, err := g.ghAnywhere(ctx, "api user", "api", "user", "--jq=.login")
	return strings.TrimSpace(out), err
}

type ghRan struct {
	status process.Status
	stdout string
	stderr string
}

func (g GitHub) gh(ctx context.Context, dir, what string, args ...string) (string, error) {
	return g.inClone(ctx, dir, what, nil, args...)
}

// send runs a command that changes something on GitHub.
func (g GitHub) send(op operation, dir, what string, stdin []byte, args ...string) (string, error) {
	return g.inClone(op, dir, what, stdin, args...)
}

func (g GitHub) inClone(ctx context.Context, dir, what string, stdin []byte, args ...string) (string, error) {
	dir, err := workDir(dir)
	if err != nil {
		return "", err
	}
	return g.succeeded(what)(g.run(ctx, dir, stdin, args...))
}

func (g GitHub) ghAnywhere(ctx context.Context, what string, args ...string) (string, error) {
	return g.succeeded(what)(g.run(ctx, "", nil, args...))
}

func (g GitHub) succeeded(what string) func(ghRan, error) (string, error) {
	return func(ran ghRan, err error) (string, error) {
		command := g.program + " " + what
		switch {
		case errors.Is(err, context.DeadlineExceeded):
			return "", &CommandError{command, fmt.Sprintf("no answer within %d seconds", g.timeout/time.Second)}
		case err != nil:
			return "", &IOError{"running `" + command + "`", err}
		case !ran.status.Success():
			return "", &CommandError{command, failureWords(ran.status, ran.stderr)}
		}
		return ran.stdout, nil
	}
}

func (g GitHub) run(ctx context.Context, dir string, stdin []byte, args ...string) (ghRan, error) {
	ran, err := g.runBytes(ctx, dir, process.Options{Stdin: stdin}, args...)
	return ghRan{ran.Status, text.Lossy(ran.Stdout), strings.TrimSpace(text.Lossy(ran.Stderr))}, err
}

func (g GitHub) runBytes(ctx context.Context, dir string, options process.Options, args ...string) (process.Result, error) {
	ctx, cancel := context.WithTimeout(ctx, g.timeout)
	defer cancel()
	cmd := exec.Command(g.program, args...)
	cmd.Dir = dir
	// `gh` runs git to find the repository, which must be dir's.
	cmd.Env = append(process.Environ(inherited...),
		"GH_PROMPT_DISABLED=1", "GH_NO_UPDATE_NOTIFIER=1", "NO_COLOR=1", "GIT_TERMINAL_PROMPT=0")
	return process.Run(ctx, cmd, options)
}
