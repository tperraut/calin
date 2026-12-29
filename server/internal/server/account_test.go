package server

import (
	"math"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"calin/internal/auth"
	"calin/internal/proto"
)

func session(t *testing.T, a *App, email string) string {
	t.Helper()
	id, err := auth.Email(email)
	check(t, err)
	s, err := a.store.CreateSession(id, "Test browser")
	check(t, err)
	return strings.SplitN(s.SetCookie(), ";", 2)[0]
}
func TestMillis(t *testing.T) {
	equal(t, millis(0), 0)
	equal(t, millis(123), 123000)
	equal(t, millis(math.MaxUint64), math.MaxInt64)
	equal(t, millis(math.MaxInt64/1000+1), math.MaxInt64)
}
func TestSessions(t *testing.T) {
	c := config(t, publicEnv())
	a := open(t, c)
	cookie := session(t, a, "alice@example.com")
	other := session(t, a, "bob@example.com")
	session(t, a, "alice@example.com")
	list, err := proto.UnmarshalList[proto.AuthSessionInfo](call(a, "GET", "/api/v1/auth/sessions", "", "Cookie", cookie).Body.Bytes())
	check(t, err)
	equal(t, len(list), 2)
	equal(t, list[0].Current, true)
	equal(t, list[1].Current, false)
	equal(t, *list[0].UserAgent, "Test browser")
	path := "/api/v1/auth/sessions/" + list[0].ID
	status(t, call(a, "DELETE", path, "", "Cookie", other), 404)
	c.Clock.(*auth.ManualClock).Advance(86401)
	w := call(a, "GET", "/api/v1/me", "", "Cookie", cookie)
	status(t, w, 200)
	equal(t, strings.HasPrefix(w.Header().Get("Set-Cookie"), cookie+";"), true)
	equal(t, call(a, "GET", "/api/v1/me", "", "Cookie", cookie).Header().Get("Set-Cookie"), "")
	c.Clock.(*auth.ManualClock).Advance(86401)
	w = call(a, "DELETE", path, "", "Cookie", cookie)
	status(t, w, 204)
	equal(t, len(w.Header().Values("Set-Cookie")), 1)
	equal(t, w.Header().Get("Set-Cookie"), auth.ClearSessionCookie())
	status(t, call(a, "GET", "/api/v1/me", "", "Cookie", cookie), 401)
}
func token(t *testing.T, a *App, cookie string) proto.CreatedDeviceToken {
	return read[proto.CreatedDeviceToken](t, call(a, "POST", "/api/v1/tokens", `{"name":" ci "}`, "Cookie", cookie), 201)
}
func TestDeviceTokens(t *testing.T) {
	c := config(t, publicEnv())
	a := open(t, c)
	cookie := session(t, a, "alice@example.com")
	other := session(t, a, "bob@example.com")
	first := token(t, a, cookie)
	equal(t, first.Info.CreatedAt, int64(c.Clock.Now()*1000))
	equal(t, first.Info.Name, "ci")
	c.Clock.(*auth.ManualClock).Advance(1)
	second := token(t, a, cookie)
	bearer := "Bearer " + first.Token
	w := call(a, "GET", "/api/v1/me", "", "Authorization", bearer)
	me := read[proto.Me](t, w, 200)
	equal(t, me.DeviceToken, true)
	equal(t, *me.Identity, "alice@example.com")
	for _, h := range [][]string{
		{"Cookie", auth.SessionCookie + "=" + first.Token},
		{"Cookie", auth.SessionCookie + "=" + strings.TrimPrefix(first.Token, auth.DeviceTokenPrefix)},
		{"Cookie", cookie + "; " + auth.SessionCookie + "=" + strings.Repeat("A", 43)},
		{"Cookie", first.Token},
		{"Cookie", cookie, "Authorization", "Bearer calin_wrong"},
		{"Cookie", cookie, "Authorization", "Basic abc", "Authorization", bearer},
		{"Authorization", first.Token}, {"Authorization", bearer, "Authorization", bearer},
		{"X-Api-Key", bearer}, {"X-Authorization", bearer}, {"Proxy-Authorization", bearer}, {"Sec-WebSocket-Protocol", first.Token},
	} {
		status(t, call(a, "GET", "/api/v1/me?token="+first.Token, "", h...), 401)
	}
	for _, key := range []string{"access_token", "authorization", "bearer"} {
		status(t, call(a, "GET", "/api/v1/me?"+key+"="+first.Token, ""), 401)
	}
	status(t, call(a, "POST", "/api/v1/tokens", `{"name":"ci"}`, "Authorization", bearer), 403)
	w = call(a, "GET", "/api/v1/tokens", "", "Cookie", cookie)
	list, err := proto.UnmarshalList[proto.DeviceTokenInfo](w.Body.Bytes())
	check(t, err)
	equal(t, len(list), 2)
	equal(t, list[0].ID, second.Info.ID)
	equal(t, list[1].ID, first.Info.ID)
	equal(t, *list[1].LastUsedAt, int64(c.Clock.Now()*1000))
	equal(t, strings.Contains(w.Body.String(), first.Token), false)
	equal(t, call(a, "GET", "/api/v1/tokens", "", "Cookie", other).Body.String(), "[]")
	path := "/api/v1/tokens/" + first.Info.ID
	status(t, call(a, "DELETE", path, "", "Cookie", other), 404)
	status(t, call(a, "DELETE", path, "", "Authorization", bearer), 204)
	status(t, call(a, "GET", "/api/v1/me", "", "Authorization", bearer), 401)
	status(t, call(a, "DELETE", path, "", "Cookie", cookie), 404)
}
func TestTokenNames(t *testing.T) {
	a := open(t, config(t, publicEnv()))
	cookie := session(t, a, "alice@example.com")
	for _, bad := range []string{"", " ", `a\nb`, `a\u0000b`, strings.Repeat("é", 81)} {
		w := call(a, "POST", "/api/v1/tokens", `{"name":"`+bad+`"}`, "Cookie", cookie)
		status(t, w, 400)
		equal(t, w.Body.String(), `{"error":"the name must be 1 to 80 characters, without control characters"}`)
	}
	for i := range 100 {
		name := strings.Repeat("é", 1+i%80)
		status(t, call(a, "POST", "/api/v1/tokens", `{"name":"`+name+`"}`, "Cookie", cookie), 201)
	}
	w := call(a, "POST", "/api/v1/tokens", `{"name":"ci"}`, "Cookie", cookie)
	status(t, w, 409)
	equal(t, w.Body.String(), `{"error":"this identity already has 100 device tokens"}`)
}
func TestRevokeDiskError(t *testing.T) {
	logs := logged(t)
	c := config(t, publicEnv())
	a := open(t, c)
	cookie := session(t, a, "alice@example.com")
	device := token(t, a, cookie)
	other := session(t, a, "alice@example.com")
	id := a.store.AuthenticateRequest([]string{other}, nil).ID
	path := filepath.Join(c.Home, AuthFile)
	check(t, os.Rename(path, path+".old"))
	check(t, os.Mkdir(path, 0700))
	status(t, call(a, "DELETE", "/api/v1/tokens/"+device.Info.ID, "", "Cookie", cookie), 500)
	status(t, call(a, "DELETE", "/api/v1/auth/sessions/"+id, "", "Cookie", cookie), 500)
	status(t, call(a, "GET", "/api/v1/me", "", "Cookie", other), 401)
	status(t, call(a, "DELETE", "/api/v1/tokens/"+device.Info.ID, "", "Cookie", cookie), 500)
	status(t, call(a, "GET", "/api/v1/me", "", "Authorization", "Bearer "+device.Token), 401)
	out := call(a, "POST", "/auth/logout", "", "Cookie", cookie)
	status(t, out, 500)
	requireLog(t, logs, "ERROR", "a revocation is not on disk yet", "error=")
	requireLog(t, logs, "ERROR", "a sign-out is not on disk yet", "error=")
	equal(t, out.Header().Get("Set-Cookie"), auth.ClearSessionCookie())
	status(t, call(a, "GET", "/api/v1/me", "", "Cookie", cookie), 401)
	check(t, os.Rename(path, path+".failed"))
	check(t, os.Rename(path+".old", path))
	status(t, call(a, "POST", "/auth/logout", "", "Cookie", cookie), 204)
	data, err := os.ReadFile(path)
	check(t, err)
	equal(t, strings.Contains(string(data), "token_sha256"), false)
}
func TestAllowList(t *testing.T) {
	e := publicEnv()
	c := config(t, e)
	a := open(t, c)
	cookie := session(t, a, "alice@example.com")
	device := token(t, a, cookie)
	e[auth.EnvAllowedUsers] = "bob@example.com"
	a = open(t, c)
	status(t, call(a, "GET", "/api/v1/me", "", "Cookie", cookie), 401)
	status(t, call(a, "GET", "/api/v1/me", "", "Authorization", "Bearer "+device.Token), 401)
}

func TestTokenStoreRefusals(t *testing.T) {
	c := config(t, publicEnv())
	a := open(t, c)
	check(t, os.Mkdir(filepath.Join(c.Home, AuthFile), 0700))
	for _, tc := range []struct {
		email string
		code  int
		body  string
	}{
		{"mallory@example.com", 401, `{"error":"sign-in is required"}`},
		{"alice@example.com", 500, `{"error":"internal error"}`},
	} {
		id, err := auth.Email(tc.email)
		check(t, err)
		raw := httptest.NewRequest("POST", "/api/v1/tokens", strings.NewReader(`{"name":"phone"}`))
		raw.Header.Set("Content-Type", "application/json")
		r := request{Request: raw, app: a, who: &auth.Authenticated{Identity: id}}
		res := r.createToken()
		equal(t, res.code, tc.code)
		equal(t, string(res.body), tc.body)
	}
}
