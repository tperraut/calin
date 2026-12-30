// Package releases stands in for GitHub's releases in tests.
package releases

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/v2"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
)

const repository = "/tperraut/calin"

// GitHub answers with one release, which a test may change at any time through Publish.
type GitHub struct {
	// URL is where it is served; Start sets it.
	URL string
	// Checks counts the reads of the latest release, Downloads those of its binary.
	Checks, Downloads atomic.Int32

	mu      sync.Mutex
	release Release
	routes  *http.ServeMux
}

type Release struct {
	// Tag is empty when there is no release.
	Tag, Notes        string
	Binary            []byte
	Draft, Prerelease bool
	// Asset, Size, Digest and URL are the binary's own unless they are set.
	Asset, Digest, URL string
	Size               int
	// Answer replaces the whole answer of the API.
	Answer string
	// Download replaces the answer to the download.
	Download http.HandlerFunc
}

// Asset is the name of this system's binary.
func Asset() string { return "calin-" + runtime.GOOS + "-" + runtime.GOARCH }

// New has no release yet.
func New() *GitHub {
	g := &GitHub{routes: http.NewServeMux()}
	g.routes.HandleFunc("GET /repos"+repository+"/releases/latest", g.latest)
	g.routes.HandleFunc("GET "+repository+"/releases/download/{tag}/{name}", g.download)
	g.routes.HandleFunc("GET /stored", g.stored)
	return g
}

func (g *GitHub) ServeHTTP(w http.ResponseWriter, r *http.Request) { g.routes.ServeHTTP(w, r) }

func Start(t *testing.T, first Release) *GitHub {
	g := New()
	g.Publish(first)
	server := httptest.NewServer(g)
	t.Cleanup(server.Close)
	g.URL = server.URL
	return g
}

func (g *GitHub) Publish(r Release) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.release = r
}

func (g *GitHub) current() Release {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.release
}

func or[T comparable](value, otherwise T) T {
	var zero T
	if value == zero {
		return otherwise
	}
	return value
}

func (g *GitHub) latest(w http.ResponseWriter, r *http.Request) {
	g.Checks.Add(1)
	release := g.current()
	if release.Answer != "" {
		_, _ = w.Write([]byte(release.Answer))
		return
	}
	if release.Tag == "" {
		http.NotFound(w, r)
		return
	}
	sum := sha256.Sum256(release.Binary)
	digest := any(or(release.Digest, "sha256:"+hex.EncodeToString(sum[:])))
	if digest == "none" {
		digest = nil
	}
	asset := or(release.Asset, Asset())
	_ = json.MarshalWrite(w, map[string]any{
		"tag_name": release.Tag, "body": release.Notes, "draft": release.Draft, "prerelease": release.Prerelease,
		"html_url": g.URL + repository + "/releases/tag/" + release.Tag,
		"assets": []map[string]any{
			{"name": "calin-plan9-mips", "size": 1, "digest": nil, "browser_download_url": g.URL + "/other"},
			{"name": asset, "size": or(release.Size, len(release.Binary)), "digest": digest,
				"browser_download_url": or(release.URL, g.URL+repository+"/releases/download/"+release.Tag+"/"+asset)},
		},
	})
}

func (g *GitHub) stored(w http.ResponseWriter, _ *http.Request) {
	_, _ = w.Write(g.current().Binary)
}

// download redirects to another address, as GitHub does.
func (g *GitHub) download(w http.ResponseWriter, r *http.Request) {
	g.Downloads.Add(1)
	if answer := g.current().Download; answer != nil {
		answer(w, r)
		return
	}
	w.Header().Set("Content-Length", strconv.Itoa(0))
	http.Redirect(w, r, "/stored", http.StatusFound)
}
