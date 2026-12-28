package outbound

import (
	"errors"
	"net/url"
	"strings"

	whatwg "github.com/nationallibraryofnorway/whatwg-url/url"
	"golang.org/x/net/idna"
)

var (
	ErrCredentials = errors.New("must not contain credentials")
	errInvalidURL  = errors.New("is not a valid URL")
	lookup         = idna.New(idna.MapForLookup(), idna.CheckHyphens(false), idna.StrictDomainName(false), idna.BidiRule())
)

func ParseURL(raw string) (*url.URL, error) {
	parsed, err := ParseWHATWG(raw)
	if err != nil {
		return nil, err
	}
	u, err := url.Parse(parsed.String())
	if err != nil {
		return nil, errInvalidURL
	}
	return u, nil
}

func ParseWHATWG(raw string) (*whatwg.Url, error) {
	parsed, err := whatwg.Parse(raw)
	if err != nil || !validPunycode(parsed.Hostname()) {
		return nil, errInvalidURL
	}
	if parsed.Username() != "" || parsed.Password() != "" {
		return nil, ErrCredentials
	}
	return parsed, nil
}

func validPunycode(host string) bool {
	for label := range strings.SplitSeq(host, ".") {
		if strings.HasPrefix(label, "xn--") {
			ascii, err := lookup.ToASCII(label)
			if err != nil || ascii != label {
				return false
			}
		}
	}
	return true
}
