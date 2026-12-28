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

type Cookies struct{ Suffix string }

func (c Cookies) cookie(name, path, value string, age int) string {
	return fmt.Sprintf(
		"%s%s=%s; Path=%s; Max-Age=%d; HttpOnly; Secure; SameSite=Lax",
		name,
		c.Suffix,
		value,
		path,
		age,
	)
}

func (c Cookies) SetSession(s secret.Secret) string {
	return c.cookie(SessionCookie, "/", s.Reveal(), sessionLifetime)
}

func (c Cookies) ClearSession() string { return c.cookie(SessionCookie, "/", "", 0) }
func (c Cookies) SetPending(s secret.Secret) string {
	return c.cookie(PendingLoginCookie, "/auth", s.Reveal(), pendingLifetime)
}

func (c Cookies) ClearPending() string             { return c.cookie(PendingLoginCookie, "/auth", "", 0) }
func (c Cookies) Session(h []string) secret.Secret { return c.single(h, SessionCookie) }
func (c Cookies) Pending(h []string) secret.Secret { return c.single(h, PendingLoginCookie) }
func (c Cookies) values(headers []string, name string) iter.Seq[string] {
	return func(yield func(string) bool) {
		for _, h := range headers {
			for pair := range strings.SplitSeq(h, ";") {
				n, v, ok := strings.Cut(pair, "=")
				if !ok || strings.Trim(n, " \t") != name+c.Suffix {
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

func (c Cookies) single(h []string, name string) secret.Secret {
	var s secret.Secret
	for v := range c.values(h, name) {
		if !tokenShape(v) || s.Reveal() != "" && !s.Equal(secret.New(v)) {
			return secret.Secret{}
		}
		s = secret.New(v)
	}
	return s
}

func (c Cookies) sessions(h []string) []secret.Secret {
	var out []secret.Secret
	for v := range c.values(h, SessionCookie) {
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
