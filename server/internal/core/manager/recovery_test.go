package manager

import (
	"strings"
	"testing"

	"calin/internal/agents"
	"calin/internal/core"
	"calin/internal/core/store"
	"calin/internal/proto"
)

// broughtBack archives and unarchives the session, then sends it on: what its lead is told.
func (f *fixture) broughtBack(id string) string {
	f.t.Helper()
	check(f.t, f.m.SetArchived(f.ctx, id, true))
	check(f.t, f.m.SetArchived(f.ctx, id, false))
	f.send(id, "go on")
	return f.agent().params.Prompt
}

func TestALeadUnarchivedWithoutAConversationIsToldWhereTheWorkStood(t *testing.T) {
	f := newFixture(t)
	id, first := f.puppet("Fix the parser without dependencies")
	first.event(t, idleText("summary", "Updated parser and tested Unicode"))
	first.emit(t, agents.TurnEnded{})
	f.until(id, 0, proto.SessionStatusReview)
	f = f.restart(options{})

	prompt := f.broughtBack(id)
	wantParts(t, prompt, "Fix the parser without dependencies", "Updated parser and tested Unicode", "go on")
	equal(t, strings.Contains(prompt, noHandoff), false)
}

func TestALeadUnarchivedWithNothingOnRecordIsGivenTheTaskAndToldToReview(t *testing.T) {
	f := newFixture(t)
	id, first := f.puppet("Fix the parser without dependencies")
	first.emit(t, exitedWith("lost"))
	f.until(id, 0, proto.SessionStatusFailed)

	prompt := f.broughtBack(id)
	wantParts(t, prompt, noHandoff+originalTask, "Fix the parser without dependencies", "go on")
}

func TestTheHomeRepoIsReadWhenItIsChosenAndOnEachRefresh(t *testing.T) {
	f := newFixture(t)
	home := gitRepo(t, t.TempDir(), "home")
	writeFile(t, home, ".calin/repos.yaml", "repos:\n  far: { url: git@github.com:you/far.git }\nsets:\n  all: [far]\n")
	writeFile(t, home, ".calin/workflows/broken.yaml", "version: 1\nname: Broken\n")
	writeFile(t, home, ".claude/skills/lint/SKILL.md", "---\nname: lint\ndescription: Lints\n---\nLint it.\n")
	stored, err := f.m.ModifySettings(f.ctx, func(settings *proto.Settings) { settings.HomeRepo = &home })
	check(t, err)
	equal(t, stored.HomeRepo, &home)
	equal(t, f.m.Settings().HomeRepo, &home)
	equal(t, f.m.RepoSets()[0].Name, "all")
	workflows := f.m.Workflows()
	equal(t, []string{workflows[0].ID, workflows[1].ID}, []string{"quick", "broken"})
	equal(t, workflows[1].Problem != nil, true)

	entry := f.m.Catalog()[0]
	equal(t, entry.Name, "lint")
	file, err := f.m.CatalogFile(entry.Kind, entry.Name, entry.Source)
	check(t, err)
	contains(t, file.Text, "Lint it.")
	_, err = f.m.CatalogFile(entry.Kind, "nosuch", entry.Source)
	refused(t, err, core.Missing, "")

	writeFile(t, home, ".calin/repos.yaml", "repos:\n  near: { url: git@github.com:you/near.git }\n")
	repos, err := f.m.RefreshRepos(f.ctx)
	check(t, err)
	equal(t, repoCalled(t, repos, "near").Available, false)
	equal(t, len(f.m.RepoSets()), 0)
	refused(t, f.m.CloneRepo(f.ctx, unknownID), core.Missing, "")
}

func TestAnUploadTakenBackCannotBeSent(t *testing.T) {
	f := newFixture(t)
	id, _ := f.puppet("look")
	upload, err := f.m.StageAttachment("note.txt", []byte("a note"))
	check(t, err)
	check(t, f.m.UnstageAttachment(upload.ID))
	_, err = f.m.SendMessage(f.ctx, id, "see", []string{upload.ID}, nil)
	refused(t, err, core.Invalid, "")
}

func TestTheUsageOfASessionNamesItsRoles(t *testing.T) {
	f := newFixture(t)
	id := f.session("work", "")
	f.until(id, 0, proto.SessionStatusReview)
	usage, err := f.m.SessionUsage(f.ctx, id, nil, nil, store.UsageFilter{})
	check(t, err)
	equal(t, usage.Totals.CostUSD > 0, true)
	equal(t, len(usage.Roles) > 0, true)
	_, err = f.m.SessionUsage(f.ctx, unknownID, nil, nil, store.UsageFilter{})
	refused(t, err, core.NotFound, "")
}

func TestASessionStartedFromIssuesHasTheirReposFirstAndAPrompt(t *testing.T) {
	repo := func(id string) proto.AttachRepoRequest { return proto.AttachRepoRequest{RepoID: id} }
	from := []proto.FromIssue{{RepoID: "web"}, {RepoID: "api"}, {RepoID: "docs"}}
	equal(t, withFirst([]proto.AttachRepoRequest{repo("cli"), repo("api")}, from),
		[]proto.AttachRepoRequest{repo("web"), repo("docs"), repo("cli"), repo("api")})
	one, two := proto.IssueRef{Number: 3, Title: "Crash"}, proto.IssueRef{Number: 5, Title: "Slow"}
	equal(t, workOn([]proto.IssueRef{one}), "Work on issue #3: Crash")
	equal(t, workOn([]proto.IssueRef{one, two}), "Work on issues #3: Crash, #5: Slow")
}
