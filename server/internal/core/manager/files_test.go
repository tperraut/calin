package manager

import (
	"os"
	"path/filepath"
	"testing"

	"calin/internal/agents"
	"calin/internal/core"
	"calin/internal/core/workspace"
	"calin/internal/proto"
)

func completedTool(id string, kind proto.ToolKind, status proto.ItemStatus, locations ...string) proto.EventBody {
	return &proto.EventItemCompleted{Item: toolItem(id, kind, status, locations...)}
}

func (f *fixture) files(id string) workspace.Session {
	f.t.Helper()
	files, err := f.m.Files(f.ctx, id)
	check(f.t, err)
	return files
}

func (f *fixture) diff(id, sessionRepoID, path string) proto.FileDiff {
	f.t.Helper()
	diff, err := f.files(id).FileDiff(f.ctx, sessionRepoID, path, nil)
	check(f.t, err)
	return diff
}

func (f *fixture) save(id, sessionRepoID, path, text string, hash *string) (proto.FileContent, error) {
	return f.m.WriteFile(f.ctx, id, sessionRepoID, path, proto.WriteFileRequest{Text: text, ExpectedHash: hash})
}

func TestCompletedEditsBecomeFileChangesCausedByTheirToolCall(t *testing.T) {
	f := newFixture(t)
	clones := t.TempDir()
	api, web := f.register(clones, "api"), f.register(clones, "web")
	id := f.createIn("edit things", attach(api), attachIn(web, proto.RepoModeLive))
	agent := f.agent()
	detail := f.get(id)
	apiID, webID := detail.Repos[0].ID, detail.Repos[1].ID
	inAPI := func(rel string) string { return filepath.Join(agent.params.Cwd, rel) }
	done := proto.ItemStatusCompleted
	agent.event(t,
		completedTool("e1", proto.ToolKindEdit, done, inAPI("src/new.rs"), web.Path+"/docs/guide.md", "/etc/hosts"),
		completedTool("d1", proto.ToolKindDelete, done, inAPI("old.txt")),
		completedTool("m1", proto.ToolKindMove, done, inAPI("a.txt"), inAPI("deep/b.txt")),
		// None of these changed a file.
		completedTool("r1", proto.ToolKindRead, done, inAPI("README.md")),
		completedTool("x1", proto.ToolKindExecute, done, inAPI("README.md")),
		completedTool("e2", proto.ToolKindEdit, proto.ItemStatusFailed, inAPI("f.rs")),
		completedTool("e3", proto.ToolKindEdit, proto.ItemStatusDeclined, inAPI("g.rs")),
		completedTool("e4", proto.ToolKindEdit, done),
		&proto.EventItemCompleted{Item: textItem("t1")},
	)
	agent.emit(t, agents.TurnEnded{})
	events := f.until(id, 0, proto.SessionStatusReview)
	lead := leadIn(t, events)

	// Each change follows its tool call and points back at it.
	type change struct {
		Item   string
		Repo   *string
		Path   string
		Op     proto.FileOp
		Parent string
	}
	var changes []change
	calls := map[string]string{}
	var last string
	for _, event := range events {
		if completed, ok := event.Body.(*proto.EventItemCompleted); ok {
			last = completed.Item.ID
			calls[last] = event.ID
		}
		if body, ok := event.Body.(*proto.EventFileChanged); ok {
			equal(t, event.AgentID, &lead)
			changes = append(changes, change{last, body.SessionRepoID, body.Path, body.Op, *event.ParentID})
		}
	}
	equal(t, changes, []change{
		{"e1", &apiID, "src/new.rs", proto.FileOpEdit, calls["e1"]},
		{"e1", &webID, "docs/guide.md", proto.FileOpEdit, calls["e1"]},
		// Outside every repo: no repo, and the path as the agent gave it.
		{"e1", nil, "/etc/hosts", proto.FileOpEdit, calls["e1"]},
		{"d1", &apiID, "old.txt", proto.FileOpDelete, calls["d1"]},
		{"m1", &apiID, "a.txt", proto.FileOpRename, calls["m1"]},
		{"m1", &apiID, "deep/b.txt", proto.FileOpRename, calls["m1"]},
	})
}

func TestADiffShowsAnEditedFileAgainstTheBaseAndARenamedOneAgainstItsOldPath(t *testing.T) {
	f := newFixture(t)
	clones := t.TempDir()
	api := f.register(clones, "api")
	// A clone without a commit has no base to compare with.
	empty := filepath.Join(clones, "docs")
	check(t, os.Mkdir(empty, 0o755))
	runGit(t, empty, "init", "-q")
	docs, err := f.m.RegisterRepo(f.ctx, proto.RegisterRepoRequest{Path: empty})
	check(t, err)
	wanted := request("Make a note", "")
	wanted.Repos = []proto.AttachRepoRequest{attach(api), attachIn(docs, proto.RepoModeRead)}
	id := f.create(wanted).Session.ID
	f.until(id, 0, proto.SessionStatusReview)
	repos := f.get(id).Repos
	write, read := repos[0], repos[1]
	const readme, more = "# readme\n", "# readme\nmore\n"
	writeFile(t, write.Path, "README.md", more)

	edited := f.diff(id, write.ID, "README.md")
	equal(t, []*string{edited.Old, edited.New}, []*string{new(readme), new(more)})

	runGit(t, write.Path, "mv", "README.md", "GUIDE.md")
	moved := f.diff(id, write.ID, "GUIDE.md")
	equal(t, []*string{moved.Old, moved.New}, []*string{new(readme), new(more)})

	_, err = f.files(id).FileDiff(f.ctx, read.ID, "README.md", nil)
	refused(t, err, core.Conflict, "docs has no commit to compare with")
}

func TestTheMockAgentLeavesARealChangeThatTheFilesAPIShowsAndEdits(t *testing.T) {
	const notes = "calin-mock-notes.md"
	f := newFixture(t)
	clones := t.TempDir()
	api, docs := f.register(clones, "api"), f.register(clones, "docs")
	writeFile(t, docs.Path, "notes.txt", "uncommitted\n")
	wanted := request("Make a note", "")
	wanted.Repos = []proto.AttachRepoRequest{attach(api), attachIn(docs, proto.RepoModeRead)}
	id := f.create(wanted).Session.ID
	events := f.until(id, 0, proto.SessionStatusReview)
	repos := f.get(id).Repos
	write, read := repos[0], repos[1]

	// The mock's edit landed in the worktree and is on record as a change.
	equal(t, bodiesOf[*proto.EventFileChanged](events), []*proto.EventFileChanged{{SessionRepoID: &write.ID, Path: notes, Op: proto.FileOpEdit}})
	calls := map[string]*proto.Event{}
	for _, event := range events {
		calls[event.ID] = event
		if _, changed := event.Body.(*proto.EventFileChanged); changed {
			cause := calls[*event.ParentID].Body.(*proto.EventItemCompleted)
			equal(t, cause.Item.Content.(*proto.ContentTool).ToolKind, proto.ToolKindEdit)
		}
	}

	changes := f.changes(id)
	equal(t, len(changes), 2)
	equal(t, changes[0].SessionRepoID, write.ID)
	equal(t, changes[0].Name, "api")
	equal(t, changes[0].Branch, write.Branch)
	equal(t, changes[0].BaseRef, write.BaseRef)
	equal(t, []uint32{changes[0].Added, changes[0].Removed}, []uint32{1, 0})
	equal(t, len(changes[0].Files), 1)
	equal(t, changes[0].Files[0].Path, notes)
	equal(t, changes[0].Files[0].Status, proto.ChangeStatusUntracked)
	// A repo attached read-only reports nothing, whatever is in its checkout.
	equal(t, changes[1].SessionRepoID, read.ID)
	equal(t, len(changes[1].Files), 0)
	equal(t, []uint32{changes[1].Added, changes[1].Removed}, []uint32{0, 0})

	const note = "- turn 1: Make a note\n"
	diff := f.diff(id, write.ID, notes)
	equal(t, []*string{diff.Old, diff.New}, []*string{nil, new(note)})
	tree, err := f.files(id).Tree(f.ctx, write.ID, "")
	check(t, err)
	equal(t, len(tree), 2)
	equal(t, []string{tree[0].Name, tree[1].Name}, []string{notes, "README.md"})
	equal(t, []proto.EntryKind{tree[0].Kind, tree[1].Kind}, []proto.EntryKind{proto.EntryKindFile, proto.EntryKindFile})
	content, err := f.files(id).ReadFile(write.ID, notes)
	check(t, err)
	equal(t, content.Text, new(note))

	// Saving from the editor is an event of the user's, not of an agent.
	head := f.get(id).Session.HeadSeq
	saved, err := f.save(id, write.ID, notes, "edited\n", &content.Hash)
	check(t, err)
	equal(t, saved.Hash != content.Hash, true)
	made, err := f.save(id, write.ID, "src/new.rs", "fn new() {}\n", nil)
	check(t, err)
	equal(t, made.Path, "src/new.rs")
	logged := f.log(id)[head:]
	equal(t, len(logged), 2)
	equal(t, bodiesOf[*proto.EventFileChanged](logged), []*proto.EventFileChanged{
		{SessionRepoID: &write.ID, Path: notes, Op: proto.FileOpEdit},
		{SessionRepoID: &write.ID, Path: "src/new.rs", Op: proto.FileOpCreate},
	})
	equal(t, []*string{logged[0].AgentID, logged[1].AgentID}, []*string{nil, nil})

	// A stale hash is refused and changes neither the file nor the log.
	_, err = f.save(id, write.ID, notes, "lost\n", &content.Hash)
	refused(t, err, core.Conflict, "")
	_, err = f.save(id, write.ID, "../escape", "x", nil)
	refused(t, err, core.Invalid, "")
	_, err = f.save(id, read.ID, "new.txt", "x", nil)
	refused(t, err, core.Conflict, "")
	equal(t, exists(filepath.Join(docs.Path, "new.txt")), false)
	equal(t, f.get(id).Session.HeadSeq, head+2)
	now, err := f.files(id).ReadFile(write.ID, notes)
	check(t, err)
	equal(t, now.Text, new("edited\n"))
	// Reading is fine in a read-only repo.
	readme, err := f.files(id).ReadFile(read.ID, "README.md")
	check(t, err)
	equal(t, readme.Text, new("# readme\n"))
	_, err = f.files(id).ReadFile("nope", "README.md")
	refused(t, err, core.Missing, "")
	_, err = f.files(id).ReadFile(write.ID, "missing.txt")
	refused(t, err, core.Missing, "")
}
