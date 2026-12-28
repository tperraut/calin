package auth

import (
	"errors"
	"fmt"
	"net/url"
	"strings"

	"calin/internal/secret"
)

type LoginError struct{ error }

func (e LoginError) Unwrap() error       { return e.error }
func (LoginError) PublicMessage() string { return "Sign-in failed. Please try again." }

var (
	ErrNoPending      error = LoginError{errors.New("the callback carries no pending-login cookie")}
	ErrUnknownPending error = LoginError{
		errors.New("the pending login is unknown, expired or already used"),
	}
	ErrMalformedCallback error = LoginError{errors.New("the callback query is malformed")}
	ErrStateMismatch     error = LoginError{
		errors.New("the callback's state is missing or does not match the pending login"),
	}
	ErrNoCode error = LoginError{errors.New("the callback carries no authorization code")}
)

type CallbackParams struct {
	state, code, providerError *secret.Secret
	malformed                  bool
}

func NewCallbackParams(state, code, providerError *string) CallbackParams {
	var p CallbackParams
	if state != nil {
		p.state = new(secret.New(*state))
	}
	if code != nil {
		p.code = new(secret.New(*code))
	}
	if providerError != nil {
		p.providerError = new(secret.New(*providerError))
	}
	return p
}

func unescape(s string) string {
	if v, e := url.QueryUnescape(s); e == nil {
		return strings.ToValidUTF8(v, "�")
	}
	var b strings.Builder
	for len(s) > 0 {
		if s[0] == '%' && len(s) >= 3 {
			if v, e := url.QueryUnescape(s[:3]); e == nil {
				b.WriteString(v)
				s = s[3:]
				continue
			}
		}
		if s[0] == '+' {
			b.WriteByte(' ')
		} else {
			b.WriteByte(s[0])
		}
		s = s[1:]
	}
	return strings.ToValidUTF8(b.String(), "�")
}

func ParseCallback(raw string) CallbackParams {
	if len(raw) > 8192 {
		return CallbackParams{malformed: true}
	}
	var p CallbackParams
	for pair := range strings.SplitSeq(raw, "&") {
		name, value, _ := strings.Cut(pair, "=")
		var slot **secret.Secret
		switch unescape(name) {
		case "state":
			slot = &p.state
		case "code":
			slot = &p.code
		case "error":
			slot = &p.providerError
		default:
			continue
		}
		if *slot != nil {
			p.malformed = true
		}
		*slot = new(secret.New(unescape(value)))
	}
	return p
}

func (p CallbackParams) codeFor(state secret.Secret) (string, error) {
	switch {
	case p.malformed:
		return "", ErrMalformedCallback
	case p.state == nil || !p.state.Equal(state):
		return "", ErrStateMismatch
	case p.providerError != nil:
		return "", LoginError{
			fmt.Errorf(
				"the provider answered the authorization request with the error \"%s\"",
				logSafe(p.providerError.Reveal()),
			),
		}
	case p.code == nil || p.code.Reveal() == "" || len(p.code.Reveal()) > 4096:
		return "", ErrNoCode
	}
	return p.code.Reveal(), nil
}
