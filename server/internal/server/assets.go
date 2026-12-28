package server

import (
	"bytes"
	"embed"
	"fmt"
	"io/fs"
	"net/http"
	"path"
	"strings"
)

//go:embed all:web
var embedded embed.FS

func embeddedApp() fs.FS {
	files, _ := fs.Sub(embedded, "web/dist")
	return files
}

// HasWebApp tells whether this binary was built with the web app in it.
func HasWebApp() bool {
	_, err := fs.Stat(embeddedApp(), "index.html")
	return err == nil
}

const goAppName = "Calin Go"

// The places where the web app states its name: the tab, and the installed app.
var nameIn = map[string][]string{
	"index.html":           {`<title>%s</title>`, `<meta name="apple-mobile-web-app-title" content="%s" />`},
	"manifest.webmanifest": {`"name": "%s"`, `"short_name": "%s"`},
}

// webApp serves the files of the web app, under another name when it has one.
type webApp struct {
	files fs.FS
	name  string
}

func (w webApp) renamed(file string, data []byte) []byte {
	if w.name == "" {
		return data
	}
	for _, place := range nameIn[file] {
		data = bytes.ReplaceAll(data, fmt.Appendf(nil, place, "Calin"), fmt.Appendf(nil, place, w.name))
	}
	return data
}

const notBuilt = `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Calin</title>
</head>
<body>
<h1>Calin is running</h1>
<p>The web app has not been built, so there is nothing to show here yet.
Run <code>make build</code> and start the server again.</p>
<p>The API is available under <code>/api/v1</code>.</p>
</body>
</html>
`
const htmlType = "text/html; charset=utf-8"
const plainType = "text/plain; charset=utf-8"

func (w webApp) fallback(h http.Header, method, raw string) response {
	if apiPath(raw) {
		return failure(404, "no such route: "+raw)
	}
	if authPath(raw) {
		return plain(404, "not found")
	}
	if method != "GET" && method != "HEAD" {
		h.Set("Allow", "GET, HEAD")
		return response{code: 405}
	}
	name := strings.TrimLeft(raw, "/")
	data, err := fs.ReadFile(w.files, name)
	if err != nil {
		name = "index.html"
		data, err = fs.ReadFile(w.files, name)
		if err != nil {
			data = []byte(notBuilt)
		}
	}
	cache := "no-cache"
	if strings.HasPrefix(name, "assets/") {
		cache = "public, max-age=31536000, immutable"
	}
	h.Set("Cache-Control", cache)
	return response{code: 200, contentType: contentType(name), body: w.renamed(name, data)}
}

var types = map[string]string{
	".html": htmlType, ".js": "text/javascript; charset=utf-8", ".mjs": "text/javascript; charset=utf-8",
	".css": "text/css; charset=utf-8", ".json": "application/json", ".map": "application/json", ".webmanifest": "application/manifest+json",
	".svg": "image/svg+xml", ".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".webp": "image/webp", ".ico": "image/x-icon",
	".woff2": "font/woff2", ".woff": "font/woff", ".txt": plainType, ".wasm": "application/wasm",
}

func contentType(name string) string {
	if typ, ok := types[path.Ext(name)]; ok {
		return typ
	}
	return "application/octet-stream"
}
