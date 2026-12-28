package manager

import (
	"testing"

	"calin/internal/core"
	"calin/internal/proto"
)

func TestWhatIsNotPortedYetIsRefusedByNameAndLeavesNoTask(t *testing.T) {
	f := newFixture(t)
	repo := f.register(t.TempDir(), "api")
	fromIssue := request("fix it", "puppet")
	fromIssue.Issue = &proto.FromIssue{RepoID: repo.ID, Number: 1}
	_, err := f.m.CreateSession(f.ctx, fromIssue)
	refused(t, err, core.Conflict, "starting from an issue is not ported to the Go server yet")
	sessions, err := f.m.List(f.ctx)
	check(t, err)
	equal(t, len(sessions), 0)
	f.wantNoStart()
	// It does not hold the repo it named.
	check(t, f.m.RemoveRepo(f.ctx, repo.ID))
}
