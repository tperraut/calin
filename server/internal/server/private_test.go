package server

import (
	"calin/internal/auth"
	"net/http/httptest"
	"strings"
	"testing"
)

const tail = "100.64.0.5:4680"

func privateEnv() environment {
	return environment{auth.EnvPrivateURLs: "http://" + tail + ",http://machine:4680,https://proxy.example"}
}
func TestPrivatePlacement(t *testing.T) {
	a := open(t, config(t, privateEnv()))
	for _, host := range []string{tail, "machine:4680", "MACHINE:4680", "proxy.example", local, "evil.example"} {
		for _, peer := range []string{"127.0.0.1:1234", "100.64.0.1:12", "[fd7a:115c:a1e0::12]:1234", "192.168.1.1:44", ""} {
			for _, path := range []string{"/", "/api/v1/me"} {
				r := httptest.NewRequest("GET", path, nil)
				r.Host = host
				r.RemoteAddr = peer
				w := httptest.NewRecorder()
				a.serve(w, r, true)
				switch {
				case peer == "" || strings.HasPrefix(peer, "192."):
					status(t, w, 403)
					equal(t, w.Body.String(), `{"error":"this address answers the private network only"}`)
				case host == local || host == "evil.example" || host == "proxy.example":
					status(t, w, 403)
					equal(t, w.Body.String(), `{"error":"this server does not answer for that host"}`)
				case path == "/":
					status(t, w, 200)
				default:
					status(t, w, 403)
					equal(t, w.Body.String(), `{"error":"this browser is not paired with Calin: pair it in Settings, This browser"}`)
				}
			}
		}
	}
	for _, name := range []string{"Forwarded", "X-Forwarded-For", "X-Forwarded-Host", "X-Forwarded-Proto", "X-Real-IP"} {
		w := call(a, "GET", "/api/v1/me", "", name, "")
		status(t, w, 403)
		equal(t, w.Body.String(), `{"error":"a forwarded request must name a private origin"}`)
	}
	for _, method := range []string{"POST", "GET"} {
		for _, origin := range []string{"http://" + local, "http://machine:4680", "https://" + tail, "null"} {
			w := call(a, method, "/api/v1/me", "", "Host", tail, "Upgrade", "websocket", "Origin", origin)
			status(t, w, 403)
			equal(t, w.Body.String(), `{"error":"requests from this origin are not allowed"}`)
		}
	}
}
