package server

import (
	"calin/internal/auth"
	"net/http"
	"strings"
	"testing"
)

func TestSocketSource(t *testing.T) {
	config, err := auth.ParsePrivate("http://100.64.0.5:4680,http://Calin.Tail.example:4680,https://calin.tail.example,http://[fd7a:115c:a1e0::5]:4680")
	check(t, err)
	for host, want := range map[string]string{"100.64.0.5:4680": "ws://100.64.0.5:4680", "CALIN.tail.example:4680": "ws://calin.tail.example:4680", "calin.tail.example": "wss://calin.tail.example", "[fd7a:115c:a1e0::5]:4680": "", local: "ws://" + local, "100.64.0.5:4681": ""} {
		equal(t, sites{private: config}.socketSource(host), want)
	}
	for host, want := range map[string]string{local: "ws://" + local, "LOCALHOST:4680": "ws://localhost:4680", "localhost": "ws://localhost", "[::1]:4680": "", public: "", "evil.example": "", "x; script-src *": "", "localhost:1 https://evil.example": ""} {
		equal(t, sites{}.socketSource(host), want)
	}
	for host, want := range map[string]string{public: "wss://" + public, "Calin.Example.com": "wss://" + public, local: "ws://" + local, "evil.example": "", public + "; script-src *": "", "": ""} {
		equal(t, publicSites.socketSource(host), want)
	}
	equal(t, sites{public: &auth.PublicConfig{Authority: local, Origin: "http://" + local}}.socketSource(local), "ws://"+local)
}
func TestCSP(t *testing.T) {
	const policy = "default-src 'none'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: https://raw.githubusercontent.com https://user-images.githubusercontent.com https://private-user-images.githubusercontent.com; font-src 'self' data:; connect-src 'self' wss://calin.example.com; manifest-src 'self'; worker-src 'self'; frame-src 'self'; frame-ancestors 'none'; base-uri 'self'; form-action 'self'"
	for host, want := range map[string]string{public: policy, "evil.example": strings.Replace(policy, " wss://"+public, "", 1)} {
		h := http.Header{}
		publicSites.headers(h, host, "/api")
		equal(t, h.Get("Content-Security-Policy"), want)
		equal(t, h.Get("Strict-Transport-Security"), "max-age=31536000")
	}
}
