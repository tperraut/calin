package git

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"calin/internal/files"
	"calin/internal/process"
	"calin/internal/text"
)

// inherited is set by git for hooks and `rebase -x`. Passed on, it would point every command at
// the repository the server was started from.
var inherited = []string{
	"GIT_DIR",
	"GIT_WORK_TREE",
	"GIT_INDEX_FILE",
	"GIT_COMMON_DIR",
	"GIT_OBJECT_DIRECTORY",
	"GIT_NAMESPACE",
	"GIT_PREFIX",
}

func workDir(dir string) (string, error) {
	real, err := files.Canonicalize(dir)
	if err != nil {
		return "", fsError(dir, err)
	}
	if !isDir(real) {
		return "", &NotARepositoryError{real, "not a directory"}
	}
	return real, nil
}

func isDir(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

type command struct {
	ctx   context.Context
	dir   string
	args  []string
	shown string
	env   []string
	input []byte

	searchParents bool
}

func readGit(ctx context.Context, dir string, args ...string) *command {
	return newGit(ctx, dir, args...).setEnv("GIT_OPTIONAL_LOCKS", "0")
}

func writeGit(op operation, dir string, args ...string) *command {
	return newGit(op.Context, dir, args...)
}

func newGit(ctx context.Context, dir string, args ...string) *command {
	c := &command{ctx: ctx, dir: dir, shown: "git"}
	return c.arg(args...)
}

func (c *command) arg(args ...string) *command {
	for _, arg := range args {
		c.argShownAs(arg, arg)
	}
	return c
}

func (c *command) argShownAs(arg, shown string) *command {
	c.args = append(c.args, arg)
	c.shown += " " + shown
	return c
}

func (c *command) setEnv(name, value string) *command {
	c.env = append(c.env, name+"="+value)
	return c
}

// literalPathspecs makes git take path arguments as they are. Without it a name such as `*.txt`
// is a glob and `:(top)x` is pathspec magic. Some commands (`check-ignore`) refuse to run with it.
func (c *command) literalPathspecs() *command {
	return c.setEnv("GIT_LITERAL_PATHSPECS", "1")
}

func (c *command) discoverParents() *command {
	c.searchParents = true
	return c
}

func (c *command) stdin(input []byte) *command {
	c.input = input
	return c
}

func (c *command) build() *exec.Cmd {
	cmd := exec.Command("git", slices.Concat([]string{"--no-pager", "-c", "core.quotepath=off"}, c.args)...)
	cmd.Dir = c.dir
	env := process.Environ(inherited...)
	if c.searchParents {
		env = process.Environ(slices.Concat(inherited, []string{"GIT_CEILING_DIRECTORIES"})...)
	} else if parent := filepath.Dir(c.dir); parent != c.dir {
		// Without a ceiling, a directory that stopped being a repository would silently answer
		// for whatever repository happens to contain it.
		env = append(env, "GIT_CEILING_DIRECTORIES="+parent)
	}
	env = append(env, "GIT_TERMINAL_PROMPT=0", "GIT_PAGER=cat", "LC_ALL=C")
	cmd.Env = append(env, c.env...)
	return cmd
}

func (c *command) exec() (*finished, error) {
	return c.finish(process.Run(c.ctx, c.build(), process.Options{Stdin: c.input, LeaveRunning: true}))
}

func (c *command) execWithin(limit time.Duration) (*finished, error) {
	result, err := process.Run(c.ctx, c.build(), process.Options{})
	if errors.Is(err, context.DeadlineExceeded) {
		return nil, &CommandError{c.shown, "timed out after " + howLong(limit)}
	}
	return c.finish(result, err)
}

func (c *command) finish(result process.Result, err error) (*finished, error) {
	if err != nil {
		return nil, &IOError{"running `" + c.shown + "`", err}
	}
	stderr := strings.TrimSpace(text.Lossy(result.Stderr))
	if !result.Status.Success() && strings.Contains(stderr, "not a git repository") {
		return nil, &NotARepositoryError{c.dir, "no git repository here"}
	}
	return &finished{result.Status, result.Stdout, stderr, c.shown}, nil
}

func (c *command) run() ([]byte, error) {
	done, err := c.exec()
	if err != nil {
		return nil, err
	}
	return done.stdout, done.succeeded()
}

func (c *command) runWithin(limit time.Duration) ([]byte, error) {
	done, err := c.execWithin(limit)
	if err != nil {
		return nil, err
	}
	return done.stdout, done.succeeded()
}

func (c *command) text() (string, error) {
	stdout, err := c.run()
	return withoutNewline(stdout), err
}

func (c *command) probe() (answer string, ok bool, err error) {
	done, err := c.exec()
	if err != nil {
		return "", false, err
	}
	switch code, exited := done.status.Code(); {
	case exited && code == 0:
		return withoutNewline(done.stdout), true, nil
	case exited && code == 1:
		return "", false, nil
	}
	return "", false, done.failure()
}

func withoutNewline(stdout []byte) string {
	return strings.TrimSuffix(text.Lossy(stdout), "\n")
}

func noSSHPrompt(c *command) *command {
	if _, set := os.LookupEnv("GIT_SSH_COMMAND"); set {
		return c
	}
	return c.setEnv("GIT_SSH_COMMAND", "ssh -oBatchMode=yes")
}

type finished struct {
	status process.Status
	stdout []byte
	stderr string
	shown  string
}

func (f *finished) succeeded() error {
	if f.status.Success() {
		return nil
	}
	return f.failure()
}

func (f *finished) failure() error {
	return &CommandError{f.shown, failureWords(f.status, f.stderr)}
}

func failureWords(status process.Status, stderr string) string {
	if stderr == "" {
		return status.String()
	}
	return stderr
}

func howLong(limit time.Duration) string {
	if limit >= time.Second && limit%time.Second < time.Millisecond {
		return fmt.Sprintf("%d seconds", limit/time.Second)
	}
	return fmt.Sprintf("%d ms", limit.Milliseconds())
}

func resolveCommit(ctx context.Context, dir, rev string) (string, error) {
	commit, _, err := readGit(ctx, dir, "rev-parse", "--verify", "--quiet", "--end-of-options", rev+"^{commit}").probe()
	return commit, err
}

func requireCommit(ctx context.Context, dir, rev string) (string, error) {
	commit, err := resolveCommit(ctx, dir, rev)
	if err == nil && commit == "" {
		err = &NotFoundError{"commit " + rev}
	}
	return commit, err
}
