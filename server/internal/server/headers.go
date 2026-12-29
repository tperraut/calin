package server

import (
	"net/http"
	"strings"
)

func (s sites) socketSource(host string) string {
	host = headerASCII(host)
	if strings.HasPrefix(host, "[") {
		return ""
	}
	if o := s.privateOrigin(host); o != nil {
		return "ws" + strings.TrimPrefix(o.Origin, "http")
	}
	if s.public != nil && strings.EqualFold(s.public.Authority, host) {
		return "ws" + strings.TrimPrefix(s.public.Origin, "http")
	}
	if loopback(host) {
		return "ws://" + strings.ToLower(host)
	}
	return ""
}

func (s sites) headers(h http.Header, host, path string) {
	socket := s.socketSource(host)
	if socket != "" {
		socket = " " + socket
	}
	if h.Values("Content-Security-Policy") == nil {
		h.Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self' 'unsafe-inline'; "+
			"img-src 'self' data: https://raw.githubusercontent.com https://user-images.githubusercontent.com https://private-user-images.githubusercontent.com; "+
			"font-src 'self' data:; connect-src 'self'"+socket+"; manifest-src 'self'; worker-src 'self'; frame-src 'self'; frame-ancestors 'none'; base-uri 'self'; form-action 'self'")
	}
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "same-origin")
	if h.Values("X-Frame-Options") == nil {
		h.Set("X-Frame-Options", "DENY")
	}
	if s.public != nil {
		h.Set("Strict-Transport-Security", "max-age=31536000")
	}
	if apiPath(path) || authPath(path) {
		h.Set("Cache-Control", "no-store")
	}
}
