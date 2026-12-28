package auth

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"calin/internal/proto"
	"calin/internal/secret"
)

func TestConfirm(t *testing.T) {
	issue := func(q *Confirmations, h Holder) IssuedToken { v, e := q.Issue(h, "x"); noErr(t, e); return v }
	c := NewManualClock(100)
	q := NewConfirmations(c)
	h := SessionHolder("a")
	safe(t, SessionHolder("private-id"), "private-id")
	other := browserHolder("a")
	equal(t, q.Redeem(nil, h, "x"), ErrMissing)
	for _, s := range []string{"", "x", randomText(32)} {
		equal(t, q.Redeem(&s, h, "x"), ErrUnknown)
	}
	for _, test := range []struct {
		holder Holder
		action string
		age    uint64
		want   error
	}{{h, "x", 599, nil},
		{other, "x", 0, ErrOtherHolder},
		{h, "y", 0, ErrOtherAction},
		{other, "y", 0, ErrOtherHolder},
		{other, "y", 600, ErrExpired}} {
		token := issue(q, h)
		equal(t, token.ExpiresAt, c.Now()+600)
		s := token.Token.Reveal()
		check(t, tokenShape(s))
		safe(t, token, s)
		safe(t, q, s)
		c.Advance(test.age)
		equal(t, q.Redeem(&s, test.holder, test.action), test.want)
		equal(t, q.Redeem(&s, h, "x"), ErrUnknown)
	}
	bobs := issue(q, other).Token.Reveal()
	oldest := issue(q, h).Token.Reveal()
	next := issue(q, h).Token.Reveal()
	for range 15 {
		issue(q, h)
	}
	noErr(t, q.Redeem(&bobs, other, "x"))
	equal(t, q.Redeem(&oldest, h, "x"), ErrUnknown)
	noErr(t, q.Redeem(&next, h, "x"))
}

func TestBrowserCookie(t *testing.T) {
	b := newBrowserSecret()
	a, k := b.cookie.Reveal(), b.Key.Reveal()
	safe(t, b, a, k)
	for _, suffix := range []string{"", "_go"} {
		c := Cookies{Suffix: suffix}
		name := "calin_browser" + suffix + "="
		plain := name + a + "; Path=/api; Max-Age=34560000; HttpOnly; SameSite=Strict"
		equal(t, c.SetBrowser(b, false), plain)
		equal(t, c.SetBrowser(b, true), plain+"; Secure")
		equal(t, c.ClearBrowser(), name+"; Path=/api; Max-Age=0; HttpOnly; SameSite=Strict")
		got := c.Browser([]string{plain}, k)
		check(t, got != nil && got.cookie.Equal(b.cookie) && got.Key.Equal(b.Key))
		check(
			t,
			c.Browser(nil, k) == nil && c.Browser([]string{plain}, "") == nil &&
				c.Browser([]string{plain, name + k}, k) == nil,
		)
		if suffix != "" {
			check(t, c.Browser([]string{"calin_browser=" + a}, k) == nil)
		}
	}
}

func pair(t *testing.T, p *PairedBrowsers, from *BrowserSecret) *BrowserSecret {
	t.Helper()
	var code *string
	if from != nil {
		c, e := p.NewCode(from)
		noErr(t, e)
		code = new(c.Code.Reveal())
	}
	b, e := p.Pair(code, " a\tb ")
	noErr(t, e)
	return b
}

func TestPairing(t *testing.T) {
	c := NewManualClock(100)
	p := NewPairedBrowsers(c)
	check(t, p.NonePaired())
	_, e := p.PairWithCode(nil, "")
	equal(t, e, ErrCodeRequired)
	bad := "bad"
	_, e = p.PairWithCode(&bad, "")
	equal(t, e, ErrWrongCode)
	a := pair(t, p, nil)
	check(t, !p.NonePaired())
	_, e = p.Pair(nil, "")
	equal(t, e, ErrAlreadyPaired)
	_, e = p.PairWithCode(nil, "")
	equal(t, e, ErrCodeRequired)
	for _, unknown := range []*BrowserSecret{nil, newBrowserSecret(), {cookie: a.cookie, Key: secret.New(randomText(32))}} {
		_, e = p.NewCode(unknown)
		equal(t, e, ErrNotPaired)
		check(t, p.Holder(unknown) == nil)
	}
	v, e := p.NewCode(a)
	noErr(t, e)
	s := v.Code.Reveal()
	safe(t, v, s)
	safe(t, p, s, a.Key.Reveal(), a.cookie.Reveal())
	equal(t, len(s), 8)
	equal(t, v.ExpiresAt, uint64(700))
	for _, r := range s {
		check(t, strings.ContainsRune("ABCDEFGHJKLMNPQRSTUVWXYZ23456789", r))
	}
	typed := strings.ToLower(s[:4] + " -" + s[4:])
	c.Advance(599)
	b, e := p.PairWithCode(&typed, " ")
	noErr(t, e)
	_, e = p.Pair(&s, "")
	equal(t, e, ErrWrongCode)
	h := p.Holder(b)
	l := p.List(h)
	equal(t, len(l), 2)
	check(t, l[0].Current && !l[1].Current && l[0].UserAgent == nil && *l[1].UserAgent == "ab")
	equal(t, *l[0].PairedWith, proto.PairedWithCode)
	equal(t, *l[1].PairedWith, proto.PairedWithFirst)
	equal(t, l[0].PairedAt, uint64(699))
	equal(t, l[1].PairedAt, uint64(100))
	long, e := p.NewCode(a)
	noErr(t, e)
	third, e := p.Pair(new(long.Code.Reveal()), strings.Repeat("x", 1000))
	noErr(t, e)
	equal(t, len(*p.List(p.Holder(third))[0].UserAgent), 200)
	for _, b := range p.List(nil) {
		check(t, !b.Current)
	}
	v, e = p.NewCode(a)
	noErr(t, e)
	c.Advance(600)
	_, e = p.Pair(new(v.Code.Reveal()), "")
	equal(t, e, ErrWrongCode)
}

func TestPairingLimits(t *testing.T) {
	p := NewPairedBrowsers(NewManualClock(100))
	a := pair(t, p, nil)
	code := func(b *BrowserSecret) string { v, e := p.NewCode(b); noErr(t, e); return v.Code.Reveal() }
	wrong := func(s string) { _, e := p.Pair(&s, ""); equal(t, e, ErrWrongCode) }
	old := code(a)
	fresh := code(a)
	wrong(old)
	b, e := p.Pair(&fresh, "")
	noErr(t, e)
	x, y := code(a), code(b)
	for range 5 {
		wrong("bad")
	}
	wrong(x)
	wrong(y)
	valid := code(a)
	wrong("a")
	wrong("b")
	_, e = p.Pair(&valid, "")
	noErr(t, e)
	holders := []*BrowserSecret{a, b}
	for range 3 {
		holders = append(holders, pair(t, p, a))
	}
	var codes []string
	for _, h := range holders {
		codes = append(codes, code(h))
	}
	wrong(codes[0])
	_, e = p.Pair(&codes[1], "")
	noErr(t, e)
	for len(p.List(nil)) < 16 {
		pair(t, p, a)
	}
	_, e = p.Pair(nil, "")
	equal(t, e, ErrAlreadyPaired)
	_, e = p.Pair(new(code(a)), "")
	equal(t, e, ErrTooManyBrowsers)
}

func TestWrongPairingCodesReset(t *testing.T) {
	p := NewPairedBrowsers(NewManualClock(start))
	first := pair(t, p, nil)
	wrong := func() { _, err := p.Pair(new("WRONGWRO"), ""); equal(t, err, ErrWrongCode) }
	for range 5 {
		wrong()
	}
	code, err := p.NewCode(first)
	noErr(t, err)
	for range 4 {
		wrong()
	}
	_, err = p.Pair(new(code.Code.Reveal()), "")
	noErr(t, err)
}

func bytesAt(t *testing.T, path string) string {
	t.Helper()
	b, e := os.ReadFile(path)
	noErr(t, e)
	return string(b)
}

func put(t *testing.T, path, s string) { t.Helper(); noErr(t, os.WriteFile(path, []byte(s), 0600)) }
func TestBrowserFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "browsers.json")
	c := NewManualClock(100)
	p, r := OpenPairedBrowsers(path, c)
	equal(t, r.File, Missing)
	a := pair(t, p, nil)
	text := bytesAt(t, path)
	check(
		t,
		!strings.HasSuffix(text, "\n") && !strings.Contains(text, a.cookie.Reveal()) &&
			!strings.Contains(text, a.Key.Reveal()),
	)
	p, r = OpenPairedBrowsers(path, c)
	equal(t, r.Browsers, 1)
	check(t, p.Holder(a) != nil)
	c.Advance(59)
	p.Holder(a)
	equal(t, *p.List(nil)[0].LastSeen, uint64(100))
	c.Advance(1)
	p.Holder(a)
	equal(t, *p.List(nil)[0].LastSeen, uint64(160))
	equal(t, bytesAt(t, path), text)
	noErr(t, p.Flush())
	p, _ = OpenPairedBrowsers(path, c)
	equal(t, *p.List(nil)[0].LastSeen, uint64(160))
	c.Set(50)
	p.Holder(a)
	equal(t, *p.List(nil)[0].LastSeen, uint64(50))
	old := `{"id":"old","hash":"` + a.digest() + `","paired_at":1}`
	put(t, path, `{"browsers":[`+old+`]}`)
	p, r = OpenPairedBrowsers(path, c)
	equal(t, r.Browsers, 1)
	l := p.List(nil)[0]
	check(t, l.UserAgent == nil && l.PairedWith == nil && l.LastSeen == nil && p.Holder(a) != nil)
	noErr(t, p.Flush())
	check(t, !strings.Contains(bytesAt(t, path), "user_agent"))
	for _, s := range []string{
		"",
		"{}",
		"[]",
		"bad",
		`{"browsers":null}`,
		`{"browsers":[` + old + "," + old + `]}`,
		`{"browsers":[` + strings.Replace(old, "old", "", 1) + `]}`,
		`{"browsers":[` + strings.Replace(old, a.digest(), "short", 1) + `]}`,
		`{"browsers":[` + strings.Replace(old, "1}", "null}", 1) + `]}`,
		`{"browsers":[` + strings.Replace(old, "1}", `1,"id":"second"}`, 1) + `]}`,
		`{"browsers":[` + strings.Replace(old, "1}", `1,"paired_with":"unknown"}`, 1) + `]}`,
	} {
		put(t, path, s)
		p, r = OpenPairedBrowsers(path, c)
		equal(t, r.File, Corrupt)
		check(t, !p.NonePaired())
		_, e := p.Pair(nil, "")
		equal(t, e, ErrLocked)
		noErr(t, p.Flush())
		equal(t, bytesAt(t, path), s)
	}
	_, r = OpenPairedBrowsers(t.TempDir(), c)
	equal(t, r.File, Corrupt)
	p, _ = OpenPairedBrowsers(filepath.Join(t.TempDir(), "gone", "browsers.json"), c)
	_, e := p.Pair(nil, "")
	equal(t, e, ErrNotSaved)
	check(t, p.NonePaired())
}

func TestRevokeBrowser(t *testing.T) {
	path := filepath.Join(t.TempDir(), "browsers.json")
	c := NewManualClock(100)
	p, _ := OpenPairedBrowsers(path, c)
	a := pair(t, p, nil)
	b := pair(t, p, a)
	d := pair(t, p, a)
	h := p.Holder(b)
	code, e := p.NewCode(b)
	noErr(t, e)
	id := p.List(h)[0].ID
	self, e := p.Revoke(id, h)
	noErr(t, e)
	check(t, self && !p.StillPaired(*h) && p.Holder(b) == nil && p.StillPaired(*p.Holder(a)))
	_, e = p.NewCode(b)
	equal(t, e, ErrNotPaired)
	_, e = p.Pair(new(code.Code.Reveal()), "")
	equal(t, e, ErrWrongCode)
	_, e = p.Revoke(id, nil)
	equal(t, e, ErrUnknownBrowser)
	p, _ = OpenPairedBrowsers(path, c)
	check(t, p.Holder(b) == nil)
	noErr(t, os.Mkdir(path+".tmp", 0700))
	_, e = p.Revoke(p.List(p.Holder(d))[0].ID, nil)
	equal(t, e, ErrNotSaved)
	check(t, p.Holder(d) == nil)
	equal(t, p.Flush(), ErrNotSaved)
	noErr(t, os.Remove(path+".tmp"))
	noErr(t, p.Flush())
	p, _ = OpenPairedBrowsers(path, c)
	check(t, p.Holder(d) == nil && p.Holder(a) != nil)
	_, e = p.Revoke(p.List(nil)[0].ID, nil)
	equal(t, e, ErrLastBrowser)
}

func TestConcurrentRevoke(t *testing.T) {
	p := NewPairedBrowsers(SystemClock{})
	a := pair(t, p, nil)
	for range 20 {
		b := pair(t, p, a)
		id := p.List(p.Holder(b))[0].ID
		var wg sync.WaitGroup
		var code IssuedCode
		var err error
		wg.Go(func() { code, err = p.NewCode(b) })
		_, e := p.Revoke(id, nil)
		noErr(t, e)
		wg.Wait()
		if err == nil {
			_, e = p.Pair(new(code.Code.Reveal()), "")
			equal(t, e, ErrWrongCode)
		} else {
			equal(t, err, ErrNotPaired)
		}
	}
}

func TestConfirmationCap(t *testing.T) {
	clock := NewManualClock(start)
	q := NewConfirmations(clock)
	var tokens [257]string
	for i := range tokens {
		token, err := q.Issue(SessionHolder(fmt.Sprint(i)), "x")
		noErr(t, err)
		tokens[i] = token.Token.Reveal()
	}
	equal(t, len(q.pending), 256)
	equal(t, q.Redeem(&tokens[0], SessionHolder("0"), "x"), ErrUnknown)
	noErr(t, q.Redeem(&tokens[1], SessionHolder("1"), "x"))
	clock.Advance(600)
	_, err := q.Issue(SessionHolder("0"), "x")
	noErr(t, err)
	equal(t, len(q.pending), 1)
}

func TestBrowserSecretHalves(t *testing.T) {
	c := Cookies{}
	cookie, key := strings.Repeat("A", 43), strings.Repeat("K", 43)
	b := BrowserSecret{secret.New(cookie), secret.New(key)}
	equal(t, c.SetBrowser(&b, false), "calin_browser="+cookie+"; Path=/api; Max-Age=34560000; HttpOnly; SameSite=Strict")
	hdr := "other=1; calin_browser=" + cookie
	got := c.Browser([]string{hdr}, key)
	check(t, got != nil && got.cookie.Equal(b.cookie) && got.Key.Equal(b.Key))
	for _, bad := range []string{"", "short", key + "=", key + "A"} {
		check(t, c.Browser([]string{hdr}, bad) == nil)
	}
	for _, bad := range []string{"calin_browser=short", "calin_browser=", "calin_browserx=" + cookie, "", hdr + "; calin_browser=" + strings.Repeat("B", 43)} {
		check(t, c.Browser([]string{bad}, key) == nil)
	}
}
