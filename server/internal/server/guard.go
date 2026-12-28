package server

import (
	"net/http"
	"net/netip"
	"strings"

	"calin/internal/auth"
)

func apiPath(path string) bool  { return path == "/api" || strings.HasPrefix(path, "/api/") }
func authPath(path string) bool { return path == "/auth" || strings.HasPrefix(path, "/auth/") }

type sites struct {
	public  *auth.PublicConfig
	private *auth.PrivateConfig
}

func (s sites) privateOrigin(host string) *auth.PrivateOrigin {
	if s.private != nil {
		for i, o := range s.private.Origins {
			if strings.EqualFold(o.Authority, host) {
				return &s.private.Origins[i]
			}
		}
	}
	return nil
}

func loopback(authority string) bool {
	host, port, hasPort := strings.Cut(authority, ":")
	if strings.HasPrefix(authority, "[") {
		end := strings.IndexByte(authority, ']')
		if end < 0 {
			return false
		}
		ip, err := netip.ParseAddr(authority[1:end])
		if err != nil || ip != netip.IPv6Loopback() {
			return false
		}
		suffix := authority[end+1:]
		if suffix == "" {
			return true
		}
		port, hasPort = strings.CutPrefix(suffix, ":")
		if !hasPort {
			return false
		}
	} else if strings.ToLower(authorityASCII(host)) != "localhost" {
		ip, err := netip.ParseAddr(host)
		if err != nil || !ip.Is4() || !ip.IsLoopback() {
			return false
		}
	}
	return !hasPort || len(port) > 0 && len(port) <= 5 && strings.Trim(port, "0123456789") == ""
}

func authorityASCII(value string) string {
	for i := range len(value) {
		if value[i] > 126 || value[i] < 32 && value[i] != '\t' {
			return ""
		}
	}
	return value
}

func forwarded(h http.Header) bool {
	for _, name := range []string{"Forwarded", "X-Forwarded-For", "X-Forwarded-Host", "X-Forwarded-Proto", "X-Real-Ip"} {
		if len(h.Values(name)) > 0 {
			return true
		}
	}
	return false
}

func websocket(h http.Header) bool {
	return strings.Contains(strings.ToLower(authorityASCII(h.Get("Upgrade"))), "websocket")
}

func (s sites) allows(origin string, local bool, private *auth.PrivateOrigin) bool {
	if private != nil {
		return origin == private.Origin
	}
	if s.public != nil && origin == s.public.Origin {
		return true
	}
	scheme, authority, ok := strings.Cut(origin, "://")
	return local && ok && (scheme == "http" || scheme == "https") && loopback(authority)
}

func (s sites) place(r *http.Request, privateListener bool) (*auth.PrivateOrigin, string) {
	host := authorityASCII(r.Host)
	if len(r.Header.Values("Host")) > 0 {
		host = ""
	}
	origin := s.privateOrigin(host)
	local := loopback(host)
	const unknown = "this server does not answer for that host"
	switch {
	case privateListener && (origin == nil || origin.IsHTTPS()):
		return nil, unknown
	case origin != nil:
	case s.private != nil && forwarded(r.Header):
		return nil, "a forwarded request must name a private origin"
	case !local && s.public == nil:
		return nil, "this server only answers on a loopback address"
	case !local && !strings.EqualFold(host, s.public.Authority):
		return nil, unknown
	}
	if (r.Method != "GET" && r.Method != "HEAD" && r.Method != "OPTIONS") || websocket(r.Header) {
		for _, value := range r.Header.Values("Origin") {
			if !s.allows(value, local, origin) {
				return nil, "requests from this origin are not allowed"
			}
		}
	}
	return origin, ""
}
