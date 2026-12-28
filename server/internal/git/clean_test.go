package git

import (
	"testing"
	"time"
)

// ampleLimit is for commands a test expects to end by themselves.
const ampleLimit = 30 * time.Second

func TestCleanThatDeletesATrackedFileSaysSoAndNothingIsRestored(t *testing.T) {
	t.Parallel()
	repo := newSandbox(t).repo("web")
	write(t, repo, ".gitignore", "node_modules/\n")
	write(t, repo, "yarn.lock", "lock\n")
	write(t, repo, "already.txt", "one\n")
	commitAll(t, repo, "lock")
	write(t, repo, "node_modules/a.js", "x")
	// Changed before the clean ran: not the clean's doing.
	write(t, repo, "already.txt", "two\n")

	ran := must(RunClean(t.Context(), repo, "rm yarn.lock && rm -rf node_modules", ampleLimit))(t)

	isTrue(t, ran.Succeeded(), ran)
	equal(t, ran.ChangedTracked, []string{"yarn.lock"})
	isTrue(t, !exists(repo, "yarn.lock") && !exists(repo, "node_modules"))
}

func TestCleanThatTouchesOnlyIgnoredFilesChangesNothingTracked(t *testing.T) {
	t.Parallel()
	repo := newSandbox(t).repo("api")
	write(t, repo, ".gitignore", "target/\n")
	commitAll(t, repo, "ignore")
	write(t, repo, "target/debug/app", "x")
	ran := must(RunClean(t.Context(), repo, "rm -rf target; echo done", ampleLimit))(t)
	isTrue(t, ran.Succeeded(), ran)
	equal(t, ran.Output, "done\n")
	equal(t, len(ran.ChangedTracked), 0)
}

func TestFailingOrSlowCleanEndsAsSuch(t *testing.T) {
	t.Parallel()
	repo := newSandbox(t).repo("api")
	failed := must(RunClean(t.Context(), repo, "exit 4", ampleLimit))(t)
	equal(t, failed.End, Exited)
	equal(t, failed.Status.String(), "exit status: 4")
	slow := must(RunClean(t.Context(), repo, "sleep 60", 200*time.Millisecond))(t)
	equal(t, slow.End, TimedOut)
}
