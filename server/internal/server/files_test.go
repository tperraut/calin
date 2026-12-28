package server

import (
	"fmt"
	"net/url"
	"os"
	"reflect"
	"strings"
	"testing"

	"calin/internal/core/workspace"
	"calin/internal/proto"
)

type testWorkspace struct {
	*managed
	id, base, api, docs, dir, readOnly string
}

func openWorkspace(t *testing.T) testWorkspace {
	t.Helper()
	m := manage(t, managedOptions{})
	api, docs := m.repo("api"), m.repo("docs")
	id := m.create(fmt.Sprintf(`{"prompt":"Make a note","repos":[{"repo_id":%q},{"repo_id":%q,"mode":"read"}]}`, api.ID, docs.ID)).ID
	d := m.review(id)
	equal(t, len(d.Repos), 2)
	a, b := d.Repos[0], d.Repos[1]
	equal(t, a.Mode, "write")
	equal(t, a.Primary, true)
	equal(t, *a.Branch, *d.Session.Branch)
	equal(t, b.Mode, "read")
	base := "/sessions/" + id
	return testWorkspace{m, id, base, base + "/repos/" + a.ID, base + "/repos/" + b.ID, a.Path, b.Path}
}

func TestAttachRepo(t *testing.T) {
	m := manage(t, managedOptions{})
	api, web, docs := m.repo("api"), m.repo("web"), m.repo("docs")
	home := m.clone(t.TempDir(), "home")
	m.write(home+"/.calin/repos.yaml", "repos:\n  far: { url: git@github.com:you/far.git }\n")
	m.configure(fmt.Sprintf(`{"home_repo":%q}`, home))
	repos := getList[proto.Repo](m, "/repos")
	far := repos[3]
	equal(t, far.Name, "far")
	id := m.create(fmt.Sprintf(`{"prompt":"start","repos":[{"repo_id":%q}]}`, api.ID)).ID
	m.review(id)
	base := "/sessions/" + id
	path := base + "/repos"
	body := fmt.Sprintf(`{"repo_id":%q}`, web.ID)
	a := read[proto.SessionRepo](t, m.expect(201, "POST", path, body), 201)
	equal(t, a.Name, "web")
	equal(t, a.Mode, "write")
	equal(t, !a.Primary && a.Branch != nil, true)
	_, err := os.Stat(a.Path + "/README.md")
	check(t, err)
	m.write(a.Path+"/src/lib.rs", "pub fn two() -> u8 {\n    2\n}\n")
	m.write(a.Path+"/NEW.md", "new\n")
	d := m.detail(id)
	equal(t, len(d.Repos), 2)
	equal(t, reflect.DeepEqual(d.Repos[1], a), true)
	changes := getList[proto.RepoChanges](m, base+"/changes")
	equal(t, len(changes), 2)
	equal(t, changes[1].SessionRepoID, a.ID)
	equal(t, changes[1].Name, "web")
	files := changes[1].Files
	equal(t, len(files), 2)
	equal(t, files[0].Path, "NEW.md")
	equal(t, files[0].Status, "untracked")
	equal(t, files[1].Path, "src/lib.rs")
	equal(t, files[1].Status, "modified")
	equal(t, *getOne[proto.FileContent](m, path+"/"+a.ID+"/file?path=NEW.md").Text, "new\n")
	event := m.eventAfter(id, 0, func(b proto.EventBody) bool { v, ok := b.(*proto.EventRepoAttached); return ok && v.Repo.ID == a.ID })
	equal(t, event.AgentID == nil, true)
	ro := read[proto.SessionRepo](t, m.expect(201, "POST", path, fmt.Sprintf(`{"repo_id":%q,"mode":"read"}`, docs.ID)), 201)
	equal(t, ro.Path, docs.Path)
	equal(t, ro.Mode == "read" && ro.Branch == nil, true)
	m.expect(404, "POST", "/sessions/"+unknownSession+"/repos", body)
	m.expect(404, "POST", path, `{"repo_id":"nope"}`)
	for _, bad := range []string{"{}", "[]", fmt.Sprintf(`{"repo_id":%q,"mode":"sideways"}`, web.ID)} {
		m.expect(400, "POST", path, bad)
	}
	for _, conflict := range []string{body, fmt.Sprintf(`{"repo_id":%q,"mode":"read"}`, api.ID), fmt.Sprintf(`{"repo_id":%q}`, far.ID)} {
		m.expect(409, "POST", path, conflict)
	}
	m.expect(202, "POST", base+"/stop", "")
	m.expect(409, "POST", path, fmt.Sprintf(`{"repo_id":%q}`, repos[0].ID))
	equal(t, len(m.detail(id).Repos), 3)
}

func (w testWorkspace) compare(id, branch string) string {
	return w.base + "/changes?targets=" + url.QueryEscape(fmt.Sprintf(`{%q:%q}`, id, branch))
}

func TestBranchLookupFailure(t *testing.T) {
	w := openWorkspace(t)
	before := getList[proto.RepoChanges](w.managed, w.base+"/changes")
	w.write(w.dir+"/.git", "gitdir: unavailable\n")
	changes := getList[proto.RepoChanges](w.managed, w.compare(before[0].SessionRepoID, "main"))
	equal(t, changes[0].BaseRef == nil && len(changes[0].Files) == 0, true)
	equal(t, reflect.DeepEqual(before[1], changes[1]), true)
}

func TestComparisonTargets(t *testing.T) {
	w := openWorkspace(t)
	m := w.managed
	path := w.base + "/changes"
	before := getList[proto.RepoChanges](m, path)
	id := before[0].SessionRepoID
	w.git(w.dir, "branch", "release/one")
	w.write(w.dir+"/README.md", "committed\n")
	w.git(w.dir, "commit", "-qm", "edit", "--", "README.md")
	for _, name := range []string{"origin/release/one", "origin/dev", "other/ignored"} {
		w.git(w.dir, "update-ref", "refs/remotes/"+name, "HEAD")
	}
	w.git(w.dir, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/dev")
	w.git(w.dir, "tag", "ignored")
	w.write(w.dir+"/README.md", "unstaged\n")
	equal(t, w.expect(200, "GET", w.api+"/branches", "").Body.String(), fmt.Sprintf(`[%q,"dev","main","release/one"]`, *before[0].Branch))
	selected := getList[proto.RepoChanges](m, w.compare(id, "release/one"))
	equal(t, *selected[0].Target, "release/one")
	equal(t, *selected[0].BaseRef, w.git(w.dir, "rev-parse", "HEAD"))
	equal(t, selected[0].Added, 2)
	equal(t, selected[0].Removed, 1)
	equal(t, reflect.DeepEqual(selected[1], before[1]), true)
	diff := w.api + "/diff?path=README.md"
	changed := getOne[proto.FileDiff](m, diff+"&target=release%2Fone")
	equal(t, *changed.Old, "committed\n")
	equal(t, *changed.New, "unstaged\n")
	equal(t, *getOne[proto.FileDiff](m, diff).Old, "# readme\n")
	w.git(w.dir, "update-ref", "-d", "refs/remotes/origin/release/one")
	local := getList[proto.RepoChanges](m, w.compare(id, "release/one"))
	equal(t, *local[0].BaseRef, *before[0].BaseRef)
	equal(t, *local[0].Target, "release/one")
	for _, bad := range []string{"missing", "HEAD", "dev~1", "--help", "ignored"} {
		changes := getList[proto.RepoChanges](m, w.compare(id, bad))
		equal(t, changes[0].BaseRef == nil && len(changes[0].Files) == 0, true)
		equal(t, reflect.DeepEqual(before[1], changes[1]), true)
		w.expect(409, "GET", diff+"&target="+bad, "")
	}
	w.expect(400, "GET", w.docs+"/branches", "")
	w.expect(400, "GET", w.compare(before[1].SessionRepoID, "main"), "")
	w.expect(404, "GET", w.compare("other", "main"), "")
	for _, bad := range []string{"invalid", "null", `{"a":null}`, "[]"} {
		w.expect(400, "GET", path+"?targets="+url.QueryEscape(bad), "")
	}
	after := getList[proto.RepoChanges](m, path)
	equal(t, *after[0].BaseRef, *before[0].BaseRef)
	equal(t, after[0].Target == nil, true)
	equal(t, w.git(w.dir, "branch", "--show-current"), *before[0].Branch)
}

func TestChangesAndDiffs(t *testing.T) {
	w := openWorkspace(t)
	w.write(w.dir+"/src/lib.rs", "pub fn one() -> u8 {\n    2\n}\n\npub fn two() {}\n")
	w.write(w.readOnly+"/draft.md", "draft\n")
	changes := getList[proto.RepoChanges](w.managed, w.base+"/changes")
	equal(t, len(changes), 2)
	a, b := changes[0], changes[1]
	equal(t, a.Name, "api")
	equal(t, strings.HasSuffix(w.api, a.SessionRepoID) && strings.HasPrefix(*a.Branch, "calin/make-a-note-") && a.BaseRef != nil, true)
	equal(t, len(a.Files), 2)
	for i, want := range []proto.ChangedFile{{Path: "calin-mock-notes.md", Status: "untracked", Added: 1}, {Path: "src/lib.rs", Status: "modified", Added: 3, Removed: 1}} {
		got := a.Files[i]
		equal(t, got.Path, want.Path)
		equal(t, got.Status, want.Status)
		equal(t, got.Added, want.Added)
		equal(t, got.Removed, want.Removed)
	}
	equal(t, a.Added, 4)
	equal(t, a.Removed, 1)
	equal(t, b.Name, "docs")
	equal(t, len(b.Files) == 0 && b.Added+b.Removed == 0 && b.Branch == nil, true)
	diff := func(path string) proto.FileDiff { return getOne[proto.FileDiff](w.managed, w.api+"/diff?path="+path) }
	lib := diff("src/lib.rs")
	equal(t, lib.Path, "src/lib.rs")
	equal(t, *lib.Old, "pub fn one() -> u8 {\n    1\n}\n")
	equal(t, strings.Contains(*lib.New, "pub fn two() {}") && !lib.Binary && !lib.TooLarge, true)
	note := diff("calin-mock-notes.md")
	equal(t, note.Old == nil, true)
	equal(t, *note.New, "- turn 1: Make a note\n")
	w.git(w.dir, "mv", "README.md", "GUIDE.md")
	moved := diff("GUIDE.md")
	equal(t, *moved.OldPath, "README.md")
	equal(t, *moved.Old, *moved.New)
	equal(t, *moved.New, "# readme\n")
	w.write(w.dir+"/large.txt", strings.Repeat("x", workspace.MaxFileBytes+1))
	w.write(w.dir+"/blob.bin", "\x00\x9f\x92\x96")
	large, blob := diff("large.txt"), diff("blob.bin")
	equal(t, large.TooLarge && large.Old == nil && large.New == nil, true)
	equal(t, blob.Binary && blob.New == nil, true)
	for _, p := range []string{w.api + "/diff?path=nope.txt", w.api + "/diff?path=src", w.base + "/repos/nope/diff?path=README.md", "/sessions/" + unknownSession + "/repos/x/diff?path=README.md", "/sessions/" + unknownSession + "/changes"} {
		w.expect(404, "GET", p, "")
	}
	for _, p := range []string{"/diff", "/diff?path="} {
		w.expect(400, "GET", w.api+p, "")
	}
}

func TestTreeAndFile(t *testing.T) {
	w := openWorkspace(t)
	w.write(w.dir+"/.gitignore", "target/\n")
	check(t, os.Mkdir(w.dir+"/target", 0755))
	for _, path := range []string{"/tree", "/tree?path="} {
		entries := getList[proto.TreeEntry](w.managed, w.api+path)
		equal(t, len(entries), 5)
		for i, name := range []string{"src", "target", ".gitignore", "calin-mock-notes.md", "README.md"} {
			equal(t, entries[i].Path, name)
			equal(t, entries[i].Ignored, i == 1)
			if i < 2 {
				equal(t, entries[i].Kind, "dir")
			} else {
				equal(t, entries[i].Kind, "file")
			}
		}
	}
	src := getList[proto.TreeEntry](w.managed, w.api+"/tree?path=src")
	equal(t, len(src), 1)
	equal(t, src[0].Name, "lib.rs")
	equal(t, src[0].Path, "src/lib.rs")
	equal(t, *src[0].Size, 29)
	equal(t, strings.Contains(w.expect(200, "GET", w.docs+"/tree", "").Body.String(), "README.md"), true)
	file := func(name string) proto.FileContent {
		return getOne[proto.FileContent](w.managed, w.api+"/file?path="+name)
	}
	lib := file("src/lib.rs")
	equal(t, lib.Path, "src/lib.rs")
	equal(t, *lib.Text, "pub fn one() -> u8 {\n    1\n}\n")
	equal(t, lib.Size, 29)
	equal(t, len(lib.Hash), 64)
	equal(t, lib.Binary || lib.TooLarge, false)
	limit := strings.Repeat("y", workspace.MaxEditBytes)
	w.write(w.dir+"/limit.txt", limit)
	equal(t, len(*file("limit.txt").Text), len(limit))
	w.write(w.dir+"/large.txt", limit+"y")
	large := file("large.txt")
	equal(t, large.TooLarge && large.Text == nil, true)
	equal(t, large.Size, workspace.MaxEditBytes+1)
	w.write(w.dir+"/blob.bin", "\x00\x01\x02")
	blob := file("blob.bin")
	equal(t, blob.Binary && blob.Text == nil, true)
	for _, p := range []string{w.api + "/tree?path=nope", w.api + "/file?path=nope.txt", w.api + "/file?path=src/nope/deep.txt", w.base + "/repos/nope/tree", w.base + "/repos/nope/file?path=README.md", "/sessions/" + unknownSession + "/repos/x/tree", "/sessions/" + unknownSession + "/repos/x/file?path=README.md"} {
		w.expect(404, "GET", p, "")
	}
	for _, p := range []string{"/tree?path=README.md", "/file?path=src", "/file", "/file?path="} {
		w.expect(400, "GET", w.api+p, "")
	}
}

func contents(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	check(t, err)
	return string(data)
}

func TestFileBoundaries(t *testing.T) {
	w := openWorkspace(t)
	outside := t.TempDir()
	secret := outside + "/secret.txt"
	w.write(secret, "secret\n")
	for link, dest := range map[string]string{"link.txt": secret, "outside": outside, "dotgit": w.dir + "/.git", "inside.md": "README.md"} {
		check(t, os.Symlink(dest, w.dir+"/"+link))
	}
	for _, escape := range []string{"..", "../secret.txt", "src/../../secret.txt", "src/%2E%2E/%2E%2E/secret.txt", "..%2Fsecret.txt", "/etc/passwd", "%2Fetc%2Fpasswd", ".git/config", ".git", ".GIT/config", "src/../.git/HEAD", "link.txt", "outside/secret.txt", "outside", "dotgit/config"} {
		for _, route := range []string{"diff", "tree", "file"} {
			reply := w.expect(400, "GET", w.api+"/"+route+"?path="+escape, "")
			equal(t, strings.Contains(reply.Body.String(), `secret\n`), false)
		}
		w.expect(400, "PUT", w.api+"/file?path="+escape, `{"text":"replacement\n"}`)
	}
	equal(t, contents(t, secret), "secret\n")
	equal(t, strings.HasPrefix(contents(t, w.dir+"/.git"), "gitdir:"), true)
	equal(t, *getOne[proto.FileContent](w.managed, w.api+"/file?path=inside.md").Text, "# readme\n")
}

func TestSaveFileLimit(t *testing.T) {
	w := openWorkspace(t)
	limit := strings.Repeat("y", workspace.MaxEditBytes)
	saved := read[proto.FileContent](t, w.expect(200, "PUT", w.api+"/file?path=big.txt", `{"text":"`+limit+`"}`), 200)
	equal(t, saved.Size, workspace.MaxEditBytes)
	w.expect(400, "PUT", w.api+"/file?path=bigger.txt", `{"text":"`+limit+`y"}`)
	w.expect(413, "PUT", w.api+"/file?path=bigger.txt", `{"text":"`+limit+limit+`"}`)
	_, err := os.Stat(w.dir + "/bigger.txt")
	equal(t, os.IsNotExist(err), true)
}

func TestSaveFile(t *testing.T) {
	w := openWorkspace(t)
	file := w.api + "/file?path=src/lib.rs"
	before := getOne[proto.FileContent](w.managed, file)
	head := w.detail(w.id).Session.HeadSeq
	body := fmt.Sprintf(`{"text":"pub fn two() {}\n","expected_hash":%q}`, before.Hash)
	saved := read[proto.FileContent](t, w.expect(200, "PUT", file, body), 200)
	equal(t, saved.Path, "src/lib.rs")
	equal(t, *saved.Text, "pub fn two() {}\n")
	equal(t, saved.Hash == before.Hash, false)
	equal(t, contents(t, w.dir+"/"+saved.Path), *saved.Text)
	w.expect(409, "PUT", file, body)
	w.expect(409, "PUT", file, `{"text":"lost\n"}`)
	w.expect(409, "PUT", w.api+"/file?path=src/gone.rs", body)
	equal(t, reflect.DeepEqual(getOne[proto.FileContent](w.managed, file), saved), true)
	created := read[proto.FileContent](t, w.expect(200, "PUT", w.api+"/file?path=docs/notes/new.md", `{"text":"# new\n"}`), 200)
	equal(t, created.Path, "docs/notes/new.md")
	equal(t, contents(t, w.dir+"/"+created.Path), "# new\n")
	w.expect(409, "PUT", w.docs+"/file?path=new.md", `{"text":"x"}`)
	_, err := os.Stat(w.readOnly + "/new.md")
	equal(t, os.IsNotExist(err), true)
	for _, path := range []string{w.base + "/repos/nope", "/sessions/" + unknownSession + "/repos/x"} {
		w.expect(404, "PUT", path+"/file?path=a.txt", `{"text":"x"}`)
	}
	for _, bad := range []string{"{}", `{"text":7}`, `"text"`} {
		w.expect(400, "PUT", file, bad)
	}
	w.expect(400, "PUT", w.api+"/file?path=src", `{"text":"x"}`)
	equal(t, w.detail(w.id).Session.HeadSeq, head+2)
	events := getOne[proto.ConversationSnapshot](w.managed, w.base+"/conversation?full=true").Events[head:]
	equal(t, len(events), 2)
	for i, event := range events {
		change := event.Body.(*proto.EventFileChanged)
		equal(t, strings.HasSuffix(w.api, *change.SessionRepoID), true)
		equal(t, event.AgentID == nil, true)
		equal(t, change.Path, []string{saved.Path, created.Path}[i])
		equal(t, change.Op, []proto.FileOp{"edit", "create"}[i])
	}
}
