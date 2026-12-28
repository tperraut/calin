package server

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	"calin/internal/auth"
)

func TestNext(t *testing.T) {
	equal(t, nextParameter("next=%2Fa%zz;b"), "/a%zz;b")
	equal(t, nextParameter("next=/a&next=%"), "")
	for query, want := range map[string]string{"": "", "other=1": "", "next=%2Fsessions%2F42%3Ftab%3Ddiff": "/sessions/42?tab=diff", "next=/a&next=/b": "", "next=/a&next=/a": ""} {
		equal(t, nextParameter(query), want)
	}
}

type provider struct {
	idToken    atomic.Value
	down       atomic.Bool
	stranger   atomic.Bool
	unverified atomic.Bool
	issuer     string
	key        *ecdsa.PrivateKey
}

func (p *provider) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if p.down.Load() {
		w.WriteHeader(503)
		return
	}
	b64 := base64.RawURLEncoding.EncodeToString
	w.Header().Set("Content-Type", "application/json")
	switch r.URL.Path {
	case "/.well-known/openid-configuration":
		fmt.Fprintf(w, `{"issuer":"%[1]s","authorization_endpoint":"%[1]s/login","token_endpoint":"%[1]s/token","jwks_uri":"%[1]s/keys"}`, p.issuer)
	case "/keys":
		key, _ := p.key.PublicKey.Bytes()
		fmt.Fprintf(w, `{"keys":[{"kty":"EC","kid":"one","crv":"P-256","alg":"ES256","x":"%s","y":"%s"}]}`, b64(key[1:33]), b64(key[33:]))
	case "/token":
		nonce := r.FormValue("code")
		if nonce == "invalid" {
			w.WriteHeader(400)
			return
		}
		claims := fmt.Sprintf(`{"iss":"%s","aud":"app","nonce":"%s","exp":1800001000,"iat":1800000000,"sub":"alice","email":"alice@example.com","email_verified":true}`, p.issuer, nonce)
		if p.stranger.Load() {
			claims = strings.ReplaceAll(claims, "alice", "mallory")
		}
		if p.unverified.Load() {
			claims = strings.ReplaceAll(claims, "true", "false")
		}
		msg := b64([]byte(`{"alg":"ES256","kid":"one"}`)) + "." + b64([]byte(claims))
		sum := sha256.Sum256([]byte(msg))
		x, y, err := ecdsa.Sign(rand.Reader, p.key, sum[:])
		if err != nil {
			w.WriteHeader(500)
			return
		}
		sig := make([]byte, 64)
		x.FillBytes(sig[:32])
		y.FillBytes(sig[32:])
		token := msg + "." + b64(sig)
		p.idToken.Store(token)
		fmt.Fprintf(w, `{"id_token":"%s"}`, token)
	default:
		w.WriteHeader(404)
	}
}
func fakeLogin(t *testing.T) (*App, *provider, *auth.ManualClock) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	check(t, err)
	p := &provider{key: key}
	srv := httptest.NewServer(p)
	t.Cleanup(srv.Close)
	p.issuer = srv.URL
	e := publicEnv()
	e[auth.EnvIssuer] = srv.URL
	e[auth.EnvClientSecret] = "private-client-secret"
	e["CALIN_INSTANCE"] = "go"
	c := config(t, e)
	c.Dev = true
	return open(t, c), p, c.Clock.(*auth.ManualClock)
}
func start(t *testing.T, a *App, next string) (string, string) {
	t.Helper()
	w := call(a, "GET", "/auth/login?next="+url.QueryEscape(next), "")
	status(t, w, 303)
	u, err := url.Parse(w.Header().Get("Location"))
	check(t, err)
	q := u.Query()
	equal(t, q.Get("redirect_uri"), site+"/auth/callback")
	equal(t, q.Get("code_challenge_method"), "S256")
	if q.Get("nonce") == "" || q.Get("state") == "" {
		t.Fatal("missing login parameters")
	}
	cookie := w.Header().Get("Set-Cookie")
	equal(t, strings.HasPrefix(cookie, auth.PendingLoginCookie+"_go="), true)
	equal(t, strings.HasSuffix(cookie, "; Path=/auth; Max-Age=600; HttpOnly; Secure; SameSite=Lax"), true)
	return strings.Split(cookie, ";")[0], "/auth/callback?state=" + q.Get("state") + "&code=" + q.Get("nonce")
}
func TestSignIn(t *testing.T) {
	logs := logged(t)
	a, provider, _ := fakeLogin(t)
	for next, want := range map[string]string{"/tasks/42?x=3": "/tasks/42?x=3", "https://evil.example/": "/", "//evil.example": "/", "/\\evil": "/"} {
		pending, path := start(t, a, next)
		status(t, call(a, "GET", path, "", "User-Agent", "private-user-agent", "Authorization", "Bearer private-auth-key"), 400)
		w := call(a, "GET", path, "", "Cookie", pending)
		status(t, w, 303)
		equal(t, w.Header().Get("Location"), want)
		cookies := w.Header().Values("Set-Cookie")
		equal(t, len(cookies), 2)
		equal(t, cookies[1], a.cookies.ClearPending())
		equal(t, strings.HasPrefix(cookies[0], auth.SessionCookie+"_go="), true)
		equal(t, strings.HasSuffix(cookies[0], "; Path=/; Max-Age=2592000; HttpOnly; Secure; SameSite=Lax"), true)
		cookie := strings.Split(cookies[0], ";")[0]
		status(t, call(a, "GET", path, "", "Cookie", pending), 400)
		status(t, call(a, "GET", "/api/v1/me", "", "Cookie", cookie), 200)
		status(t, call(a, "GET", "/api/v1/me", "", "Cookie", strings.Replace(cookie, "_go=", "=", 1)), 401)
		d := token(t, a, cookie)
		status(t, call(a, "DELETE", "/api/v1/tokens/"+d.Info.ID, "", "Cookie", cookie), 204)
		w = call(a, "POST", "/auth/logout", "", "Cookie", cookie)
		status(t, w, 204)
		equal(t, w.Header().Get("Set-Cookie"), a.cookies.ClearSession())
		status(t, call(a, "GET", "/api/v1/me", "", "Cookie", cookie), 401)
		callback, err := url.Parse(path)
		check(t, err)
		for _, secret := range []string{
			"private-client-secret", "private-user-agent", "private-auth-key", provider.idToken.Load().(string),
			provider.issuer + "/login", callback.Query().Get("state"), callback.Query().Get("code"),
			auth.SessionCookie, auth.PendingLoginCookie, strings.Split(cookie, "=")[1], strings.Split(pending, "=")[1],
			d.Token, "Bearer ", "/auth/callback?", "/auth/login?",
		} {
			if strings.Contains(logs.String(), secret) {
				t.Fatal("credential in log")
			}
		}
	}
	for _, msg := range []string{`"signed in" identity=alice@example.com`, `"signed out" identity=alice@example.com`} {
		equal(t, strings.Count(logs.String(), msg), 4)
	}
}

func TestCallbackFailure(t *testing.T) {
	logs := logged(t)
	a, p, clock := fakeLogin(t)
	p.down.Store(true)
	w := call(a, "GET", "/auth/login", "")
	status(t, w, 503)
	requireLog(t, logs, "WARN", "sign-in cannot start", "reason=")
	equal(t, strings.Contains(w.Body.String(), "Sign-in is temporarily unavailable"), true)
	p.down.Store(false)
	clock.Advance(2)
	var page string
	for i := range 15 {
		pending, path := start(t, a, "/")
		w := call(a, "GET", path+"&state=do-not-echo", "", "Cookie", pending)
		status(t, w, 400)
		if i == 0 {
			page = w.Body.String()
			equal(t, strings.Contains(page, "Sign-in failed. Please try again."), true)
			equal(t, strings.Contains(page, `href="/"`), true)
			equal(t, strings.Contains(page, "do-not-echo"), false)
		}
		equal(t, w.Header().Get("Content-Type"), "text/html; charset=utf-8")
		equal(t, w.Body.String(), page)
		equal(t, len(w.Header().Values("Set-Cookie")), 1)
		equal(t, w.Header().Get("Set-Cookie"), a.cookies.ClearPending())
		if i == 9 {
			clock.Advance(600)
		}
	}
	for i := range 12 {
		pending, path := start(t, a, "/")
		w := call(a, "GET", strings.Split(path, "&")[0]+"&code=wrong", "", "Cookie", pending, "X-Forwarded-For", "192.0.2.1, 192.0.2.2")
		if i < 10 {
			status(t, w, 400)
		} else {
			status(t, w, 429)
		}
		equal(t, w.Body.String(), page)
	}
	pending, path := start(t, a, "/")
	status(t, call(a, "GET", path, "", "Cookie", pending, "X-Forwarded-For", "192.0.2.1"), 303)
	requireLog(t, logs, "WARN", "sign-in failed", auth.ErrRateLimited.Error())
}

func TestRefusedLogin(t *testing.T) {
	logs := logged(t)
	a, p, _ := fakeLogin(t)
	refuse := func(pending, path string) {
		t.Helper()
		w := call(a, "GET", path, "", "Cookie", pending, "User-Agent", "MARKER", "Referer", "https://evil.example/MARKER")
		status(t, w, 400)
		equal(t, w.Body.String(), pageStart+"Sign-in failed. Please try again.</h1>\n"+pageEnd)
		equal(t, len(w.Header().Values("Set-Cookie")), 1)
		equal(t, w.Header().Get("Set-Cookie"), a.cookies.ClearPending())
		for _, marker := range []string{"MARKER", "script%3E", "<script>"} {
			equal(t, strings.Contains(fmt.Sprint(w.Header()), marker), false)
		}
	}
	pending, path := start(t, a, "/")
	refuse(pending, "/auth/callback?state=MARKER&code=%3Cscript%3E")
	refuse(pending, path)
	refuse("", path)
	refuse("", "/auth/callback")
	for _, code := range []string{"code=invalid", "error=access_denied&error_description=MARKER", "error=MARKER", "code=wrong"} {
		pending, path = start(t, a, "/")
		refuse(pending, strings.Split(path, "&")[0]+"&"+code)
	}
	for _, problem := range []*atomic.Bool{&p.stranger, &p.unverified, &p.down} {
		pending, path = start(t, a, "/")
		problem.Store(true)
		refuse(pending, path)
		problem.Store(false)
	}
	id, err := auth.Email("alice@example.com")
	check(t, err)
	equal(t, len(a.store.ListSessions(id)), 0)
	equal(t, strings.Contains(logs.String(), "MARKER"), false)
	requireLog(t, logs, "WARN", "sign-in failed", "the code was not exchanged")
}
