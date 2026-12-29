package push

import (
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"calin/internal/text"
)

const dev = AllowLoopbackHTTPForDevelopment
const strict = PublicHTTPSOnly
const base = "https://push.example.net/"

func TestEndpoints(t *testing.T) {
	for want, urls := range map[error][]string{
		nil:            {"https://fcm.googleapis.com/fcm/send/abc:def", "https://updates.push.services.mozilla.com/wpush/v2/gAAA", "https://web.push.apple.com/QGuA?x=1", "https://push.example.net:443/p", "https://PUSH.Example.NET./p", base + strings.Repeat("x", 2048-len(base))},
		ErrTooLong:     {base + strings.Repeat("x", 2048)},
		ErrNotURL:      {"not a url", "", "/relative/path", "https://0x7f.1/p", "https://2130706433/p"},
		ErrNotHTTPS:    {"http://push.example.net/p", "ftp://push.example.net/p", "http://127.0.0.1/p", "http://127.0.0.1:80/p", "http://localhost:8080/p", "http://[::1]:8080/p", "http://10.0.0.1:8080/p"},
		ErrCredentials: {"https://user:pw@push.example.net/p", "https://user@push.example.net/p", "http://u:p@127.0.0.1:8080/p"},
		ErrPort:        {"https://push.example.net:8443/p", "https://push.example.net:80/p", "https://127.0.0.1:8080/p"},
		ErrFragment:    {base + "#frag", base + "#"},
	} {
		for _, s := range urls {
			for _, policy := range []EndpointPolicy{strict, dev} {
				_, err := ValidateEndpoint(s, policy)
				if err != want {
					t.Errorf("%s: %v, want %v", s, err, want)
				}
			}
		}
	}
	for _, host := range strings.Fields("127.0.0.1 10.0.0.8 8.8.8.8 [::1] [2606:4700::1] localhost localhost. push.localhost printer.local metadata.google.internal router.home.arpa intranet test.lan") {
		for _, policy := range []EndpointPolicy{strict, dev} {
			_, err := ValidateEndpoint("https://"+host+"/p", policy)
			if err != ErrHost {
				t.Errorf("%s: %v", host, err)
			}
		}
	}
	_, err := ValidateEndpoint("http://127.0.0.1:8080/push/1", strict)
	equal(t, err, ErrNotHTTPS)
	_, err = ValidateEndpoint("http://127.0.0.1:8080/push/1", dev)
	check(t, err)
}

func TestAudience(t *testing.T) {
	u, err := ValidateEndpoint("https://fcm.googleapis.com/fcm/send/x?y=1", strict)
	check(t, err)
	equal(t, u.Audience(), "https://fcm.googleapis.com")
	equal(t, u.Service(), "fcm.googleapis.com")
	u, err = ValidateEndpoint("http://127.0.0.1:4100/p", dev)
	check(t, err)
	equal(t, u.Audience(), "http://127.0.0.1:4100")
}

func TestResolved(t *testing.T) {
	for want, addresses := range map[bool]string{
		true:  "8.8.8.8 142.250.74.10 2606:4700:4700::1111 2a00:1450:4007:80e::200a 64:ff9b::808:808 ::ffff:8.8.8.8",
		false: "0.0.0.0 0.1.2.3 127.0.0.1 10.1.2.3 172.16.0.1 192.168.1.1 169.254.169.254 100.64.0.1 192.0.0.8 192.0.2.1 198.18.0.1 224.0.0.1 240.0.0.1 255.255.255.255 :: ::1 ::127.0.0.1 ::ffff:127.0.0.1 ::ffff:10.0.0.1 64:ff9b::a00:1 fc00::1 fd12:3456::1 fe80::1 ff02::1 2001:db8::1"} {
		for _, s := range strings.Fields(addresses) {
			if publicAddress(netip.MustParseAddr(s)) != want {
				t.Error(s)
			}
		}
	}
}

func TestRanges(t *testing.T) {
	for addr, want := range map[string]bool{
		"0.255.255.255":                          false,
		"1.0.0.0":                                true,
		"9.255.255.255":                          true,
		"10.0.0.0":                               false,
		"10.255.255.255":                         false,
		"11.0.0.0":                               true,
		"100.63.255.255":                         true,
		"100.64.0.0":                             false,
		"100.127.255.255":                        false,
		"100.128.0.0":                            true,
		"126.255.255.255":                        true,
		"127.0.0.0":                              false,
		"127.255.255.255":                        false,
		"128.0.0.0":                              true,
		"169.253.255.255":                        true,
		"169.254.0.0":                            false,
		"169.254.255.255":                        false,
		"169.255.0.0":                            true,
		"172.15.255.255":                         true,
		"172.16.0.0":                             false,
		"172.31.255.255":                         false,
		"172.32.0.0":                             true,
		"191.255.255.255":                        true,
		"192.0.0.0":                              false,
		"192.0.0.255":                            false,
		"192.0.1.0":                              true,
		"192.0.1.255":                            true,
		"192.0.2.0":                              false,
		"192.0.2.255":                            false,
		"192.0.3.0":                              true,
		"192.167.255.255":                        true,
		"192.168.0.0":                            false,
		"192.168.255.255":                        false,
		"192.169.0.0":                            true,
		"198.17.255.255":                         true,
		"198.18.0.0":                             false,
		"198.19.255.255":                         false,
		"198.20.0.0":                             true,
		"198.51.99.255":                          true,
		"198.51.100.0":                           false,
		"198.51.100.255":                         false,
		"198.51.101.0":                           true,
		"203.0.112.255":                          true,
		"203.0.113.0":                            false,
		"203.0.113.255":                          false,
		"203.0.114.0":                            true,
		"223.255.255.255":                        true,
		"224.0.0.0":                              false,
		"239.255.255.255":                        false,
		"240.0.0.0":                              false,
		"255.255.255.254":                        false,
		"255.255.255.255":                        false,
		"::":                                     false,
		"::1":                                    false,
		"::ffff:ffff":                            false,
		"::1:0:0":                                true,
		"::ffff:8.8.8.8":                         true,
		"::ffff:127.0.0.1":                       false,
		"::ffff:192.168.0.1":                     false,
		"::ffff:100.64.0.1":                      false,
		"64:ff9b::808:808":                       true,
		"64:ff9b::7f00:1":                        false,
		"64:ff9b::c0a8:1":                        false,
		"64:ff9b::1:0:0":                         true,
		"64:ff9b:1::":                            true,
		"2001:db7:ffff:ffff:ffff:ffff:ffff:ffff": true,
		"2001:db8::":                             false,
		"2001:db8:ffff:ffff:ffff:ffff:ffff:ffff": false,
		"2001:db9::":                             true,
		"fbff:ffff:ffff:ffff:ffff:ffff:ffff:ffff": true,
		"fc00::": false,
		"fdff:ffff:ffff:ffff:ffff:ffff:ffff:ffff": false,
		"fe00::": true,
		"fe7f:ffff:ffff:ffff:ffff:ffff:ffff:ffff": true,
		"fe80::": false,
		"febf:ffff:ffff:ffff:ffff:ffff:ffff:ffff": false,
		"fec0::": true,
		"feff:ffff:ffff:ffff:ffff:ffff:ffff:ffff": true,
		"ff00::": false,
		"ffff:ffff:ffff:ffff:ffff:ffff:ffff:ffff": false,
	} {
		if publicAddress(netip.MustParseAddr(addr)) != want {
			t.Error(addr)
		}
	}
}

func TestResolveLoopback(t *testing.T) {
	for _, policy := range []EndpointPolicy{dev, strict} {
		req, err := http.NewRequestWithContext(t.Context(), "POST", "https://localhost/p", nil)
		check(t, err)
		_, err = pushHTTP(policy, time.Second).Do(req)
		if err == nil || !strings.Contains(err.Error(), "address refused") {
			t.Fatal(err)
		}
	}
}

func TestClients(t *testing.T) {
	for _, p := range []EndpointPolicy{dev, strict} {
		equal(t, pushHTTP(p, time.Second) != nil, true)
	}
}

func TestNoPlainHTTP(t *testing.T) {
	var hits atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hits.Add(1) }))
	defer s.Close()
	req, err := http.NewRequestWithContext(t.Context(), "POST", s.URL, nil)
	check(t, err)
	_, err = pushHTTP(strict, time.Second).Do(req)
	equal(t, err != nil, true)
	equal(t, hits.Load(), 0)
}

func TestManualClock(t *testing.T) {
	c := NewManualClock(100000)
	equal(t, c.NowMillis()/1000, uint64(100))
	c.Advance(5500 * time.Millisecond)
	equal(t, c.NowMillis(), uint64(105500))
	equal(t, c.NowMillis()/1000, uint64(105))
	c.Set(7)
	equal(t, c.NowMillis(), uint64(7))
}

func TestSystemClock(t *testing.T) { equal(t, SystemClock{}.NowMillis()/1000 > 1735689600, true) }
func TestIDs(t *testing.T) {
	a := randomID()
	equal(t, len(un64(t, a)), 16)
	equal(t, a == randomID(), false)
}

func TestBrowserPadding(t *testing.T) {
	for _, s := range []string{"AQ", "AQ=="} {
		equal(t, string(decode(s, true)), "\x01")
	}
	for _, s := range []string{"A+", "A/", "AQ===", "A\nQ"} {
		equal(t, decode(s, true) == nil, true)
	}
	equal(t, decode("AQ==", false) == nil, true)
}

func TestSHA256(t *testing.T) {
	equal(t, fmt.Sprintf("%x", sha256.Sum256([]byte("abc"))), "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad")
}

func TestLogSafe(t *testing.T) {
	equal(t, text.LogSafe("a\nb\x1b[0mé", 100), "a?b?[0m?")
	equal(t, len(text.LogSafe(strings.Repeat("x", 500), 120)), 123)
}

func TestCleanText(t *testing.T) {
	equal(t, cleanText("  a\x00b\nc  ", 10), "abc")
	equal(t, cleanText("abcdef", 3), "abc")
}

func TestBrowsers(t *testing.T) {
	for ua, want := range map[string]string{
		"Mozilla/5.0 (X11; Linux x86_64; rv:133.0) Gecko/20100101 Firefox/133.0":                                                                             "Firefox on Linux",
		"Mozilla/5.0 (iPhone; CPU iPhone OS 18_1 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.1 Mobile/15E148 Safari/604.1":            "Safari on iOS",
		"Mozilla/5.0 (Linux; Android 14; Pixel 8) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Mobile Safari/537.36":                              "Chrome on Android",
		"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36 Edg/131.0.0.0":                      "Edge on Windows",
		"Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.1 Safari/605.1.15":                              "Safari on macOS",
		"Mozilla/5.0 (iPad; CPU OS 17_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) CriOS/120.0 Mobile/15E148 Safari/604.1":                      "Chrome on iPadOS",
		"Mozilla/5.0 (Linux; Android 14; SAMSUNG SM-S918B) AppleWebKit/537.36 (KHTML, like Gecko) SamsungBrowser/25.0 Chrome/121.0.0.0 Mobile Safari/537.36": "Samsung Internet on Android",
		"Firefox/140": "Firefox",
	} {
		equal(t, DescribeUserAgent(ua), want)
	}
}

func TestUnknownBrowser(t *testing.T) {
	for ua, want := range map[string]string{"": "Unknown browser", " \n ": "Unknown browser", "curl/8.0": "curl/8.0", strings.Repeat("x", 100): strings.Repeat("x", 59) + "…", "bot\x1b[31m": "bot[31m", "NotFirefox/1": "NotFirefox/1"} {
		equal(t, DescribeUserAgent(ua), want)
	}
}
