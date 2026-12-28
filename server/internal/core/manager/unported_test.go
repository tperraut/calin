package manager

import (
	"testing"

	"calin/internal/core"
	"calin/internal/proto"
)

func TestWhatIsNotPortedYetIsRefusedByNameAndLeavesNoTask(t *testing.T) {
	f := newFixture(t)
	clones := t.TempDir()
	repo, home := f.register(clones, "api"), f.register(clones, "home")
	writeFile(t, home.Path, ".calin/workflows/work.yaml", `
version: 1
name: Work
nodes:
  - { id: start, type: start }
  - { id: work, type: agent, prompt: "{{task}}" }
  - { id: ok, type: end }
edges:
  - { from: start, to: work }
  - { from: work.done, to: ok }
`)
	writeFile(t, home.Path, ".calin/workflows/broken.yaml", "version: 1\nname: Broken\nnodes:\n  - { id: start, type: start }\nedges: []\n")
	settings := f.m.Settings()
	settings.HomeRepo = &home.Path
	f.configure(settings)
	fromWorkflow := request("run it", "puppet")
	fromWorkflow.Workflow = new("work")
	fromIssue := request("fix it", "puppet")
	fromIssue.Issue = &proto.FromIssue{RepoID: repo.ID, Number: 1}
	for words, wanted := range map[string]proto.CreateSessionRequest{
		"running a workflow is not ported to the Go server yet":     fromWorkflow,
		"starting from an issue is not ported to the Go server yet": fromIssue,
	} {
		_, err := f.m.CreateSession(f.ctx, wanted)
		refused(t, err, core.Conflict, words)
	}
	for _, unusable := range []string{"missing", "broken", "Work", "work.yaml"} {
		wanted := request("do it", "puppet")
		wanted.Workflow = &unusable
		_, err := f.m.CreateSession(f.ctx, wanted)
		refused(t, err, core.Invalid, "")
	}
	sessions, err := f.m.List(f.ctx)
	check(t, err)
	equal(t, len(sessions), 0)
	f.wantNoStart()
	// Neither holds the repo it named.
	check(t, f.m.RemoveRepo(f.ctx, repo.ID))
}
