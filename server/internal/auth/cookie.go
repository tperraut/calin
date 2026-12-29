package auth

import (
	"fmt"
	"iter"
	"slices"
	"strings"

	"calin/internal/secret"
)

const (
	SessionCookie      = "__Host-calin_session"
	PendingLoginCookie = "__Secure-calin_login"
	DeviceTokenPrefix  = "calin_"
	sessionLifetime    = 30 * 24 * 3600
	pendingLifetime    = 600
)

func cookie(name, path, value string, age int) string {
	return fmt.Sprintf(
		"%s=%s; Path=%s; Max-Age=%d; HttpOnly; Secure; SameSite=Lax",
		name,
		value,
		path,
		age,
	)
}

func SetSessionCookie(s secret.Secret) string {
	return cookie(SessionCookie, "/", s.Reveal(), sessionLifetime)
}

func ClearSessionCookie() string { return cookie(SessionCookie, "/", "", 0) }
func SetPendingCookie(s secret.Secret) string {
	return cookie(PendingLoginCookie, "/auth", s.Reveal(), pendingLifetime)
}

func ClearPendingCookie() string           { return cookie(PendingLoginCookie, "/auth", "", 0) }
func SessionFrom(h []string) secret.Secret { return singleCookie(h, SessionCookie) }
func PendingFrom(h []string) secret.Secret { return singleCookie(h, PendingLoginCookie) }
func cookieValues(headers []string, name string) iter.Seq[string] {
	return func(yield func(string) bool) {
		for _, h := range headers {
			for pair := range strings.SplitSeq(h, ";") {
				n, v, ok := strings.Cut(pair, "=")
				if !ok || strings.Trim(n, " \t") != name {
					continue
				}
				v = strings.Trim(v, " \t")
				if len(v) >= 2 && v[0] == '"' && v[len(v)-1] == '"' {
					v = v[1 : len(v)-1]
				}
				if !yield(v) {
					return
				}
			}
		}
	}
}

func singleCookie(h []string, name string) secret.Secret {
	var s secret.Secret
	for v := range cookieValues(h, name) {
		if !tokenShape(v) || s.Reveal() != "" && !s.Equal(secret.New(v)) {
			return secret.Secret{}
		}
		s = secret.New(v)
	}
	return s
}

func sessionsFrom(h []string) []secret.Secret {
	var out []secret.Secret
	for v := range cookieValues(h, SessionCookie) {
		s := secret.New(v)
		if tokenShape(v) && !slices.ContainsFunc(out, s.Equal) {
			out = append(out, s)
			if len(out) == 8 {
				break
			}
		}
	}
	return out
}

func ParseDeviceToken(s string) secret.Secret {
	if tail, ok := strings.CutPrefix(s, DeviceTokenPrefix); ok && tokenShape(tail) {
		return secret.New(s)
	}
	return secret.Secret{}
}

func isBearer(h string) bool {
	scheme, _, _ := strings.Cut(strings.TrimLeft(h, " "), " ")
	return strings.EqualFold(scheme, "Bearer")
}

func DeviceFromHeader(h string) secret.Secret {
	if len(h) > 256 || !isBearer(h) {
		return secret.Secret{}
	}
	_, rest, _ := strings.Cut(strings.Trim(h, " "), " ")
	return ParseDeviceToken(strings.TrimLeft(rest, " "))
}
