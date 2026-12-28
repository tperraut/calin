package server

import (
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"testing"

	"calin/internal/proto"
)

func TestArtifactListing(t *testing.T) {
	w := openWorkspace(t)
	const graph = ".archify/architecture-calin-20261206/calin.html"
	const svg = ".archify/architecture-calin-20261206/calin.svg"
	for path, body := range map[string]string{".gitignore": ".archify/\nnode_modules/\n", graph: "<html><script>1</script></html>", svg: "<svg/>", "docs/shot.PNG": "png", "node_modules/pkg/index.html": "<html/>", "notes.txt": "text"} {
		w.write(w.dir+"/"+path, body)
	}
	kinds := map[string]proto.ArtifactKind{}
	found := getList[proto.Artifact](w.managed, w.base+"/artifacts")
	equal(t, len(found), 4)
	for _, a := range found {
		kinds[a.Path] = a.Kind
		if a.Path == graph {
			equal(t, a.ForUser, true)
			equal(t, a.SessionID, w.id)
			equal(t, *a.Repo, "api")
			equal(t, strings.HasSuffix(w.api, *a.SessionRepoID), true)
			equal(t, a.Size, 31)
			equal(t, a.Modified > 0, true)
		}
	}
	equal(t, reflect.DeepEqual(kinds, map[string]proto.ArtifactKind{graph: "html", svg: "svg", "calin-mock-notes.md": "markdown", "docs/shot.PNG": "image"}), true)
}

func inert(t *testing.T, w *httptest.ResponseRecorder, typ, disposition, csp string) {
	t.Helper()
	h := w.Header()
	equal(t, h.Get("Content-Type"), typ)
	equal(t, h.Get("Content-Disposition"), disposition)
	equal(t, h.Get("Cache-Control"), "no-store")
	equal(t, h.Get("X-Content-Type-Options"), "nosniff")
	equal(t, len(h.Values("Content-Security-Policy")), 1)
	equal(t, h.Get("Content-Security-Policy"), csp)
}

func TestArtifactFiles(t *testing.T) {
	w := openWorkspace(t)
	const html = "<script>fetch('/api/v1/sessions')</script>"
	w.write(w.dir+"/page.html", html)
	w.write(w.dir+"/note.md", "# note\n")
	w.write(w.dir+"/shot.svg", "<svg/>")
	repos := w.detail(w.id).Repos
	base := w.base + "/artifacts/file?repo="
	path := base + repos[0].ID + "&path="
	page := w.expect(200, "GET", path+"page.html", "")
	equal(t, page.Body.String(), html)
	equal(t, page.Header().Get("X-Frame-Options"), "SAMEORIGIN")
	inert(t, page, "text/html; charset=utf-8", "inline", "default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; img-src data:; font-src data:; media-src data:; base-uri 'none'; form-action 'none'; frame-ancestors 'self'; sandbox allow-scripts")
	note := w.expect(200, "GET", path+"note.md", "")
	equal(t, note.Body.String(), "# note\n")
	inert(t, note, "text/plain; charset=utf-8", "inline", "default-src 'none'; style-src 'unsafe-inline'; img-src data:; frame-ancestors 'self'; sandbox")
	denied := w.call("GET", path+"page.html", "", "Sec-Fetch-Dest", "document")
	status(t, denied, 403)
	equal(t, denied.Body.String(), "A page opens only inside Calin's Artifacts view.")
	equal(t, w.expect(200, "GET", path+"page.html", "", "Sec-Fetch-Dest", "iframe").Body.String(), html)
	w.expect(200, "GET", path+"shot.svg", "", "Sec-Fetch-Dest", "document")
	dir := t.TempDir()
	w.write(dir+"/secret.html", "secret\n")
	w.write(w.dir+"/.env", "secret\n")
	for link, dest := range map[string]string{"link.html": dir + "/secret.html", "inroot.html": ".env", "outside": dir, "dotgit": w.dir + "/.git"} {
		check(t, os.Symlink(dest, w.dir+"/"+link))
	}
	for _, bad := range []string{"src/lib.rs", "..%2Fsecret.html", "../secret.html", "/etc/passwd.html", "link.html", "inroot.html", "outside/secret.html", "dotgit/config.html", ".git/x.html", ""} {
		equal(t, strings.Contains(w.expect(400, "GET", path+bad, "").Body.String(), `secret\n`), false)
	}
	w.expect(404, "GET", path+"absent.html", "")
	w.expect(404, "GET", base+"nope&path=page.html", "")
	w.expect(404, "GET", "/sessions/"+unknownSession+"/artifacts", "")
	w.write(w.readOnly+"/draft.html", "<html/>")
	for _, a := range getList[proto.Artifact](w.managed, w.base+"/artifacts") {
		equal(t, a.Path == "link.html" || a.Path == "draft.html", false)
	}
	w.expect(409, "GET", base+repos[1].ID+"&path=draft.html", "")
}

func TestWorkFolderArtifacts(t *testing.T) {
	m := manage(t, managedOptions{})
	id := m.create(`{"prompt":"No repo"}`).ID
	m.review(id)
	m.write(m.home+"/sessions/"+id+"/work/.archify/a/a.html", "<html/>")
	base := "/sessions/" + id + "/artifacts"
	found := false
	for _, a := range getList[proto.Artifact](m, base) {
		if a.Path == ".archify/a/a.html" {
			found = true
			equal(t, a.Repo == nil && a.SessionRepoID == nil, true)
		}
	}
	equal(t, found, true)
	equal(t, m.expect(200, "GET", base+"/file?path=.archify/a/a.html", "").Body.String(), "<html/>")
}
