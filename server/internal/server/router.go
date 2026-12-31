package server

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"

	"calin/internal/auth"
	"calin/internal/core/manager"
	"calin/internal/proto"
	"calin/internal/update"
)

// Version is set by the release build (docs/specs/2026-12-30-releases-and-updates.md, section 1).
var Version = "dev"

const apiRoot = "/api/v1"
const AuthFile = "auth.json"
const BrowsersFile = "browsers.json"

type Config struct {
	GcloudBin string
	Home      string
	Lookup    func(string) (string, bool)
	Dev       bool
	Clock     auth.Clock
	Assets    fs.FS
	Health    func(context.Context) proto.Health
	Shell     []string
	// Updates is closed with the app. Without it nothing updates.
	Updates *update.Updater
}

type App struct {
	closing  context.Context
	shutdown context.CancelFunc
	uploads  chan struct{}
	sites
	revoked       revocations
	listeners     []*privateListener
	cloud         gcloud
	push          *notifications
	onDecision    func(decision)
	viewers       viewers
	terminals     terminals
	shell         []string
	sockets       sync.WaitGroup
	routes        []route
	confirmations *auth.Confirmations
	attempts      *auth.FailureLimiter
	web           webApp
	health        func(context.Context) proto.Health
	manager       *manager.Manager
	memory        memoryCache
	store         *auth.Store
	oidc          *auth.OIDCClient
	browsers      *auth.PairedBrowsers
	updates       *update.Updater
}

func New(c Config) (*App, error) {
	if c.Lookup == nil {
		c.Lookup = os.LookupEnv
	}
	mode, err := auth.FromLookup(c.Lookup, c.Dev)
	if err != nil {
		return nil, err
	}
	if c.Home == "" {
		return nil, errors.New("the data directory is required")
	}
	if c.Clock == nil {
		c.Clock = auth.SystemClock{}
	}
	if c.Assets == nil {
		c.Assets = embeddedApp()
	}
	if c.Updates == nil {
		c.Updates = update.New(update.Config{Version: Version})
	}
	a := &App{sites: sites{mode.Public, mode.Private}, web: webApp{files: c.Assets}, health: c.Health, shell: c.Shell, updates: c.Updates}
	a.routes = allRoutes()
	a.onDecision = func(decision) {}
	if mode.Private != nil {
		for _, addr := range mode.Private.ListenAddrs() {
			a.listeners = append(a.listeners, &privateListener{addr: addr})
		}
	}
	a.cloud.bin = c.GcloudBin
	if a.cloud.bin == "" {
		a.cloud.bin = "gcloud"
	}
	a.confirmations = auth.NewConfirmations(c.Clock)
	a.attempts = auth.NewFailureLimiter(c.Clock)
	if a.public == nil {
		var report auth.BrowsersLoaded
		a.browsers, report = auth.OpenPairedBrowsers(filepath.Join(c.Home, BrowsersFile), c.Clock)
		switch report.File {
		case auth.Corrupt:
			slog.Warn("browsers.json could not be read: browser pairing is locked")
		case auth.Missing:
			slog.Info("no browser is paired yet: the first to open Calin pairs")
		case auth.Loaded:
			slog.Info("paired browsers read", "browsers", report.Browsers)
		}
	} else if err := a.openPublic(c); err != nil {
		return nil, err
	}
	a.closing, a.shutdown = context.WithCancel(context.Background())
	a.uploads = make(chan struct{}, 4)
	return a, nil
}

// Manage gives the app its sessions. It comes before Bind.
func (a *App) Manage(m *manager.Manager) {
	a.manager = m
	m.SetTerminalCheck(a.terminals.sessionHasOpen)
	a.updates.OnChange(func() { m.Store().UpdateChanged(a.updateStatus()) })
}

func (a *App) openPublic(c Config) error {
	a.oidc = auth.NewOIDCClient(*a.public, c.Clock)
	store, err := auth.OpenStore(filepath.Join(c.Home, AuthFile), a.public.AllowList, c.Clock)
	if err != nil {
		return fmt.Errorf("cannot open the sign-in store: %w", err)
	}
	a.store = store
	if report := store.LoadReport(); report.File == auth.Corrupt {
		report.Reason = safeReason(report.Reason)
		slog.Warn("the sign-in store could not be read and starts empty: everyone signs in again", "report", report)
	}
	a.push, err = openPush(c, a.public.Origin)
	return err
}

type access int

const (
	signedIn access = iota
	anyone
	paired
	confirmed
	tool
)

type route struct {
	method, path string
	access       access
	handle       handler
}

var routes = []route{
	{"GET", apiRoot + "/health", anyone, (*request).health},
	{"GET", apiRoot + "/gcloud", signedIn, (*request).gcloudStatus},
	{"POST", apiRoot + "/gcloud/login", paired, (*request).gcloudLogin},
	{"POST", apiRoot + "/gcloud/login/code", paired, (*request).gcloudCode},
	{"DELETE", apiRoot + "/gcloud/login", paired, (*request).gcloudCancel},
	{"GET", apiRoot + "/me", signedIn, (*request).me},
	{"GET", apiRoot + "/auth/sessions", signedIn, (*request).sessions},
	{"DELETE", apiRoot + "/auth/sessions/{id}", signedIn, (*request).revokeSession},
	{"GET", apiRoot + "/tokens", signedIn, (*request).tokens},
	{"POST", apiRoot + "/tokens", signedIn, (*request).createToken},
	{"DELETE", apiRoot + "/tokens/{id}", signedIn, (*request).revokeToken},
	{"GET", apiRoot + "/push/key", signedIn, (*request).pushKey},
	{"GET", apiRoot + "/push/subscriptions", signedIn, (*request).subscriptions},
	{"POST", apiRoot + "/push/subscriptions", signedIn, (*request).subscribe},
	{"DELETE", apiRoot + "/push/subscriptions/{id}", signedIn, (*request).unsubscribe},
	{"GET", apiRoot + "/push/preferences", signedIn, (*request).preferences},
	{"PUT", apiRoot + "/push/preferences", signedIn, (*request).setPreferences},
	{"POST", apiRoot + "/push/test", signedIn, (*request).testPush},
	{"POST", apiRoot + "/confirmations", signedIn, (*request).confirm},
	{"GET", apiRoot + "/browser", signedIn, (*request).browserStatus},
	{"POST", apiRoot + "/browser/pair", signedIn, (*request).pairBrowser},
	{"POST", apiRoot + "/browser/codes", paired, (*request).pairingCode},
	{"GET", apiRoot + "/browsers", paired, (*request).listBrowsers},
	{"DELETE", apiRoot + "/browsers/{id}", paired, (*request).revokeBrowser},
	{"GET", apiRoot + "/system/memory", signedIn, (*request).memory},
	{"GET", "/auth/login", anyone, (*request).login},
	{"GET", "/auth/callback", anyone, (*request).callback},
	{"POST", "/auth/logout", anyone, (*request).logout},
}

func allRoutes() []route { return slices.Concat(routes, manageRoutes, liveRoutes) }

type request struct {
	*http.Request
	app      *App
	out      http.Header
	who      *auth.Authenticated
	pairedBy *auth.Holder
	through  *auth.PrivateOrigin
}

func (a *App) ServeHTTP(w http.ResponseWriter, r *http.Request) { a.serve(w, r, false) }

func (a *App) serve(w http.ResponseWriter, r *http.Request, privateListener bool) {
	watchBody(w, r)
	if len(r.RequestURI) > 65534 {
		w.WriteHeader(http.StatusRequestURITooLong)
		return
	}
	if !strings.HasPrefix(r.RequestURI, "/") && r.RequestURI != "*" {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	path, _, _ := strings.Cut(r.RequestURI, "?")
	h := w.Header()
	req := request{Request: r, app: a, out: h}
	res := req.dispatch(path, privateListener)
	a.headers(h, r.Host, path)
	req.refreshSession()
	if res.stream != nil {
		res.stream(&streamWriter{ResponseWriter: w, secure: sync.OnceFunc(func() { a.headers(h, r.Host, path) })})
		return
	}
	res.write(w, r.Method)
}

func (r *request) refreshSession() {
	if r.who == nil {
		return
	}
	if cookie := r.who.SetCookie(); cookie != "" && !r.app.setsSession(r.out) {
		r.out.Add("Set-Cookie", cookie)
	}
}

func (res response) write(w http.ResponseWriter, method string) {
	h := w.Header()
	if res.contentType != "" {
		h.Set("Content-Type", res.contentType)
	}
	if res.code != 204 {
		h.Set("Content-Length", strconv.Itoa(len(res.body)))
	}
	w.WriteHeader(res.code)
	if method != "HEAD" && len(res.body) > 0 {
		_, _ = w.Write(res.body)
	}
}

func (r *request) peer() netip.Addr {
	peer, _ := netip.ParseAddrPort(r.RemoteAddr)
	return peer.Addr()
}

func (r *request) dispatch(path string, privateListener bool) response {
	row := r.route(path)
	if refusal := r.guard(path, privateListener); refusal.code != 0 {
		return refusal
	}
	if refusal := r.authenticate(path); refusal.code != 0 {
		return refusal
	}
	if row == nil {
		if r.out.Get("Allow") != "" {
			return failure(405, "this route does not support that method")
		}
		return r.app.web.fallback(r.out, r.Method, path)
	}
	if refusal := r.authorize(row.access, privateListener); refusal.code != 0 {
		return refusal
	}
	if bad := r.parameters(row.path, path); bad.code != 0 {
		return bad
	}
	return row.handle(r)
}

func (r *request) guard(path string, privateListener bool) response {
	a := r.app
	if privateListener && !auth.IsPrivatePeer(r.peer()) {
		return failure(403, "this address answers the private network only")
	}
	if !privateListener && !apiPath(path) && !authPath(path) {
		return response{}
	}
	origin, reason := a.place(r.Request, privateListener)
	if reason != "" {
		return failure(403, reason)
	}
	r.through = origin
	if origin != nil && apiPath(path) {
		return r.requirePrivateBrowser(path)
	}
	return response{}
}

func (r *request) requirePrivateBrowser(path string) response {
	if !openWithoutPairing(r.Method, path) && r.app.browsers.Holder(r.browserSecret()) == nil {
		return refused(auth.ErrNotPaired)
	}
	return response{}
}

func openWithoutPairing(method, path string) bool {
	return (method == "GET" || method == "HEAD") && path == apiRoot+"/browser" || method == "POST" && path == apiRoot+"/browser/pair"
}

func (r *request) browserSecret() *auth.BrowserSecret {
	key := headerASCII(r.Header.Get(proto.BrowserKeyHeader))
	if websocket(r.Header) && len(r.Header.Values(proto.BrowserKeyHeader)) == 0 {
	outer:
		for _, h := range r.values("Sec-WebSocket-Protocol") {
			for item := range strings.SplitSeq(h, ",") {
				if value, ok := strings.CutPrefix(strings.TrimSpace(item), proto.SocketKeyPrefix); ok {
					key = value
					break outer
				}
			}
		}
	}
	return auth.BrowserFrom(r.values("Cookie"), key)
}

func (row route) supports(method string) bool {
	return row.method == method || row.method == "GET" && method == "HEAD"
}

func (r *request) route(path string) *route {
	fixed := slices.ContainsFunc(r.app.routes, func(row route) bool { return row.path == path })
	var allow []string
	for i := range r.app.routes {
		row := &r.app.routes[i]
		if row.path != path && (fixed || !matches(row.path, path)) {
			continue
		}
		if !row.supports(r.Method) {
			allow = append(allow, row.method)
			if row.method == "GET" {
				allow = append(allow, "HEAD")
			}
			continue
		}
		return row
	}
	if len(allow) > 0 {
		r.out.Set("Allow", strings.Join(allow, ","))
	}
	return nil
}

func (r *request) authorize(level access, privateListener bool) response {
	if level == tool {
		if !r.directLoopback(privateListener) {
			return noToolEndpoint()
		}
		return response{}
	}
	if level != anyone && r.app.public != nil && r.who == nil {
		return r.unauthorized()
	}
	if level == paired && r.app.public == nil {
		r.pairedBy = r.app.browsers.Holder(r.browserSecret())
		if r.pairedBy == nil {
			return refused(auth.ErrNotPaired)
		}
	}
	if level == confirmed && len(r.Header.Values(proto.ConfirmHeader)) == 0 {
		return refused(auth.ErrMissing)
	}
	return response{}
}

func (r *request) parameters(pattern, path string) response {
	if strings.Contains(pattern, "{") {
		parts := strings.Split(path, "/")
		for i, key := range strings.Split(pattern, "/") {
			if strings.HasPrefix(key, "{") {
				name := key[1 : len(key)-1]
				value, err := url.PathUnescape(parts[i])
				if err != nil || !utf8.ValidString(value) {
					return plain(400, "Invalid URL: Invalid UTF-8 in `"+name+"`")
				}
				r.SetPathValue(name, value)
			}
		}
	}
	return response{}
}

func matches(pattern, path string) bool {
	if !strings.Contains(pattern, "{") {
		return pattern == path
	}
	for {
		want, more, rest := strings.Cut(pattern, "/")
		got, tail, ok := strings.Cut(path, "/")
		if rest != ok || want != got && (!strings.HasPrefix(want, "{") || got == "") {
			return false
		}
		if !rest {
			return true
		}
		pattern, path = more, tail
	}
}

func (r *request) health() response {
	if r.app.public != nil && r.who == nil {
		return jsonResponse(200, &proto.PublicHealth{Name: "calin", Auth: "required"})
	}
	h := proto.Health{Name: "calin"}
	if m := r.app.manager; m != nil {
		registry := m.Registry()
		h.Version, h.DryRun, h.Runners = Version, registry.DryRun(), registry.IDs()
		h.AdvisorProblem = registry.AdvisorProblem()
		if problem := m.GitHubProblem(r.Context()); problem != "" {
			h.GithubProblem = &problem
		}
	} else if r.app.health != nil {
		h = r.app.health(r.Context())
	}
	h.PrivateNetwork = r.app.privateStatus()
	return jsonResponse(200, &h)
}

func (r *request) memory() response {
	var home string
	if m := r.app.manager; m != nil {
		home = m.Store().Home().Root()
	}
	m, err := r.app.memory.read(r.Context(), home)
	if err != nil {
		return failure(503, "the memory use cannot be read on this system")
	}
	if manager := r.app.manager; manager != nil {
		m.CalinDisk = manager.DiskUse()
	}
	return jsonResponse(200, &m)
}
