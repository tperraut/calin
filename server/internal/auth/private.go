package auth

import (
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strconv"
	"strings"
)

type PrivateConfig struct{ Origins []PrivateOrigin }
type PrivateOrigin struct {
	Origin, Authority string
	Listen            netip.AddrPort
	port              uint16
}

func (o PrivateOrigin) IsHTTPS() bool { return strings.HasPrefix(o.Origin, "https://") }

func (o PrivateOrigin) missingListener(addrs []netip.AddrPort) bool {
	return !o.IsHTTPS() && !o.Listen.IsValid() &&
		!slices.ContainsFunc(addrs, func(a netip.AddrPort) bool { return a.Port() == o.port })
}

func (c PrivateConfig) ListenAddrs() []netip.AddrPort {
	var out []netip.AddrPort
	for _, o := range c.Origins {
		if o.Listen.IsValid() && !slices.Contains(out, o.Listen) {
			out = append(out, o.Listen)
		}
	}
	return out
}

func ParsePrivate(text string) (*PrivateConfig, error) {
	var c PrivateConfig
	var problems []string
	pos := 0
	problem := func(i int, msg string) {
		problems = append(problems, fmt.Sprintf("%s entry %d %s", EnvPrivateURLs, i, msg))
	}
	for s := range commaEntries(text) {
		pos++
		o, err := privateOrigin(s)
		switch {
		case err != nil:
			problem(pos, err.Error())
		case slices.ContainsFunc(c.Origins, func(v PrivateOrigin) bool { return v.Authority == o.Authority }):
			problem(pos, "names the same host and port as an earlier entry")
		default:
			c.Origins = append(c.Origins, o)
		}
	}
	if pos == 0 {
		problems = append(problems, EnvPrivateURLs+" is empty")
	}
	addrs := c.ListenAddrs()
	for i, o := range c.Origins {
		if o.missingListener(addrs) {
			problem(
				i+1,
				"is a name with no http entry of an IP address on its port: add one, it is the address Calin listens on",
			)
		}
	}
	if len(problems) > 0 {
		return nil, &ConfigError{problems}
	}
	return &c, nil
}

func privateOrigin(s string) (PrivateOrigin, error) {
	if !webScheme(s) {
		return PrivateOrigin{}, errors.New("must be an http or https URL")
	}
	u, err := strictURL(s)
	if err != nil {
		return PrivateOrigin{}, err
	}
	if err = checkOrigin(s); err != nil {
		return PrivateOrigin{}, err
	}
	o := PrivateOrigin{Origin: u.Scheme + "://" + u.Host, Authority: u.Host, port: 80}
	if o.IsHTTPS() {
		o.port = 443
	}
	if u.Port() != "" {
		port, err := strconv.ParseUint(u.Port(), 10, 16)
		if err != nil {
			return PrivateOrigin{}, errors.New("has no port")
		}
		o.port = uint16(port)
	}
	host := u.Hostname()
	return o.withHost(host)
}

func (o PrivateOrigin) withHost(host string) (PrivateOrigin, error) {
	a, err := netip.ParseAddr(host)
	if err != nil {
		if host == "localhost" || strings.HasSuffix(host, ".localhost") {
			return PrivateOrigin{}, errors.New(
				"names this computer only: use local mode's address for that",
			)
		}
		return o, nil
	}
	if err := checkPrivateAddress(a); err != nil {
		return PrivateOrigin{}, err
	}
	if !o.IsHTTPS() {
		o.Listen = netip.AddrPortFrom(a, o.port)
	}
	return o, nil
}

func checkPrivateAddress(a netip.Addr) error {
	if a.IsUnspecified() {
		return errors.New(
			"is the unspecified address: Calin never listens on every interface",
		)
	}
	if a.Is4() && a.IsPrivate() {
		return errors.New(
			"is a LAN address (RFC 1918): anyone on that network could reach it",
		)
	}
	if a.Is4In6() || !IsPrivatePeer(a) {
		return errors.New(
			"is not in a Tailscale range (100.64.0.0/10 or fd7a:115c:a1e0::/48)",
		)
	}
	return nil
}
