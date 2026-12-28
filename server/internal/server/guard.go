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
	if strings.HasPrefix(authority, "[") {
		return ipv6Loopback(authority)
	}
	host, port, hasPort := strings.Cut(authority, ":")
	if hasPort && !validPort(port) {
		return false
	}
	if strings.EqualFold(headerASCII(host), "localhost") {
		return true
	}
	ip, err := netip.ParseAddr(host)
	return err == nil && ip.Is4() && ip.IsLoopback()
}

func ipv6Loopback(authority string) bool {
	literal, suffix, ok := strings.Cut(authority[1:], "]")
	if !ok {
		return false
	}
	ip, err := netip.ParseAddr(literal)
	if err != nil || ip != netip.IPv6Loopback() {
		return false
	}
	port, hasPort := strings.CutPrefix(suffix, ":")
	return suffix == "" || hasPort && validPort(port)
}

func validPort(port string) bool {
	return len(port) > 0 && len(port) <= 5 && strings.Trim(port, "0123456789") == ""
}

func headerASCII(value string) string {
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

func (r *request) directLoopback(privateListener bool) bool {
	return !privateListener && r.through == nil && r.peer().Unmap().IsLoopback() && loopback(r.Host) && !forwarded(r.Header)
}

func websocket(h http.Header) bool {
	return strings.Contains(strings.ToLower(headerASCII(h.Get("Upgrade"))), "websocket")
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

func (s sites) checkHost(r *http.Request, privateListener bool) (*auth.PrivateOrigin, string) {
	host := headerASCII(r.Host)
	if len(r.Header.Values("Host")) > 0 {
		host = ""
	}
	origin := s.privateOrigin(host)
	const unknown = "this server does not answer for that host"
	if origin != nil && (!privateListener || !origin.IsHTTPS()) {
		return origin, ""
	}
	if privateListener {
		return nil, unknown
	}
	if s.private != nil && forwarded(r.Header) {
		return nil, "a forwarded request must name a private origin"
	}
	if loopback(host) {
		return nil, ""
	}
	if s.public == nil {
		return nil, "this server only answers on a loopback address"
	}
	if !strings.EqualFold(host, s.public.Authority) {
		return nil, unknown
	}
	return nil, ""
}

func (s sites) place(r *http.Request, privateListener bool) (*auth.PrivateOrigin, string) {
	origin, reason := s.checkHost(r, privateListener)
	if reason != "" {
		return nil, reason
	}
	read := r.Method == "GET" || r.Method == "HEAD" || r.Method == "OPTIONS"
	if read && !websocket(r.Header) {
		return origin, ""
	}
	for _, value := range r.Header.Values("Origin") {
		if !s.allows(value, loopback(r.Host), origin) {
			return nil, "requests from this origin are not allowed"
		}
	}
	return origin, ""
}
