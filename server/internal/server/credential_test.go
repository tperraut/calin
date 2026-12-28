package server

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"calin/internal/proto"
)

func TestCredentialLifetime(t *testing.T) {
	for _, env := range []environment{nil, publicEnv()} {
		a := open(t, config(t, env))
		ctx, stop := context.WithCancel(t.Context())
		defer stop()
		var current, other *request
		var revoke func()
		if env == nil {
			h := pair(t, a, local, "")
			second := pair(t, a, local, issueCode(t, a, h))
			holder := func(headers []string) *request {
				raw := httptest.NewRequest("GET", "/", nil)
				raw.Header.Set("Cookie", headers[5])
				raw.Header.Set(proto.BrowserKeyHeader, headers[7])
				r := &request{Request: raw, app: a}
				r.pairedBy = a.browsers.Holder(r.browserSecret())
				return r
			}
			current, other = holder(h), holder(second)
			id := a.browsers.List(current.pairedBy)[0].ID
			revoke = func() { status(t, call(a, "DELETE", "/api/v1/browsers/"+id, "", second...), 204) }
		} else {
			cookie := session(t, a, "alice@example.com")
			d := token(t, a, cookie)
			current = &request{app: a, who: a.store.AuthenticateRequest(nil, []string{"Bearer " + d.Token})}
			other = &request{app: a, who: a.store.AuthenticateRequest([]string{cookie}, nil)}
			revoke = func() { status(t, call(a, "DELETE", "/api/v1/tokens/"+d.Info.ID, "", "Cookie", cookie), 204) }
		}
		one, two := current.credentialContext(ctx), other.credentialContext(ctx)
		if one.Err() != nil || two.Err() != nil {
			t.Fatal("closed live credential")
		}
		revoke()
		select {
		case <-one.Done():
		case <-time.After(time.Second):
			t.Fatal("revoked credential stayed open")
		}
		if two.Err() != nil {
			t.Fatal("revoked another credential")
		}
		if current.credentialContext(ctx).Err() == nil {
			t.Fatal("revoked credential reopened")
		}
		stop()
	}
}
func TestOpenWithoutPairing(t *testing.T) {
	for _, req := range []string{"GET /api/v1/browser", "HEAD /api/v1/browser", "POST /api/v1/browser/pair", "POST /api/v1/browser", "GET /api/v1/browser/pair", "POST /api/v1/browser/codes", "GET /api/v1/browsers", "GET /api/v1/browser/", "GET /api/v1/browser?x=1", "GET /api/v1/health", "GET /api/v1/me", "GET /api/v1/ws", "GET /api/browser", "GET /browser", "GET /api/v1/browser/../sessions"} {
		method, path, _ := strings.Cut(req, " ")
		equal(t, openWithoutPairing(method, path), req == "GET /api/v1/browser" || req == "HEAD /api/v1/browser" || req == "POST /api/v1/browser/pair")
	}
}

func TestSessionSocket(t *testing.T) {
	for _, action := range []string{"logout", "revoke", "already-revoked", "recheck", "shutdown"} {
		t.Run(action, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				a := open(t, config(t, publicEnv()))
				cookie := session(t, a, "alice@example.com")
				who := a.store.AuthenticateRequest([]string{cookie}, nil)
				parent, stop := context.WithCancel(t.Context())
				defer stop()
				r := &request{app: a, who: who}
				socket := r.credentialContext(parent)
				synctest.Wait()
				equal(t, socket.Err(), nil)
				switch action {
				case "logout":
					status(t, call(a, "POST", "/auth/logout", "", "Cookie", cookie), 204)
				case "revoke":
					status(t, call(a, "DELETE", apiRoot+"/auth/sessions/"+who.ID, "", "Cookie", cookie), 204)
				case "already-revoked":
					other := session(t, a, "alice@example.com")
					_, err := a.store.RevokeSession(who.Identity, who.ID)
					check(t, err)
					status(t, call(a, "DELETE", apiRoot+"/auth/sessions/"+who.ID, "", "Cookie", other), 404)
				case "recheck":
					_, err := a.store.RevokeSession(who.Identity, who.ID)
					check(t, err)
					time.Sleep(time.Minute - time.Nanosecond)
					equal(t, socket.Err(), nil)
					time.Sleep(time.Nanosecond)
				case "shutdown":
					check(t, a.Close())
				}
				synctest.Wait()
				equal(t, socket.Err(), context.Canceled)
			})
		})
	}
}
