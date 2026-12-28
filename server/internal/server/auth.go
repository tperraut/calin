package server

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/netip"
	"strings"

	"calin/internal/auth"
)

// WarmUp asks the sign-in provider for its configuration ahead of the first sign-in. When it fails,
// that sign-in asks again.
func (a *App) WarmUp(ctx context.Context) {
	if a.oidc == nil {
		return
	}
	if err := a.oidc.WarmUp(ctx); err != nil && ctx.Err() == nil {
		slog.Warn("the sign-in provider is not reachable yet; sign-in will retry", "reason", safeReason(err.Error()))
	}
}

func toolEndpoint(path string) bool {
	token, ok := strings.CutPrefix(path, apiRoot+"/mcp/")
	return ok && token != "" && !strings.Contains(token, "/")
}

func (r *request) values(name string) []string {
	values := r.Header.Values(name)
	out := make([]string, len(values))
	for i, value := range values {
		out[i] = headerASCII(value)
	}
	return out
}

func (a *App) setsSession(h http.Header) bool {
	for _, cookie := range h.Values("Set-Cookie") {
		if strings.HasPrefix(cookie, auth.SessionCookie+a.cookies.Suffix+"=") {
			return true
		}
	}
	return false
}

func (r *request) unauthorized() response {
	r.out.Set("WWW-Authenticate", "Bearer")
	return failure(401, "sign-in is required")
}

func (r *request) authenticate(path string) response {
	if r.app.public == nil || !apiPath(path) || toolEndpoint(path) {
		return response{}
	}
	r.who = r.app.store.AuthenticateRequest(r.values("Cookie"), r.values("Authorization"))
	health := path == apiRoot+"/health" && (r.Method == "GET" || r.Method == "HEAD")
	if r.who == nil && !health {
		return r.unauthorized()
	}
	return response{}
}

func (r *request) client() netip.Addr {
	peer := r.peer()
	if !peer.IsValid() {
		slog.Error("a request arrived without its peer address")
		return peer
	}
	return auth.ClientAddress(peer, r.values("X-Forwarded-For"))
}

func safeReason(reason string) string {
	if prefix, _, quoted := strings.Cut(reason, `"`); quoted {
		return prefix + "[redacted]"
	}
	return reason
}

func nextParameter(query string) string {
	values := formQuery(query)
	if len(values["next"]) == 1 {
		return values.Get("next")
	}
	return ""
}

const pageStart = `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Calin</title>
</head>
<body>
<h1>`
const pageEnd = `<p><a href="/">Back to Calin</a></p>
</body>
</html>
`

func failurePage(code int) response {
	return response{code: code, contentType: htmlType, body: []byte(pageStart + auth.LoginError{}.PublicMessage() + "</h1>\n" + pageEnd)}
}

func (r *request) redirect(location, cookie string) response {
	r.out.Set("Location", location)
	r.out.Add("Set-Cookie", cookie)
	return response{code: 303}
}

func (r *request) login() response {
	if r.app.oidc == nil {
		return plain(404, "not found")
	}
	client := r.client()
	if !client.IsValid() {
		return plain(500, "internal error")
	}
	start, err := r.app.oidc.BeginLogin(r.Context(), client, nextParameter(r.URL.RawQuery))
	if err != nil {
		slog.Warn("sign-in cannot start", "reason", safeReason(err.Error()))
		return response{code: 503, contentType: htmlType, body: []byte(pageStart + "Sign-in is temporarily unavailable</h1>\n<p>Please try again in a moment.</p>\n" + pageEnd)}
	}
	return r.redirect(start.AuthorizationURL(), start.SetCookie())
}

func (r *request) callback() response {
	a := r.app
	if a.oidc == nil {
		return plain(404, "not found")
	}
	defer r.out.Add("Set-Cookie", a.cookies.ClearPending())
	client := r.client()
	if !client.IsValid() {
		return plain(500, "internal error")
	}
	pending := a.cookies.Pending(r.values("Cookie"))
	login, err := a.oidc.FinishLogin(r.Context(), client, pending, auth.ParseCallback(r.URL.RawQuery))
	if err != nil {
		slog.Warn("sign-in failed", "reason", safeReason(err.Error()))
		if errors.Is(err, auth.ErrRateLimited) {
			return failurePage(429)
		}
		return failurePage(400)
	}
	session, err := a.store.CreateSession(login.Identity, headerASCII(r.UserAgent()))
	if err != nil {
		slog.Error("sign-in failed: the session could not be created", "error", err)
		return failurePage(500)
	}
	slog.Info("signed in", "identity", login.Identity.String())
	return r.redirect(login.Next, session.SetCookie())
}

func (r *request) logout() response {
	a := r.app
	if a.store == nil {
		return plain(404, "not found")
	}
	cookies := r.values("Cookie")
	who := a.store.AuthenticateSession(a.cookies.Session(cookies))
	_, err := a.store.SignOutRequest(cookies)
	a.revoked.signal()
	r.out.Add("Set-Cookie", a.cookies.ClearSession())
	if err != nil {
		slog.Error("a sign-out is not on disk yet", "error", err)
		return response{code: 500}
	}
	if who != nil {
		slog.Info("signed out", "identity", who.Identity.String())
	}
	return response{code: 204}
}
