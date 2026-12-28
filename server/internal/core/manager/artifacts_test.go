package manager

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"calin/internal/core"
	"calin/internal/proto"
)

// dispatchChild has the session's agent dispatch a child on its repos, and gives the child's agent.
func (s *onAPI) dispatchChild(title, brief string) (proto.Session, *puppetAgent) {
	s.t.Helper()
	lead := core.AgentRef{SessionID: s.id, AgentID: s.agent.params.AgentID}
	dispatched, err := s.m.AgentDispatch(s.ctx, lead, title, brief, nil, ChildSpec{})
	check(s.t, err)
	return dispatched.Session, s.agentOf(dispatched.Session.ID)
}

// wantToldAndOpen checks what every start owes the agent about its artifacts folder.
func (a *puppetAgent) wantToldAndOpen(t *testing.T, folder string) {
	t.Helper()
	found, err := os.Stat(folder)
	check(t, err)
	equal(t, found.IsDir(), true)
	equal(t, a.params.Env, []string{"CALIN_ARTIFACTS_DIR=" + folder})
	equal(t, a.params.AddDirs[len(a.params.AddDirs)-1], folder)
	wantIn(t, *a.params.SystemPrompt, folder)
}

func (f *fixture) artifacts(id string) []proto.Artifact {
	f.t.Helper()
	listed, err := f.m.Artifacts(f.ctx, id)
	check(f.t, err)
	return listed
}

// wantListedAndOpened writes a report where the agent was told to, then finds and opens it.
func (f *fixture) wantListedAndOpened(id, folder string) {
	f.t.Helper()
	writeFile(f.t, folder, "report.md", "# Findings")
	listed := f.artifacts(id)
	equal(f.t, len(listed), 1)
	equal(f.t, listed[0].Path, "artifacts/report.md")
	equal(f.t, listed[0].ForUser, true)
	equal(f.t, listed[0].SessionRepoID, (*string)(nil))
	_, data, err := f.m.ArtifactFile(f.ctx, listed[0].SessionID, nil, listed[0].Path)
	check(f.t, err)
	equal(f.t, string(data), "# Findings")
}

// reporting is a session that writes a report, its agent started, with `api` attached in repoMode
// unless that is empty.
type reporting struct {
	*fixture
	id     string
	agent  *puppetAgent
	folder string
}

func startReporting(t *testing.T, repoMode proto.RepoMode, mode proto.PermissionMode) *reporting {
	f := newFixture(t)
	wanted := requestIn(mode, "write a report", "puppet")
	if repoMode != "" {
		wanted.Repos = []proto.AttachRepoRequest{attachIn(f.register(t.TempDir(), "api"), repoMode)}
	}
	id := f.create(wanted).Session.ID
	return &reporting{fixture: f, id: id, agent: f.agent(), folder: core.NewHome(f.dir).ArtifactsDir(id)}
}

func (r *reporting) report() string { return filepath.Join(r.folder, "report.md") }

func TestASessionWithOrWithoutARepoHasItsFolderAtEveryStart(t *testing.T) {
	for _, repoMode := range []proto.RepoMode{"", proto.RepoModeWrite} {
		r := startReporting(t, repoMode, proto.PermissionModeAcceptEdits)
		r.agent.wantToldAndOpen(t, r.folder)
		r.wantListedAndOpened(r.id, r.folder)

		r.settleTurn(r.agent)
		r.exitAgent(r.agent)
		check(t, os.RemoveAll(r.folder))
		r.send(r.id, "again")
		r.fixture.agent().wantToldAndOpen(t, r.folder)
	}
}

func TestAChildSessionHasAFolderOfItsOwn(t *testing.T) {
	s := startOnAPI(t, proto.PermissionModeAutonomous)
	child, agent := s.dispatchChild("Report", "Write it.")
	home := core.NewHome(s.dir)
	folder := home.ArtifactsDir(child.ID)
	equal(t, folder == home.ArtifactsDir(s.id), false)
	s.agent.wantToldAndOpen(t, home.ArtifactsDir(s.id))
	agent.wantToldAndOpen(t, folder)
	s.wantListedAndOpened(s.id, folder)
}

func TestAnAgentInAReadOnlyRepoWritesThereUnaskedWhenTheSessionAcceptsEdits(t *testing.T) {
	r := startReporting(t, proto.RepoModeRead, proto.PermissionModeAcceptEdits)
	equal(t, r.agent.params.PermissionMode, proto.PermissionModeAsk)
	r.agent.emit(t, fileAccessAsk("w1", true, r.report()))
	r.agent.wantInput(t, allowedOpening("w1"))
}

func TestASessionThatAsksAboutEditsAsksAboutTheseToo(t *testing.T) {
	r := startReporting(t, "", proto.PermissionModeAsk)
	r.agent.emit(t, fileAccessAsk("w1", true, r.report()))
	r.until(r.id, 0, proto.SessionStatusWaiting)
}

func TestALinkInPlaceOfTheFolderOrTheWorkFolderIsNotOpenedToTheAgent(t *testing.T) {
	for _, up := range []string{".", ".."} {
		r := startReporting(t, proto.RepoModeWrite, proto.PermissionModeAcceptEdits)
		r.settleTurn(r.agent)
		r.exitAgent(r.agent)
		elsewhere := t.TempDir()
		replaced := filepath.Join(r.folder, up)
		check(t, os.RemoveAll(replaced))
		check(t, os.Symlink(elsewhere, replaced))

		r.send(r.id, "again")
		r.until(r.id, 0, proto.SessionStatusFailed)
		r.wantNoStart()
		found, err := os.ReadDir(elsewhere)
		check(t, err)
		equal(t, len(found), 0)
	}
}

func TestALinkInPlaceOfTheWorkFolderIsNeitherListedNorRead(t *testing.T) {
	r := startReporting(t, "", proto.PermissionModeAcceptEdits)
	elsewhere := t.TempDir()
	writeFile(t, elsewhere, "artifacts/report.md", "secret")
	work := filepath.Dir(r.folder)
	check(t, os.RemoveAll(work))
	check(t, os.Symlink(elsewhere, work))

	equal(t, r.artifacts(r.id), []proto.Artifact{})
	_, _, err := r.m.ArtifactFile(r.ctx, r.id, nil, "artifacts/report.md")
	refused(t, err, core.Conflict, "")
}

func TestOtherFilesOfAnySessionNeverDisplaceAFileForTheUser(t *testing.T) {
	s := startOnAPI(t, proto.PermissionModeAutonomous)
	child, _ := s.dispatchChild("Report", "Write it.")
	home := core.NewHome(s.dir)
	// Every other file is newer than the reports.
	later := time.Now().Add(time.Minute)
	writeAt := func(dir, name string, at time.Time) {
		t.Helper()
		writeFile(t, dir, name, "x")
		check(t, os.Chtimes(filepath.Join(dir, name), at, at))
	}
	for _, id := range []string{s.id, child.ID} {
		writeFile(t, home.ArtifactsDir(id), "report.md", "# Findings")
		for n := range 200 {
			writeAt(filepath.Join(home.WorkDir(id), "scratch"), fmt.Sprintf("%d.md", n), later)
		}
	}
	writeAt(s.get(child.ID).Repos[0].Path, "artifacts/doc.md", later.Add(time.Minute))

	listed := s.artifacts(s.id)
	var mine []string
	for _, one := range listed {
		if one.ForUser {
			mine = append(mine, one.SessionID+" "+one.Path)
		}
	}
	slices.Sort(mine)
	expected := []string{s.id + " artifacts/report.md", child.ID + " artifacts/report.md"}
	slices.Sort(expected)
	equal(t, mine, expected)
	equal(t, len(listed), 202)
	newestFirst := slices.IsSortedFunc(listed, func(a, b proto.Artifact) int { return int(b.Modified - a.Modified) })
	equal(t, newestFirst, true)
	doc := slices.IndexFunc(listed, func(one proto.Artifact) bool { return one.Path == "artifacts/doc.md" })
	equal(t, doc >= 0 && !listed[doc].ForUser, true)
}
