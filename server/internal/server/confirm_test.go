package server

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"calin/internal/auth"
	"calin/internal/proto"
)

func pair(t *testing.T, a *App, host, code string) []string {
	t.Helper()
	origin := "http://" + host
	if host == "proxy.example" {
		origin = "https://" + host
	}
	body := "{}"
	if code != "" {
		body = `{"code":"` + code + `"}`
	}
	w := call(a, "POST", "/api/v1/browser/pair", body, "Host", host, "Origin", origin, "User-Agent", "browser")
	key := read[proto.BrowserKey](t, w, 201)
	cookie := w.Header().Get("Set-Cookie")
	equal(t, strings.HasPrefix(cookie, auth.BrowserCookie+a.cookies.Suffix+"="), true)
	equal(t, strings.Contains(cookie, "; Secure"), host == "proxy.example")
	equal(t, strings.Contains(cookie, "; Path=/api; Max-Age=34560000; HttpOnly; SameSite=Strict"), true)
	return []string{"Host", host, "Origin", origin, "Cookie", strings.Split(cookie, ";")[0], proto.BrowserKeyHeader, key.Key}
}
func issueCode(t *testing.T, a *App, headers []string) string {
	t.Helper()
	return read[proto.PairingCode](t, call(a, "POST", "/api/v1/browser/codes", "", headers...), 201).Code
}
func TestPairing(t *testing.T) {
	c := config(t, environment{"CALIN_INSTANCE": "go"})
	a := open(t, c)
	for _, h := range [][]string{nil, {"Origin", "http://localhost:42"}} {
		status(t, call(a, "POST", "/api/v1/browser/pair", "{}", h...), 403)
	}
	equal(t, read[proto.BrowserStatus](t, call(a, "GET", "/api/v1/browser", ""), 200), proto.BrowserStatus{First: true})
	first := pair(t, a, local, "")
	equal(t, read[proto.BrowserStatus](t, call(a, "GET", "/api/v1/browser", "", first...), 200), proto.BrowserStatus{Paired: true})
	for _, headers := range [][]string{nil, first[:6], first[6:], append([]string{"Cookie", first[5]}, "Sec-WebSocket-Protocol", proto.SocketKeyPrefix+first[7])} {
		status(t, call(a, "GET", "/api/v1/browsers", "", headers...), 403)
		status(t, call(a, "POST", "/api/v1/browser/codes", "", headers...), 403)
	}
	status(t, call(a, "GET", "/api/v1/browsers", "", "Cookie", first[5], "Upgrade", "websocket", "Sec-WebSocket-Protocol", "calin, "+proto.SocketKeyPrefix+first[7]), 200)
	status(t, call(a, "POST", "/api/v1/browser/pair", "{}", first[:4]...), 403)
	status(t, call(a, "POST", "/api/v1/browser/pair", "{}", first...), 204)
	code := issueCode(t, a, first)
	second := pair(t, a, local, code)
	status(t, call(a, "POST", "/api/v1/browser/pair", `{"code":"`+code+`"}`, first[:4]...), 403)
	a = open(t, c)
	list, err := proto.UnmarshalList[proto.PairedBrowserInfo](call(a, "GET", "/api/v1/browsers", "", second...).Body.Bytes())
	check(t, err)
	equal(t, len(list), 2)
	equal(t, list[0].Current, true)
	equal(t, *list[0].PairedWith, proto.PairedWithCode)
	equal(t, *list[1].PairedWith, proto.PairedWithFirst)
	equal(t, *list[0].UserAgent, "browser")
	path := "/api/v1/browsers/" + list[0].ID
	status(t, call(a, "DELETE", path, "", first[4:]...), 403)
	w := call(a, "DELETE", path, "", first...)
	status(t, w, 204)
	equal(t, w.Header().Get("Set-Cookie"), "")
	status(t, call(a, "GET", "/api/v1/browsers", "", second...), 403)
	status(t, call(a, "DELETE", path, "", first...), 404)
	path = "/api/v1/browsers/" + list[1].ID
	status(t, call(a, "DELETE", path, "", first...), 409)
	pair(t, a, local, issueCode(t, a, first))
	w = call(a, "DELETE", path, "", first...)
	status(t, w, 204)
	equal(t, w.Header().Get("Set-Cookie"), a.cookies.ClearBrowser())
}
func TestLocked(t *testing.T) {
	c := config(t, nil)
	file := filepath.Join(c.Home, BrowsersFile)
	check(t, os.WriteFile(file, []byte("not json"), 0600))
	a := open(t, c)
	w := call(a, "POST", "/api/v1/browser/pair", "{}", "Origin", "http://"+local)
	status(t, w, 409)
	equal(t, strings.Contains(w.Body.String(), "browsers.json"), true)
	equal(t, w.Header().Get("Set-Cookie"), "")
	status(t, call(a, "POST", "/api/v1/browser/codes", ""), 403)
	data, err := os.ReadFile(file)
	check(t, err)
	equal(t, string(data), "not json")
}
func TestPrivatePairing(t *testing.T) {
	logs := logged(t)
	a := open(t, config(t, privateEnv()))
	h := []string{"Host", tail, "Origin", "http://" + tail}
	equal(t, read[proto.BrowserStatus](t, call(a, "GET", "/api/v1/browser", "", h...), 200), proto.BrowserStatus{PrivateOrigin: true})
	status(t, call(a, "HEAD", "/api/v1/browser", "", h...), 200)
	status(t, call(a, "POST", "/api/v1/browser/pair", "{}", h...), 403)
	first := pair(t, a, local, "")
	for _, host := range []string{tail, "proxy.example"} {
		other := pair(t, a, host, issueCode(t, a, first))
		equal(t, read[proto.BrowserStatus](t, call(a, "GET", "/api/v1/browser", "", other...), 200), proto.BrowserStatus{Paired: true, PrivateOrigin: true})
		status(t, call(a, "GET", "/api/v1/me", "", other...), 200)
	}
	for _, ip := range []string{"100.64.0.9", "fd7a:115c:a1e0::1", "fd7a:115c:a1e0::2"} {
		for i := range 11 {
			w := call(a, "POST", "/api/v1/browser/pair", `{"code":"bad"}`, append(h, "X-Forwarded-For", ip)...)
			if i == 10 {
				status(t, w, 429)
				requireLog(t, logs, "WARN", "pairing attempts from one address are over the limit")
			} else {
				status(t, w, 403)
			}
		}
	}
}
func TestConfirm(t *testing.T) {
	logs := logged(t)
	const body = `{"action":"forget_attachment","attachment_id":"x"}`
	for _, env := range []environment{nil, publicEnv()} {
		c := config(t, env)
		a := open(t, c)
		var h, other []string
		if env == nil {
			h = pair(t, a, local, "")
			other = pair(t, a, local, issueCode(t, a, h))
			for _, headers := range [][]string{nil, h[:4], h[:6], append(h[:4:4], h[6:]...)} {
				status(t, call(a, "POST", "/api/v1/confirmations", body, headers...), 403)
			}
		} else {
			cookie := session(t, a, "alice@example.com")
			h = []string{"Host", public, "Origin", site, "Cookie", cookie}
			other = []string{"Host", public, "Origin", site, "Cookie", session(t, a, "alice@example.com")}
			d := token(t, a, cookie)
			status(t, call(a, "POST", "/api/v1/confirmations", body, "Host", public, "Origin", site, "Authorization", "Bearer "+d.Token), 403)
			status(t, call(a, "GET", "/api/v1/browsers", "", h...), 409)
			status(t, call(a, "DELETE", "/api/v1/browsers/x", "", h...), 409)
			status(t, call(a, "POST", "/api/v1/browser/pair", "{}", h...), 409)
		}
		a.routes = append(a.routes, route{"DELETE", apiRoot + "/test-attachments/{id}", confirmed, func(r *request) response {
			if bad := r.redeem(&proto.ConfirmForgetAttachment{AttachmentID: r.PathValue("id")}); bad.code != 0 {
				return bad
			}
			return response{code: 204}
		}})
		issue := func() string {
			return read[proto.Confirmation](t, call(a, "POST", "/api/v1/confirmations", body, h...), 201).Token
		}
		use := func(id string, headers []string, token string, want int) {
			t.Helper()
			status(t, call(a, "DELETE", "/api/v1/test-attachments/"+id, "", append(headers, proto.ConfirmHeader, token)...), want)
		}
		status(t, call(a, "DELETE", "/api/v1/test-attachments/x", "", h...), 403)
		token := issue()
		use("x", h, token, 204)
		use("x", h, token, 403)
		use("y", h, issue(), 403)
		use("x", other, issue(), 403)
		requireLog(t, logs, "WARN", "a confirmed action was refused", auth.ErrOtherHolder.Error())
		token = issue()
		c.Clock.(*auth.ManualClock).Advance(600)
		use("x", h, token, 403)
	}
}
func TestRefusals(t *testing.T) {
	for _, err := range []error{auth.ErrUnknown, auth.ErrOtherHolder, auth.ErrOtherAction} {
		r := refused(err)
		equal(t, r.code, 403)
		equal(t, string(r.body), `{"error":"this confirmation is not valid for this action"}`)
	}
	for err, want := range map[error]int{auth.ErrMissing: 403, auth.ErrExpired: 403, auth.ErrNotPaired: 403, auth.ErrAlreadyPaired: 403, auth.ErrWrongCode: 403, auth.ErrTooManyBrowsers: 403, auth.ErrUnknownBrowser: 404, auth.ErrLastBrowser: 409, auth.ErrLocked: 409, auth.ErrNotSaved: 500, auth.ErrRandom: 500} {
		equal(t, refused(err).code, want)
	}
}

func TestPairedOrigin(t *testing.T) {
	a := open(t, config(t, nil))
	h := pair(t, a, local, "")
	for path, body := range map[string]string{"confirmations": `{"action":"forget_attachment","attachment_id":"x"}`, "browser/codes": ""} {
		t.Run(path, func(t *testing.T) {
			for name, origin := range map[string][]string{"missing": nil, "other-port": {"Origin", "http://127.0.0.1:4681"}} {
				t.Run(name, func(t *testing.T) {
					status(t, call(a, "POST", apiRoot+"/"+path, body, append(h[4:], origin...)...), 403)
				})
			}
			status(t, call(a, "POST", apiRoot+"/"+path, body, h...), 201)
		})
	}
}

func TestDirectPeerRateLimit(t *testing.T) {
	a := open(t, config(t, privateEnv()))
	for i := range 11 {
		r := httptest.NewRequest("POST", apiRoot+"/browser/pair", strings.NewReader(`{"code":"bad"}`))
		r.Host = tail
		r.RemoteAddr = "100.64.0.2:9876"
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Origin", "http://"+tail)
		r.Header.Set("X-Forwarded-For", "192.0.2."+strconv.Itoa(i+1))
		w := httptest.NewRecorder()
		a.serve(w, r, true)
		if i == 10 {
			status(t, w, 429)
		} else {
			status(t, w, 403)
		}
	}
}
