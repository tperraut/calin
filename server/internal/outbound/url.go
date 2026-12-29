package outbound

import (
	"errors"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
)

var (
	ErrCredentials = errors.New("must not contain credentials")
	errInvalidURL  = errors.New("is not a valid URL")
)

var defaultPorts = map[string]uint64{"http": 80, "https": 443}

// ParseURL parses an absolute URL. One that a browser would repair is an error.
func ParseURL(raw string) (*url.URL, error) {
	origin, rest, err := SplitURL(raw)
	if err != nil {
		return nil, err
	}
	u, err := url.Parse(origin.String() + rest)
	if err != nil {
		return nil, errInvalidURL
	}
	return u, nil
}

// SplitURL parses the origin of an absolute URL and gives what follows it, from the first slash,
// as it was written.
func SplitURL(raw string) (origin *url.URL, rest string, err error) {
	scheme, after, found := strings.Cut(raw, "://")
	if !found || strings.ContainsFunc(raw, needsRepair) {
		return nil, "", errInvalidURL
	}
	authority := after
	if end := strings.IndexAny(after, "/?#"); end >= 0 {
		authority, rest = after[:end], after[end:]
	}
	if !strings.HasPrefix(rest, "/") {
		rest = "/" + rest
	}
	u, err := url.Parse(scheme + "://" + authority)
	if err != nil {
		return nil, "", errInvalidURL
	}
	host, ok := canonicalHost(u)
	if !ok {
		return nil, "", errInvalidURL
	}
	if u.User != nil {
		return nil, "", ErrCredentials
	}
	return &url.URL{Scheme: u.Scheme, Host: host}, rest, nil
}

func needsRepair(r rune) bool {
	return r <= ' ' || r > '~' || strings.ContainsRune("\"<>\\^`{}", r)
}

func canonicalHost(u *url.URL) (string, bool) {
	host := strings.ToLower(u.Hostname())
	if strings.HasPrefix(u.Host, "[") {
		a, err := netip.ParseAddr(host)
		if err != nil || !a.Is6() || a.Is4In6() || a.Zone() != "" {
			return "", false
		}
		host = "[" + a.String() + "]"
	} else if !validName(host) {
		return "", false
	}
	if u.Port() == "" {
		return host, true
	}
	port, err := strconv.ParseUint(u.Port(), 10, 16)
	if err != nil {
		return "", false
	}
	if port == defaultPorts[u.Scheme] {
		return host, true
	}
	return host + ":" + strconv.FormatUint(port, 10), true
}

func validName(host string) bool {
	if host == "" || strings.ContainsFunc(host, notInName) {
		return false
	}
	if !endsInNumber(host) {
		return true
	}
	a, err := netip.ParseAddr(host)
	return err == nil && a.Is4()
}

func notInName(r rune) bool {
	return (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '-' && r != '.' && r != '_'
}

// https://url.spec.whatwg.org/#ends-in-a-number-checker
func endsInNumber(host string) bool {
	host = strings.TrimSuffix(host, ".")
	last := host[strings.LastIndexByte(host, '.')+1:]
	digits, hex := strings.CutPrefix(last, "0x")
	if hex {
		return strings.Trim(digits, "0123456789abcdef") == ""
	}
	return last != "" && strings.Trim(last, "0123456789") == ""
}
