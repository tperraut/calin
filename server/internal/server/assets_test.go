package server

import (
	"io/fs"
	"net/http"
	"os"
	"testing"
	"testing/fstest"
)

func TestEmbedded(t *testing.T) {
	check(t, fs.WalkDir(embedded, "web", func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || name == "web/.keep" {
			return err
		}
		data, err := embedded.ReadFile(name)
		check(t, err)
		got := webApp{files: embeddedApp()}.fallback(http.Header{}, "GET", name[len("web/dist"):])
		equal(t, string(got.body), string(data))
		return nil
	}))
}
func TestContentType(t *testing.T) {
	for name, want := range map[string]string{
		"index.html": "text/html; charset=utf-8", "assets/app.js": "text/javascript; charset=utf-8", "a.mjs": "text/javascript; charset=utf-8", "a.css": "text/css; charset=utf-8", "a.json": "application/json", "a.js.map": "application/json", "manifest.webmanifest": "application/manifest+json", "favicon.svg": "image/svg+xml", "a.png": "image/png", "a.jpg": "image/jpeg", "a.jpeg": "image/jpeg", "a.webp": "image/webp", "a.ico": "image/x-icon", "a.woff2": "font/woff2", "a.woff": "font/woff", "robots.txt": "text/plain; charset=utf-8", "a.wasm": "application/wasm", "a.HTML": "application/octet-stream", "html": "application/octet-stream", "a.html.gz": "application/octet-stream", "a.": "application/octet-stream",
	} {
		equal(t, contentType(name), want)
	}
}
func TestFallback(t *testing.T) {
	files := fstest.MapFS{"index.html": {Data: []byte("app")}, "assets/script.js": {Data: []byte("script")}, "favicon.svg": {Data: []byte("icon")}}
	for _, path := range []string{"/", "/tasks/1", "/missing.svg", "/assets/../favicon.svg", "//api/v1/me", "/api%2fv1/me", "/API/v1/me"} {
		h := http.Header{}
		got := webApp{files: files}.fallback(h, "GET", path)
		equal(t, string(got.body), "app")
		equal(t, h.Get("Cache-Control"), "no-cache")
		empty := webApp{files: fstest.MapFS{}}.fallback(h, "GET", path)
		equal(t, len(empty.body), 399)
		equal(t, string(empty.body), notBuilt)
	}
	h := http.Header{}
	equal(t, string(webApp{files: files}.fallback(h, "GET", "/assets/script.js").body), "script")
	equal(t, h.Get("Cache-Control"), "public, max-age=31536000, immutable")
	equal(t, string(webApp{files: files}.fallback(h, "GET", "/favicon.svg").body), "icon")
	equal(t, h.Get("Cache-Control"), "no-cache")
	equal(t, webApp{files: files}.fallback(h, "POST", "/other").code, 405)
	equal(t, h.Get("Allow"), "GET, HEAD")
}

func TestGoInstanceSaysSo(t *testing.T) {
	c := config(t, environment{"CALIN_INSTANCE": "go"})
	index, err := os.ReadFile("../../../apps/app/index.html")
	check(t, err)
	manifest, err := os.ReadFile("../../../apps/app/public/manifest.webmanifest")
	check(t, err)
	c.Assets = fstest.MapFS{"index.html": {Data: index}, "manifest.webmanifest": {Data: manifest}, "assets/app.js": {Data: []byte(`"name": "Calin"`)}}
	a := open(t, c)
	page := call(a, "GET", "/tasks/1", "").Body.String()
	wantIn(t, page, "<title>Calin Go</title>", `<meta name="apple-mobile-web-app-title" content="Calin Go" />`)
	wantIn(t, call(a, "GET", "/manifest.webmanifest", "").Body.String(), `"name": "Calin Go",`, `"short_name": "Calin Go",`)
	equal(t, call(a, "GET", "/assets/app.js", "").Body.String(), `"name": "Calin"`)

	c = config(t, environment{"CALIN_INSTANCE": "go"})
	wantIn(t, call(open(t, c), "GET", "/", "").Body.String(), "<title>Calin Go</title>")

	c = config(t, nil)
	c.Assets = fstest.MapFS{"index.html": {Data: index}, "manifest.webmanifest": {Data: manifest}}
	a = open(t, c)
	equal(t, call(a, "GET", "/", "").Body.String(), string(index))
	equal(t, call(a, "GET", "/manifest.webmanifest", "").Body.String(), string(manifest))
}
