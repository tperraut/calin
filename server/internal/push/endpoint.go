package push

import (
	"errors"
	"net/netip"
	"net/url"
	"strings"
	"time"

	"calin/internal/outbound"
	"calin/internal/secret"
)

type EndpointPolicy bool

const (
	PublicHTTPSOnly                 EndpointPolicy = false
	AllowLoopbackHTTPForDevelopment EndpointPolicy = true
	MaxEndpointLen                                 = 2048
)

var (
	ErrTooLong     = errors.New("the endpoint is longer than 2048 characters")
	ErrNotURL      = errors.New("the endpoint is not a URL")
	ErrNotHTTPS    = errors.New("the endpoint must be an https URL")
	ErrCredentials = errors.New("the endpoint must not have credentials")
	ErrPort        = errors.New("the endpoint must use the default port")
	ErrFragment    = errors.New("the endpoint must not have a fragment")
	ErrHost        = errors.New("the endpoint's host must be a public domain name")
)

type Endpoint struct {
	url               secret.Secret
	service, audience string
}

func (e Endpoint) Service() string  { return e.service }
func (e Endpoint) Audience() string { return e.audience }
func ValidateEndpoint(s string, policy EndpointPolicy) (Endpoint, error) {
	if len(s) > MaxEndpointLen {
		return Endpoint{}, ErrTooLong
	}
	parsed, err := outbound.ParseWHATWG(s)
	if errors.Is(err, outbound.ErrCredentials) {
		return Endpoint{}, ErrCredentials
	}
	if err != nil {
		return Endpoint{}, ErrNotURL
	}
	if strings.Contains(s, "#") {
		return Endpoint{}, ErrFragment
	}
	audience := parsed.Scheme() + "://" + parsed.Host()
	u, err := url.Parse(audience)
	if err != nil {
		return Endpoint{}, ErrNotURL
	}
	if err := checkHost(u, policy); err != nil {
		return Endpoint{}, err
	}
	return Endpoint{secret.New(parsed.String()), u.Hostname(), audience}, nil
}

func checkHost(u *url.URL, policy EndpointPolicy) error {
	if policy == AllowLoopbackHTTPForDevelopment && u.Scheme == "http" && u.Hostname() == "127.0.0.1" && u.Port() != "" {
		return nil
	}
	if u.Scheme != "https" {
		return ErrNotHTTPS
	}
	if u.Port() != "" {
		return ErrPort
	}
	if !publicName(u.Hostname()) {
		return ErrHost
	}
	return nil
}

func publicName(host string) bool {
	if _, err := netip.ParseAddr(host); err == nil {
		return false
	}
	host = strings.TrimSuffix(host, ".")
	for _, suffix := range []string{".localhost", ".local", ".internal", ".home.arpa", ".lan"} {
		if strings.HasSuffix(host, suffix) {
			return false
		}
	}
	return strings.Contains(host, ".") && !strings.HasPrefix(host, ".") && !strings.Contains(host, "..")
}

var nonPublic = func() []netip.Prefix {
	var out []netip.Prefix
	for _, s := range []string{
		"0.0.0.0/8", "10.0.0.0/8", "100.64.0.0/10", "127.0.0.0/8", "169.254.0.0/16", "172.16.0.0/12",
		"192.0.0.0/24", "192.0.2.0/24", "192.168.0.0/16", "198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24",
		"224.0.0.0/4", "240.0.0.0/4", "::/96", "2001:db8::/32", "fc00::/7", "fe80::/10", "ff00::/8",
	} {
		out = append(out, netip.MustParsePrefix(s))
	}
	return out
}()
var nat64 = netip.MustParsePrefix("64:ff9b::/96")

func publicAddress(a netip.Addr) bool {
	a = a.Unmap().WithZone("")
	if nat64.Contains(a) {
		v := a.As16()
		a = netip.AddrFrom4([4]byte(v[12:]))
	}
	for _, p := range nonPublic {
		if p.Contains(a) {
			return false
		}
	}
	return a.IsValid()
}

func pushHTTP(policy EndpointPolicy, timeout time.Duration) *outbound.Client {
	return pushClient(timeout, bool(policy), publicAddress)
}

func pushClient(timeout time.Duration, loopback bool, allow func(netip.Addr) bool) *outbound.Client {
	return outbound.New(outbound.Config{Timeout: timeout, MaxBytes: 4096, LoopbackHTTP: loopback, AllowAddress: allow, MaxIdleConnsPerHost: 4})
}
