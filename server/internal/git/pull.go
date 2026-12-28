package git

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"calin/internal/text"
)

const (
	// What is left of git's own words in an outcome: a conflict can name hundreds of files.
	pullMessageLines = 6
	pullMessageChars = 600

	// rebaseAbortLimit is how long undoing a stopped rebase may take; it is local work.
	rebaseAbortLimit = 30 * time.Second
)

// inProgress is work the user started in the checkout, which a pull must never get into.
var inProgress = []struct{ file, what string }{
	{"rebase-merge", "a rebase"},
	{"rebase-apply", "a rebase"},
	{"MERGE_HEAD", "a merge"},
	{"CHERRY_PICK_HEAD", "a cherry-pick"},
	{"REVERT_HEAD", "a revert"},
}

// PullKind is how a pull ended.
type PullKind int

const (
	// UpToDate is a remote that had nothing new.
	UpToDate PullKind = iota

	// Pulled is new commits that came in; local ones were replayed on top, uncommitted changes
	// are back in place.
	Pulled

	// NothingToPull is a checkout with nothing to pull from: not a repository, a detached `HEAD`,
	// no upstream branch, work of the user's in progress.
	NothingToPull

	// PullConflict is a pull that could not be finished without the user. Either a rebase stopped
	// and was aborted, so the checkout is as it was; or the uncommitted changes did not fit what
	// came in, and the message says they are kept in the stash.
	PullConflict

	// PullFailed is a remote that is offline or refused, a pull that timed out, or git that failed
	// otherwise.
	PullFailed
)

// PullOutcome is a pull, and where `HEAD` is after it.
type PullOutcome struct {
	Kind PullKind

	// Message says why, for [NothingToPull], [PullConflict] and [PullFailed].
	Message string

	// Head is the short hash `HEAD` is on after the attempt.
	Head *string

	// Moved is true when `HEAD` is on another commit than before the attempt.
	Moved bool
}

type pullEnd struct {
	kind    PullKind
	message string
}

// PullHome runs `git pull --rebase --autostash` in the home repo dir, killed with what it started
// at limit (workspace spec, section 8). Uncommitted changes are set aside and put back by git,
// local commits are replayed on the remote's, untracked files stay. Every way it can end is an
// outcome. Nothing is asked of a terminal and no editor opens.
//
// It changes a checkout Calin does not own, so it never discards anything: no reset, no forced
// checkout, no clean, no dropped stash.
func PullHome(ctx context.Context, dir string, limit time.Duration) PullOutcome {
	dir, err := workDir(dir)
	if err != nil {
		end := pullFailure(err)
		return PullOutcome{Kind: end.kind, Message: end.message}
	}
	// What cannot be resolved counts as no commit; the attempt meets the same error and tells it.
	before, _ := resolveCommit(ctx, dir, "HEAD")
	end, err := pull(ctx, dir, limit, before)
	if err != nil {
		end = pullFailure(err)
	}
	ctx = context.WithoutCancel(ctx)
	after, _ := resolveCommit(ctx, dir, "HEAD")
	head, _, _ := readGit(dir, "rev-parse", "--short", "--verify", "--quiet", "HEAD").probe(ctx)
	return PullOutcome{end.kind, end.message, present(head), before != after}
}

func pullFailure(err error) pullEnd {
	if _, is := errors.AsType[*NotARepositoryError](err); is {
		return pullEnd{NothingToPull, "this folder is not a git repository"}
	}
	return pullEnd{PullFailed, pullMessage(err.Error())}
}

func pull(ctx context.Context, dir string, limit time.Duration, before string) (pullEnd, error) {
	limited, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	if refused, err := cannotPull(ctx, dir, before); err != nil || refused != nil {
		if err != nil {
			return pullEnd{}, err
		}
		return *refused, nil
	}

	// `--no-edit` and the two editors: a merge message must never wait for a person.
	ran, pullErr := noSSHPrompt(writeGit(dir)).
		setEnv("GIT_EDITOR", "true").
		setEnv("GIT_MERGE_AUTOEDIT", "no").
		arg("-c", "core.editor=true", "pull", "--rebase", "--autostash", "--no-edit").
		execWithin(limited, limit)

	// A pull that was killed may stop anywhere, so look whatever the end, and whoever gave up.
	ctx = context.WithoutCancel(ctx)
	stopped, err := rebaseInProgress(ctx, dir)
	if err != nil {
		return pullEnd{}, err
	}
	if stopped {
		if err := abortRebase(ctx, dir); err != nil {
			return pullEnd{}, err
		}
		if pullErr != nil {
			return pullEnd{PullFailed, pullMessage(pullErr.Error() + "; the rebase was aborted")}, nil
		}
		return pullEnd{PullConflict, "The rebase stopped and was aborted, so nothing changed here. " + saidBy(ran)}, nil
	}
	if pullErr != nil {
		return pullEnd{}, pullErr
	}
	if !ran.status.Success() {
		return pullEnd{PullFailed, saidBy(ran)}, nil
	}
	unmerged, err := hasUnmerged(ctx, dir)
	if err != nil {
		return pullEnd{}, err
	}
	if unmerged {
		return pullEnd{PullConflict, "Pulled, but your uncommitted changes do not fit what came in. They are " +
			"kept in the stash (git stash list); the working files hold conflict " +
			"markers until you resolve them."}, nil
	}
	after, err := resolveCommit(ctx, dir, "HEAD")
	if after != before {
		return pullEnd{kind: Pulled}, err
	}
	return pullEnd{kind: UpToDate}, err
}

// cannotPull is the outcome of a checkout that a pull must not touch, nil when it may.
func cannotPull(ctx context.Context, dir, before string) (*pullEnd, error) {
	nothing := func(reason string) (*pullEnd, error) { return &pullEnd{NothingToPull, reason}, nil }
	if before == "" {
		return nothing("the repository has no commits yet")
	}
	branch, err := checkedOutBranch(ctx, dir)
	if err != nil {
		return nil, err
	}
	if branch == "" {
		return nothing("HEAD is detached")
	}
	for _, work := range inProgress {
		if started, err := gitPathExists(ctx, dir, work.file); err != nil {
			return nil, err
		} else if started {
			return nothing(work.what + " is in progress here")
		}
	}
	if unmerged, err := hasUnmerged(ctx, dir); err != nil {
		return nil, err
	} else if unmerged {
		return &pullEnd{PullConflict, "An earlier pull left conflicts in the working files. " +
			"Resolve them; pulling goes on after that."}, nil
	}
	upstream, err := readGit(dir, "for-each-ref", "--format=%(upstream)", "refs/heads/"+branch).text(ctx)
	if err != nil {
		return nil, err
	}
	if upstream == "" {
		return nothing("the branch " + branch + " has no upstream branch")
	}
	return nil, nil
}

func hasUnmerged(ctx context.Context, dir string) (bool, error) {
	unmerged, err := readGit(dir, "ls-files", "--unmerged").text(ctx)
	return unmerged != "", err
}

func rebaseInProgress(ctx context.Context, dir string) (bool, error) {
	if started, err := gitPathExists(ctx, dir, "rebase-merge"); err != nil || started {
		return started, err
	}
	return gitPathExists(ctx, dir, "rebase-apply")
}

// gitPathExists looks for name inside the git directory, which is elsewhere in a linked work tree.
func gitPathExists(ctx context.Context, dir, name string) (bool, error) {
	path, err := readGit(dir, "rev-parse", "--git-path", name).text(ctx)
	if err != nil {
		return false, err
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(dir, path)
	}
	_, err = os.Stat(path)
	return err == nil, nil
}

// abortRebase puts the checkout back as it was before the pull: git also applies the autostash
// again as it ends the rebase.
func abortRebase(ctx context.Context, dir string) error {
	limited, cancel := context.WithTimeout(ctx, rebaseAbortLimit)
	defer cancel()
	done, err := writeGit(dir, "rebase", "--abort").execWithin(limited, rebaseAbortLimit)
	if err != nil {
		return err
	}
	return done.succeeded()
}

// saidBy is what a finished command said: git writes a conflict list to its standard output and
// an error to its standard error.
func saidBy(done *finished) string {
	var words []string
	for _, line := range append(lines(done.stderr), lines(strings.TrimSpace(text.Lossy(done.stdout)))...) {
		if !isNoise(line) {
			words = append(words, line)
		}
	}
	said := strings.Join(words, "\n")
	if strings.TrimSpace(said) == "" {
		said = done.status.String()
	}
	return pullMessage(said)
}

// isNoise is true for progress and hints, which would fill the few lines that are kept.
func isNoise(line string) bool {
	start := strings.TrimLeftFunc(line, unicode.IsSpace)
	for _, noise := range []string{"hint:", "From ", "Rebasing", "Auto-merging"} {
		if strings.HasPrefix(start, noise) {
			return true
		}
	}
	return strings.Contains(line, " -> ")
}

// withoutCredentials is s without the user and password of the addresses in it
// (`https://user:token@host/…` → `https://host/…`): git repeats the remote's address in its
// errors, and the message goes to the app.
func withoutCredentials(s string) string {
	var out strings.Builder
	for {
		before, after, found := strings.Cut(s, "://")
		out.WriteString(before)
		if !found {
			return out.String()
		}
		out.WriteString("://")
		// The user info ends at the last `@` of the authority, which ends at `/`, a quote or a space.
		authority := strings.IndexFunc(after, func(r rune) bool {
			return strings.ContainsRune(`/'"`, r) || unicode.IsSpace(r)
		})
		if authority < 0 {
			authority = len(after)
		}
		s = after[strings.LastIndexByte(after[:authority], '@')+1:]
	}
}

// pullMessage is the first lines of s, one line each, at most a few hundred characters, with no
// credentials.
func pullMessage(s string) string {
	var kept []string
	for _, line := range lines(withoutCredentials(s)) {
		if line = strings.TrimSpace(line); line != "" {
			kept = append(kept, line)
		}
	}
	said := strings.Join(kept[:min(len(kept), pullMessageLines)], "\n")
	if utf8.RuneCountInString(said) > pullMessageChars {
		return string([]rune(said)[:pullMessageChars]) + "…"
	}
	if len(kept) > pullMessageLines {
		said += "\n…"
	}
	return said
}
