package auth

import (
	"net/netip"
	"strings"
)

var tail4 = netip.MustParsePrefix("100.64.0.0/10")
var tail6 = netip.MustParsePrefix("fd7a:115c:a1e0::/48")

func IsPrivatePeer(peer netip.Addr) bool {
	a := peer.Unmap()
	return a.IsLoopback() || tail4.Contains(a) || tail6.Contains(a)
}

func addressKey(a netip.Addr) netip.Addr {
	a = a.Unmap()
	if a.Is6() && !tail6.Contains(a) {
		return netip.PrefixFrom(a, 64).Masked().Addr()
	}
	return a
}

func ClientAddress(peer netip.Addr, headers []string) netip.Addr {
	peer = peer.Unmap()
	if !peer.IsLoopback() || len(headers) == 0 {
		return peer
	}
	h := headers[len(headers)-1]
	s := strings.Trim(h[strings.LastIndexByte(h, ',')+1:], " \t")
	if ap, err := netip.ParseAddrPort(s); err == nil && ap.Addr().Zone() == "" {
		return ap.Addr().Unmap()
	}
	if strings.HasPrefix(s, "[") && strings.HasSuffix(s, "]") {
		s = s[1 : len(s)-1]
	}
	if a, err := netip.ParseAddr(s); err == nil && a.Zone() == "" {
		return a.Unmap()
	}
	return peer
}
