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

// workDir is the canonical form of a directory git is about to run in.
func workDir(dir string) (string, error) {
	real, err := canonicalize(dir)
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

// command is one git invocation, run in dir.
type command struct {
	dir   string
	args  []string
	shown string
	env   []string
	input []byte

	searchParents bool
}

// readGit is a command that only reads. It takes no optional locks, so it never makes an
// agent's own git fail on `index.lock` in the same work tree. dir must be canonical.
func readGit(dir string, args ...string) *command {
	return writeGit(dir, args...).setEnv("GIT_OPTIONAL_LOCKS", "0")
}

// writeGit is a command that changes the repository. dir must be canonical.
func writeGit(dir string, args ...string) *command {
	c := &command{dir: dir, shown: "git"}
	return c.arg(args...)
}

func (c *command) arg(args ...string) *command {
	for _, arg := range args {
		c.argShownAs(arg, arg)
	}
	return c
}

// argShownAs adds an argument that errors and logs show as shown: the user's text is not a
// command line to repeat.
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

// discoverParents lets git look for the repository in parent directories too, so a subdirectory
// of a work tree can be told apart from a non-repository.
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

// exec runs the command and reports how it ended, whatever the exit status. Only "this is not a
// repository" is turned into an error here.
func (c *command) exec(ctx context.Context) (*finished, error) {
	return c.finish(process.Run(ctx, c.build(), process.Options{Stdin: c.input, LeaveRunning: true}))
}

// execWithin is exec for a command that may run hooks or wait on a remote: whatever it leaves
// running is killed, and a ctx past its deadline is a [CommandError] that says so. limit is what
// that error says the command was given.
func (c *command) execWithin(ctx context.Context, limit time.Duration) (*finished, error) {
	result, err := process.Run(ctx, c.build(), process.Options{})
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

// run is the standard output of a command that must succeed.
func (c *command) run(ctx context.Context) ([]byte, error) {
	done, err := c.exec(ctx)
	if err != nil {
		return nil, err
	}
	return done.stdout, done.succeeded()
}

// text is run as text, without the trailing newline.
func (c *command) text(ctx context.Context) (string, error) {
	stdout, err := c.run(ctx)
	return withoutNewline(stdout), err
}

// probe is for commands that answer "no" with exit status 1: ok is false in that case.
func (c *command) probe(ctx context.Context) (answer string, ok bool, err error) {
	done, err := c.exec(ctx)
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

// noSSHPrompt makes a command that talks to a remote fail where ssh would ask for a passphrase or
// a host key: a clone or a push nobody watches must not wait for an answer.
func noSSHPrompt(c *command) *command {
	// A user who configured their own ssh command knows what it may ask.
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

// succeeded is nil when the command exited with status 0, else its error.
func (f *finished) succeeded() error {
	if f.status.Success() {
		return nil
	}
	return f.failure()
}

func (f *finished) failure() error {
	return &CommandError{f.shown, failureWords(f.status, f.stderr)}
}

// failureWords is what an error says of a failed command: its standard error, or its exit status
// when it wrote nothing there.
func failureWords(status process.Status, stderr string) string {
	if stderr == "" {
		return status.String()
	}
	return stderr
}

// howLong is a limit as an error message says it: whole seconds, or milliseconds for the short
// ones tests use.
func howLong(limit time.Duration) string {
	if limit >= time.Second && limit%time.Second < time.Millisecond {
		return fmt.Sprintf("%d seconds", limit/time.Second)
	}
	return fmt.Sprintf("%d ms", limit.Milliseconds())
}

// resolveCommit is the commit id rev names, "" when it names no commit, which includes `HEAD` in
// a repository without commits.
func resolveCommit(ctx context.Context, dir, rev string) (string, error) {
	commit, _, err := readGit(dir, "rev-parse", "--verify", "--quiet", "--end-of-options", rev+"^{commit}").probe(ctx)
	return commit, err
}

// requireCommit is the commit rev names, or a [NotFoundError].
func requireCommit(ctx context.Context, dir, rev string) (string, error) {
	commit, err := resolveCommit(ctx, dir, rev)
	if err == nil && commit == "" {
		err = &NotFoundError{"commit " + rev}
	}
	return commit, err
}
