package outbound

import (
	"errors"
	"net/url"

	whatwg "github.com/nationallibraryofnorway/whatwg-url/url"
)

var (
	ErrCredentials = errors.New("must not contain credentials")
	errInvalidURL  = errors.New("is not a valid URL")
)

func ParseURL(raw string) (*url.URL, error) {
	parsed, err := whatwg.Parse(raw)
	if err != nil {
		return nil, errInvalidURL
	}
	if parsed.Username() != "" || parsed.Password() != "" {
		return nil, ErrCredentials
	}
	u, err := url.Parse(parsed.String())
	if err != nil {
		return nil, errInvalidURL
	}
	return u, nil
}
