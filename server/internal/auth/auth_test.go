package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/json/v2"
	"fmt"
	"net/netip"
	"strings"
	"testing"

	"calin/internal/secret"
)

func TestEntropyFailure(t *testing.T) {
	s, c := fixture(t)
	p := NewPairedBrowsers(c)
	a := pair(t, p, nil)
	h := newProvider(t, false, false)
	noErr(t, h.client.WarmUp(t.Context()))
	original := rand.Reader
	defer func() { rand.Reader = original }()
	rand.Reader = strings.NewReader("")
	_, e := s.CreateSession(alice, "")
	equal(t, fmt.Sprint(e), "the operating system's random source failed")
	_, e = s.CreateDeviceToken(alice, "device")
	equal(t, e, ErrRandom)
	_, e = p.NewCode(a)
	equal(t, e, ErrRandom)
	_, e = NewPairedBrowsers(c).Pair(nil, "")
	equal(t, e, ErrRandom)
	_, e = NewConfirmations(c).Issue(SessionHolder("one"), "action")
	equal(t, e, ErrRandom)
	_, e = h.client.BeginLogin(t.Context(), local, "/")
	equal(t, fmt.Sprint(e), ErrRandom.Error())
}

func check(t *testing.T, b bool, args ...any) {
	t.Helper()
	if !b {
		t.Fatal(args...)
	}
}

func equal[T comparable](t *testing.T, got, want T) {
	t.Helper()
	if got != want {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func noErr(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func safe(t *testing.T, v any, forbidden ...string) {
	t.Helper()
	b, _ := json.Marshal(v)
	for _, s := range forbidden {
		check(t, s != "" && !strings.Contains(fmt.Sprintf("%v %+v %#v %s", v, v, v, b), s), "leaked secret")
	}
}

func randomText(n int) string {
	b, err := randomBytes(n)
	if err != nil {
		panic(err)
	}
	return raw64.EncodeToString(b)
}
func randomToken() secret.Secret       { return secret.New(randomText(32)) }
func newDeviceToken() secret.Secret    { return secret.New(DeviceTokenPrefix + randomText(32)) }
func newBrowserSecret() *BrowserSecret { return &BrowserSecret{randomToken(), randomToken()} }

func TestSecrets(t *testing.T) {
	a, id, err := newCredential("")
	noErr(t, err)
	b, _, err := newCredential("")
	noErr(t, err)
	check(t, !a.Equal(b))
	s := a.Reveal()
	check(t, tokenShape(s))
	x, e := decode64(s)
	noErr(t, e)
	equal(t, len(x), 32)
	x, e = decode64(id)
	noErr(t, e)
	equal(t, len(x), 16)
	for _, v := range []string{"", s[1:], s + "A", s[1:] + "=", s[1:] + "+"} {
		check(t, !tokenShape(v))
	}
	for _, v := range []string{"AQ==", "AR", "A+", "A\nQ"} {
		_, e := decode64(v)
		check(t, e != nil)
	}
	x, e = decode64("AQ")
	noErr(t, e)
	equal(t, string(x), "\x01")
	equal(
		t,
		fmt.Sprintf("%x", hash(secret.New("abc"))),
		"ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad",
	)
	equal(t, logSafe("a\nb\x1b[0mé"), "a?b?[0m?")
	equal(t, len(logSafe(strings.Repeat("x", 500))), 123)
	equal(t, logSafe(strings.Repeat("x", 121)), strings.Repeat("x", 120)+"...")
}

func TestCookies(t *testing.T) {
	a := strings.Repeat("A", 43)
	b := strings.Repeat("B", 43)
	for _, suffix := range []string{"", "_go"} {
		c := Cookies{Suffix: suffix}
		s := SessionCookie + suffix + "="
		p := PendingLoginCookie + suffix + "="
		equal(
			t,
			c.SetSession(secret.New(a)),
			s+a+"; Path=/; Max-Age=2592000; HttpOnly; Secure; SameSite=Lax",
		)
		equal(t, c.ClearSession(), s+"; Path=/; Max-Age=0; HttpOnly; Secure; SameSite=Lax")
		equal(
			t,
			c.SetPending(secret.New(a)),
			p+a+"; Path=/auth; Max-Age=600; HttpOnly; Secure; SameSite=Lax",
		)
		equal(t, c.ClearPending(), p+"; Path=/auth; Max-Age=0; HttpOnly; Secure; SameSite=Lax")
		token := randomToken()
		pair, _, _ := strings.Cut(c.SetSession(token), ";")
		check(t, c.Session([]string{pair}).Equal(token))
		pair, _, _ = strings.Cut(c.SetPending(token), ";")
		check(t, c.Pending([]string{pair}).Equal(token))
		for _, h := range [][]string{{c.SetSession(secret.New(a))},
			{"x=y;" + s + a + ";foo"},
			{" " + strings.TrimSuffix(s, "=") + " = " + a + " "},
			{s + "\"" + a + "\""},
			{s + a, s + a},
			{"x" + s + b + ";" + s + a, p + b}} {
			equal(t, c.Session(h).Reveal(), a)
		}
		for _, h := range [][]string{nil, {s},
			{s + a, s + b},
			{s + b + ";" + s + a},
			{s + "bad;" + s + a},
			{s + ";" + s + a},
			{strings.ToLower(s) + a},
			{"calin_session=" + a},
			{p + a},
			{s + a[1:]},
			{s + a + "A"},
			{s + a[1:] + "+"},
			{s + a[3:] + "%41"},
			{s + "\"" + a},
			{s + a + "," + s + a},
			{s + strings.Repeat("A", 4096) + "; " + s + a},
			{s + strings.Repeat("x", 5000), s + a}} {
			equal(t, c.Session(h).Reveal(), "")
		}
		equal(t, c.Pending([]string{s + b, p + "\"" + a + "\""}).Reveal(), a)
		for _, h := range [][]string{{s + a}, {p + a, p + b}, {"calin_login=" + a}, {p + a[1:]}, {p + "!" + a[1:]}} {
			equal(t, c.Pending(h).Reveal(), "")
		}
		all := c.sessions([]string{s + strings.Repeat("a", 5000), s + a, s + a, s + "\"" + b + "\""})
		equal(t, len(all), 2)
		equal(t, all[1].Reveal(), b)
		all = c.sessions([]string{s + b + "; theme=dark; " + s + "\"" + a + "\""})
		equal(t, len(all), 2)
		equal(t, all[0].Reveal(), b)
		equal(t, all[1].Reveal(), a)
		var hs []string
		for i := range 10 {
			hs = append(hs, s+fmt.Sprintf("%043d", i))
		}
		equal(t, len(c.sessions(hs)), 8)
		if suffix != "" {
			equal(t, c.Session([]string{SessionCookie + "=" + a}).Reveal(), "")
			equal(t, c.Pending([]string{PendingLoginCookie + "=" + a}).Reveal(), "")
		}
		safe(t, c.Session([]string{s + a}), a)
		safe(t, c.Pending([]string{p + a}), a)
	}
}

func TestBearer(t *testing.T) {
	d := newDeviceToken()
	s := d.Reveal()
	check(t, strings.HasPrefix(s, "calin_"))
	equal(t, len(s), 49)
	check(t, ParseDeviceToken(s).Equal(d))
	equal(t, ParseDeviceToken(s[6:]).Reveal(), "")
	equal(t, hash(secret.New(s[6:])), sha256.Sum256([]byte(s[6:])))
	check(t, hash(d) != hash(secret.New(s[6:])))
	safe(t, d, s)
	equal(t, hash(d), sha256.Sum256([]byte(s)))
	for _, h := range []string{"Bearer " + s, "bearer " + s, " BEARER    " + s + " ", "Bearer " + s + strings.Repeat(" ", 256-7-len(s))} {
		check(t, DeviceFromHeader(h).Equal(d))
	}
	for _, h := range []string{
		"Bearer",
		"Bearer ",
		"Bearer" + s,
		"Basic " + s,
		"Token " + s,
		"Bearer " + s + " extra",
		"Bearer " + s + ",Bearer " + s,
		"Bearer\t" + s,
		"Bearer " + s[6:],
		"Bearer C" + s[1:],
		"Bearer " + s[1:],
		"Bearer " + s + "A",
		"Bearer " + s[:48] + "=",
		"Bearer " + s + strings.Repeat(" ", 257-7-len(s)),
	} {
		equal(t, DeviceFromHeader(h).Reveal(), "")
	}
	for _, h := range []string{"Bearer x", "bearer", " BEARER y z", "Bearer "} {
		check(t, isBearer(h))
	}
	for _, h := range []string{"", "Basic abc", "Bearerx y", "Digest Bearer"} {
		check(t, !isBearer(h))
	}
}

func TestNext(t *testing.T) {
	for _, v := range []string{
		"/",
		"/sessions",
		"/ok?x=1#y",
		"/a/b/?q=%2F%2Fexample",
		"/a?next=https://example.com",
		"/@evil.org",
		"/a//b",
		"/%5Cevil",
		"/caf%C3%A9",
		"/a:b",
		"/" + strings.Repeat("a", 2047),
	} {
		equal(t, NextPath(v), v)
	}
	for _, v := range []string{
		"",
		"//evil",
		"///evil",
		"/\\evil",
		"/a\\b",
		"https://evil",
		"http://localhost/",
		"//",
		"sessions",
		"./s",
		"../s",
		"?x",
		"#a",
		"javascript:alert(1)",
		"data:x",
		" /a",
		"/a ",
		"/a b",
		"/\t/evil",
		"/\n/evil",
		"/\r\nLocation: x",
		"/a\x00",
		"/a\x7f",
		"/café",
		"/\u202eevil",
		"／／evil",
		"/" + strings.Repeat("a", 2048),
	} {
		equal(t, NextPath(v), "/")
	}
}

var ip = netip.MustParseAddr

func TestAddress(t *testing.T) {
	for _, v := range []struct{ peer, headers, want string }{
		{"203.0.113.1", "127.0.0.1", "203.0.113.1"},
		{"::ffff:10.1.1.1", "1.1.1.1", "10.1.1.1"},
		{"::1", "", "::1"},
		{"127.0.0.1", "a,b|3, 1.1.1.1\t", "1.1.1.1"},
		{"127.8.8.8", "::ffff:1.1.1.1", "1.1.1.1"},
		{"::ffff:127.0.0.1", "1.1.1.1:42", "1.1.1.1"},
		{"::1", "[2001:db8::7]:4711", "2001:db8::7"},
		{"::1", "[2001:db8::7]", "2001:db8::7"},
		{"::1", "2001:db8::7", "2001:db8::7"},
	} {
		equal(t, ClientAddress(ip(v.peer), strings.Split(v.headers, "|")), ip(v.want))
	}
	for _, h := range []string{"1.1.1.1,", "1.1.1.1, unknown", "", "_hidden", "1.1.1.1 2.2.2.2", "[1.1.1.1", "999.1.1.1"} {
		equal(t, ClientAddress(ip("::1"), []string{"1.1.1.1", h}), ip("::1"))
	}
	for _, pair := range [][2]string{{"::ffff:100.64.0.5", "100.64.0.5"}, {"2001:db8::1", "2001:db8::2"}, {"::1", "::2"}} {
		equal(t, addressKey(ip(pair[0])), addressKey(ip(pair[1])))
	}
	for _, pair := range [][2]string{{"fd7a:115c:a1e0::7", "fd7a:115c:a1e0::8"},
		{"2001:db8::1", "2001:db8:0:1::1"},
		{"127.0.0.1", "::1"},
		{"1.1.1.1", "1.1.1.2"}} {
		check(t, addressKey(ip(pair[0])) != addressKey(ip(pair[1])))
	}
}

func TestClock(t *testing.T) {
	c := NewManualClock(100)
	equal(t, c.Now(), uint64(100))
	c.Advance(5)
	equal(t, c.Now(), uint64(105))
	c.Set(7)
	equal(t, c.Now(), uint64(7))
	check(t, SystemClock{}.Now() > 1735689600)
}

func TestNextOriginResolution(t *testing.T) {
	for _, s := range []string{"//other.example", "https://calin.invalid.example/", "http://calin.invalid/", "//calin.invalid:8443/path", "https://name@calin.invalid/"} {
		check(t, !resolvesLocally(s), s)
	}
	for _, s := range []string{"/%", "/%xx", "/../%2Fexample", "/a/..//other.example", "/a?to=//other.example"} {
		check(t, resolvesLocally(s), s)
		equal(t, NextPath(s), s)
	}
}
