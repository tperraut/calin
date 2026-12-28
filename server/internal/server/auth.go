package server

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/netip"
	"net/url"
	"strings"

	"calin/internal/auth"
)

func (a *App) WarmUp(ctx context.Context) error {
	if a.oidc == nil {
		return nil
	}
	return a.oidc.WarmUp(ctx)
}

func toolEndpoint(path string) bool {
	token, ok := strings.CutPrefix(path, apiRoot+"/mcp/")
	return ok && token != "" && !strings.Contains(token, "/")
}

func (r *request) values(name string) []string {
	values := r.Header.Values(name)
	out := make([]string, len(values))
	for i, value := range values {
		out[i] = authorityASCII(value)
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

func (r *request) client() netip.Addr {
	return auth.ClientAddress(r.peer(), r.values("X-Forwarded-For"))
}

func nextParameter(query string) string {
	values, _ := url.ParseQuery(strings.ReplaceAll(query, ";", "%3B"))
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
	return response{code, htmlType, []byte(pageStart + auth.LoginError{}.PublicMessage() + "</h1>\n" + pageEnd)}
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
	if !r.peer().IsValid() {
		return plain(500, "internal error")
	}
	start, err := r.app.oidc.BeginLogin(r.Context(), r.client(), nextParameter(r.URL.RawQuery))
	if err != nil {
		return response{503, htmlType, []byte(pageStart + "Sign-in is temporarily unavailable</h1>\n<p>Please try again in a moment.</p>\n" + pageEnd)}
	}
	return r.redirect(start.AuthorizationURL(), start.SetCookie())
}

func (r *request) callback() response {
	a := r.app
	if a.oidc == nil {
		return plain(404, "not found")
	}
	defer r.out.Add("Set-Cookie", a.cookies.ClearPending())
	if !r.peer().IsValid() {
		return plain(500, "internal error")
	}
	pending := a.cookies.Pending(r.values("Cookie"))
	login, err := a.oidc.FinishLogin(r.Context(), r.client(), pending, auth.ParseCallback(r.URL.RawQuery))
	if err != nil {
		if errors.Is(err, auth.ErrRateLimited) {
			return failurePage(429)
		}
		if errors.Is(err, auth.ErrStateMismatch) {
			slog.Warn("sign-in failed", "reason", auth.ErrStateMismatch)
		}
		return failurePage(400)
	}
	session, err := a.store.CreateSession(login.Identity, authorityASCII(r.UserAgent()))
	if err != nil {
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
		return response{code: 500}
	}
	if who != nil {
		slog.Info("signed out", "identity", who.Identity.String())
	}
	return response{code: 204}
}
