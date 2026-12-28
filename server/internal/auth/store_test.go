package auth

import (
	"encoding/json/v2"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"calin/internal/secret"
)

const start = 1800000000

var alice, _ = Email("alice@example.com")
var bob, _ = Subject("robot-1")
var allowed, _ = ParseAllowList("alice@example.com,sub:robot-1")

func fixture(t *testing.T) (*Store, *ManualClock) {
	t.Helper()
	c := NewManualClock(start)
	s, e := OpenStore(filepath.Join(t.TempDir(), "auth.json"), allowed, c, Cookies{})
	noErr(t, e)
	return s, c
}

func reopen(t *testing.T, s *Store, l AllowList) *Store {
	t.Helper()
	v, e := OpenStore(s.path, l, s.clock, s.cookies)
	noErr(t, e)
	return v
}

func session(t *testing.T, s *Store, id Identity) NewSession {
	t.Helper()
	v, e := s.CreateSession(id, "Firefox/140")
	noErr(t, e)
	return v
}

func device(t *testing.T, s *Store, id Identity) NewDeviceToken {
	t.Helper()
	v, e := s.CreateDeviceToken(id, " cli ")
	noErr(t, e)
	return v
}

func TestSessions(t *testing.T) {
	s, c := fixture(t)
	equal(t, s.LoadReport().File, Missing)
	a := session(t, s, alice)
	equal(t, a.Info.Created, uint64(start))
	equal(t, a.Info.LastUsed, uint64(start))
	equal(t, a.Info.UserAgent, "Firefox/140")
	check(t, s.AuthenticateSession(randomToken()) == nil)
	who := s.AuthenticateSession(a.Token)
	equal(t, who.Identity, alice)
	equal(t, who.ID, a.Info.ID)
	check(t, !who.Device && who.SetCookie() == "")
	equal(t, s.ListSessions(alice)[0], a.Info)
	stranger, _ := Subject("stranger")
	_, e := s.CreateSession(stranger, "")
	equal(t, fmt.Sprint(e), "sub:stranger is not on the allow-list")
	c.Advance(10)
	b := session(t, s, alice)
	session(t, s, bob)
	equal(t, len(s.ListSessions(alice)), 2)
	equal(t, s.ListSessions(alice)[0].ID, b.Info.ID)
	ok, e := s.RevokeSession(bob, b.Info.ID)
	noErr(t, e)
	check(t, !ok)
	ok, e = s.RevokeSession(alice, b.Info.ID)
	noErr(t, e)
	check(t, ok && s.AuthenticateSession(b.Token) == nil)
	ok, e = s.SignOut(a.Token)
	noErr(t, e)
	check(t, ok && s.AuthenticateSession(a.Token) == nil)
	ok, e = s.SignOut(a.Token)
	noErr(t, e)
	check(t, !ok)
	v, e := s.CreateSession(alice, "\na\x00"+strings.Repeat("é", 210))
	noErr(t, e)
	equal(t, v.Info.UserAgent, "a"+strings.Repeat("é", 199))
}

func TestExpiry(t *testing.T) {
	s, c := fixture(t)
	a := session(t, s, alice)
	d := device(t, s, alice)
	for _, behind := range []uint64{1000, 61, 60, 1, 0} {
		c.Set(start - behind)
		equal(t, s.AuthenticateSession(a.Token) != nil, behind <= 60)
		equal(t, s.AuthenticateDeviceToken(d.Token) != nil, behind <= 60)
	}
	for _, delta := range []uint64{sessionLifetime - 1, sessionLifetime - 1} {
		c.Advance(delta)
		check(t, s.AuthenticateSession(a.Token) != nil)
	}
	c.Advance(sessionLifetime)
	equal(t, len(s.ListSessions(alice)), 0)
	check(t, s.AuthenticateSession(a.Token) == nil)
	c.Set(start)
	check(t, s.AuthenticateSession(a.Token) == nil)
	a = session(t, s, alice)
	c.Advance(sessionLifetime)
	s = reopen(t, s, allowed)
	equal(t, s.LoadReport().Expired, 1)
	check(t, !strings.Contains(bytesAt(t, s.path), a.Info.ID))
	check(t, s.AuthenticateDeviceToken(d.Token) != nil)
	c.Set(start)
	s = reopen(t, s, allowed)
	check(t, s.AuthenticateSession(a.Token) == nil)
	session(t, s, alice)
	c.Advance(1)
	b := session(t, s, bob)
	c.Advance(sessionLifetime - 1)
	n, e := s.PurgeExpired()
	noErr(t, e)
	equal(t, n, 1)
	n, e = s.PurgeExpired()
	noErr(t, e)
	equal(t, n, 0)
	check(t, s.AuthenticateSession(b.Token) != nil)
}

func TestRenewal(t *testing.T) {
	s, c := fixture(t)
	s.cookies = Cookies{Suffix: "_go"}
	a := session(t, s, alice)
	cookie := a.SetCookie()
	check(t, strings.HasPrefix(cookie, "__Host-calin_session_go="))
	for _, step := range []struct {
		age   uint64
		renew bool
	}{{0, false}, {86399, false}, {86400, true}, {86400, false}, {172799, false}, {172800, true}, {20, true}, {21, false}} {
		c.Set(start + step.age)
		who := s.AuthenticateRequest([]string{cookie}, nil)
		check(t, who != nil)
		equal(t, who.SetCookie() != "", step.renew)
		if step.renew {
			equal(t, who.SetCookie(), cookie)
		}
		equal(t, s.ListSessions(alice)[0].LastUsed, c.Now())
		safe(t, who, a.Token.Reveal())
	}
}

func TestStoreSecrets(t *testing.T) {
	s, c := fixture(t)
	a := session(t, s, alice)
	d := device(t, s, bob)
	c.Advance(86400)
	who := s.AuthenticateSession(a.Token)
	for _, v := range []any{s, a, d, who, s.ListSessions(alice), s.ListDeviceTokens(bob), bytesAt(t, s.path)} {
		safe(t, v, a.Token.Reveal(), d.Token.Reveal())
	}
	text := bytesAt(t, s.path)
	for _, v := range []secret.Secret{a.Token, d.Token} {
		check(t, strings.Contains(text, fmt.Sprintf("%x", hash(v))))
	}
	for _, id := range []string{a.Info.ID, d.Info.ID} {
		equal(t, len(id), 22)
		check(t, !strings.Contains(a.Token.Reveal(), id) && !strings.Contains(d.Token.Reveal(), id))
	}
}

func TestSessionCap(t *testing.T) {
	s, c := fixture(t)
	a := session(t, s, alice)
	b := session(t, s, alice)
	d := session(t, s, bob)
	c.Advance(1)
	s.AuthenticateSession(a.Token)
	for range 99 {
		session(t, s, alice)
	}
	equal(t, len(s.ListSessions(alice)), 100)
	check(
		t,
		s.AuthenticateSession(a.Token) != nil && s.AuthenticateSession(b.Token) == nil &&
			s.AuthenticateSession(d.Token) != nil,
	)
}

func TestDeviceTokens(t *testing.T) {
	s, c := fixture(t)
	a := device(t, s, alice)
	equal(t, a.Info.Name, "cli")
	check(t, a.Info.LastUsed == nil && s.AuthenticateDeviceToken(newDeviceToken()) == nil)
	c.Advance(sessionLifetime * 2)
	who := s.AuthenticateDeviceToken(a.Token)
	check(t, who.Device && who.SetCookie() == "" && who.Identity == alice && who.ID == a.Info.ID)
	equal(t, *s.ListDeviceTokens(alice)[0].LastUsed, c.Now())
	d := device(t, s, alice)
	device(t, s, bob)
	list := s.ListDeviceTokens(alice)
	equal(t, len(list), 2)
	equal(t, list[0].ID, a.Info.ID)
	equal(t, list[1].ID, d.Info.ID)
	ok, e := s.RevokeDeviceToken(bob, a.Info.ID)
	noErr(t, e)
	check(t, !ok)
	ok, e = s.RevokeDeviceToken(alice, a.Info.ID)
	noErr(t, e)
	check(t, ok && reopen(t, s, allowed).AuthenticateDeviceToken(a.Token) == nil)
	stranger, _ := Subject("other")
	_, e = s.CreateDeviceToken(stranger, "a")
	check(t, e != nil)
	for _, name := range []string{"", " ", " \n ", "a\nb", "a\x00b", strings.Repeat("é", 81)} {
		_, e = s.CreateDeviceToken(stranger, name)
		equal(t, e, ErrInvalidName)
	}
	_, e = s.CreateDeviceToken(alice, strings.Repeat("é", 80))
	noErr(t, e)
}

func TestDeviceCap(t *testing.T) {
	s, _ := fixture(t)
	for range 100 {
		device(t, s, alice)
	}
	_, e := s.CreateDeviceToken(alice, "cli")
	equal(t, e, ErrTooManyDeviceTokens)
	equal(t, len(s.ListDeviceTokens(alice)), 100)
	device(t, s, bob)
}

func TestAllowRevocation(t *testing.T) {
	short, _ := ParseAllowList("sub:robot-1")
	for _, how := range []string{"session", "device", "open"} {
		s, _ := fixture(t)
		a := session(t, s, alice)
		session(t, s, alice)
		b := session(t, s, bob)
		d := device(t, s, alice)
		s.allow = short
		switch how {
		case "session":
			check(t, s.AuthenticateSession(a.Token) == nil)
		case "device":
			check(t, s.AuthenticateDeviceToken(d.Token) == nil)
		case "open":
			s = reopen(t, s, short)
			equal(t, s.LoadReport().Revoked, 3)
		}
		check(t, !strings.Contains(bytesAt(t, s.path), "alice"))
		s = reopen(t, s, allowed)
		check(
			t,
			s.AuthenticateSession(a.Token) == nil && s.AuthenticateDeviceToken(d.Token) == nil &&
				s.AuthenticateSession(b.Token) != nil,
		)
	}
}

func TestAuthenticateRequest(t *testing.T) {
	s, _ := fixture(t)
	a := session(t, s, alice)
	b := session(t, s, bob)
	d := device(t, s, bob)
	cookie := a.SetCookie()
	bearer := "Bearer " + d.Token.Reveal()
	other := "Bearer " + newDeviceToken().Reveal()
	for _, tc := range []struct {
		cookies, headers []string
		want             string
	}{
		{nil, nil, ""},
		{[]string{cookie}, nil, alice.String()},
		{[]string{"theme=dark", cookie}, nil, alice.String()},
		{[]string{cookie, b.SetCookie()}, nil, ""},
		{nil, []string{bearer}, bob.String()},
		{[]string{cookie}, []string{bearer}, bob.String()},
		{[]string{cookie}, []string{other}, ""},
		{[]string{cookie}, []string{"Bearer"}, ""},
		{[]string{cookie}, []string{"Bearer abc"}, ""},
		{[]string{cookie}, []string{"Basic dQ=="}, alice.String()},
		{nil, []string{"Basic dQ=="}, ""},
		{[]string{cookie}, []string{bearer, bearer}, ""},
		{nil, []string{"Basic abc", bearer}, ""},
		{nil, []string{"Bearer calin_" + a.Token.Reveal()}, ""},
		{[]string{SessionCookie + "=" + d.Token.Reveal()}, nil, ""},
	} {
		who := s.AuthenticateRequest(tc.cookies, tc.headers)
		var got string
		if who != nil {
			got = who.Identity.String()
		}
		equal(t, got, tc.want)
	}
	for _, name := range []string{"calin_session", "__Secure-calin_session", "__host-calin_session", "Host-calin_session"} {
		h := []string{name + "=" + a.Token.Reveal()}
		check(t, s.AuthenticateRequest(h, nil) == nil)
		n, e := s.SignOutRequest(h)
		noErr(t, e)
		equal(t, n, 0)
	}
	u := session(t, s, alice)
	n, e := s.SignOutRequest([]string{cookie, b.SetCookie(), cookie, SessionCookie + "=junk"})
	noErr(t, e)
	equal(t, n, 2)
	check(
		t,
		s.AuthenticateSession(a.Token) == nil && s.AuthenticateSession(b.Token) == nil &&
			s.AuthenticateSession(u.Token) != nil,
	)
}

func TestStoreFile(t *testing.T) {
	s, _ := fixture(t)
	equal(t, s.LoadReport().File, Missing)
	equal(t, len(s.ListSessions(alice)), 0)
	equal(t, len(s.ListDeviceTokens(alice)), 0)
	path := s.path
	mode := func(path string) os.FileMode { m, e := os.Stat(path); noErr(t, e); return m.Mode().Perm() }
	put(t, path+".tmp", "stale")
	noErr(t, os.Chmod(path+".tmp", 0666))
	a := session(t, s, alice)
	equal(t, mode(path), 0600)
	before := bytesAt(t, path)
	equal(t, before, fmt.Sprintf(`{
  "version": 1,
  "sessions": [
    {
      "id": "%s",
      "token_sha256": "%x",
      "identity": {
        "kind": "email",
        "value": "alice@example.com"
      },
      "created": 1800000000,
      "last_used": 1800000000,
      "cookie_issued": 1800000000,
      "user_agent": "Firefox/140"
    }
  ],
  "device_tokens": []
}
`, a.Info.ID, hash(a.Token)))
	noErr(t, secret.WriteTemporary(path, []byte("partial")))
	equal(t, bytesAt(t, path), before)
	s = reopen(t, s, allowed)
	check(t, s.AuthenticateSession(a.Token) != nil)
}

func TestCorruptStoreRecovery(t *testing.T) {
	s, c := fixture(t)
	path := s.path
	a := session(t, s, alice)
	before := bytesAt(t, path)
	mode := func(path string) os.FileMode { info, err := os.Stat(path); noErr(t, err); return info.Mode().Perm() }
	for _, tc := range [][2]string{{"", "not a JSON object"},
		{"\x00\x01garbage\x7f", "not a JSON object"},
		{"[]", "not a JSON object"},
		{`{"version":1,"sessions":[{"id":"a","tok`, "EOF while parsing"},
		{`{"sessions":[],"device_tokens":[]}`, "missing field `version`"},
		{strings.Replace(before, "version\": 1", "version\": 2", 1), "unsupported version 2"},
		{strings.Replace(before, fmt.Sprintf("%x", hash(a.Token)), strings.Repeat("A", 64), 1), "64 lowercase hex digits"},
		{strings.Replace(before, fmt.Sprintf("%x", hash(a.Token)), "abc", 1), "64 lowercase hex digits"},
		{strings.Replace(before, "alice@example.com", "no", 1), "not a plausible email address"},
		{`{"version":1,"sessions":null,"device_tokens":[]}`, "null"},
		{`{"version":1,"sessions":[],"sessions":[],"device_tokens":[]}`, "duplicate"}} {
		put(t, path, tc[0])
		noErr(t, os.Chmod(path, 0644))
		s = reopen(t, s, allowed)
		r := s.LoadReport()
		equal(t, r.File, Corrupt)
		check(t, r.PermissionsCorrected && strings.Contains(r.Reason, tc[1]), r)
		equal(t, r.KeptAs, path+".corrupt")
		equal(t, mode(r.KeptAs), 0600)
		equal(t, bytesAt(t, r.KeptAs), tc[0])
		equal(t, logSafe(r.Reason), r.Reason)
		_, err := os.Stat(path)
		check(t, os.IsNotExist(err))
		equal(t, len(s.ListSessions(alice)), 0)
		equal(t, reopen(t, s, allowed).LoadReport().File, Missing)
		replacement := session(t, s, alice)
		s = reopen(t, s, allowed)
		report := s.LoadReport()
		equal(t, report.File, Loaded)
		equal(t, report.Sessions, 1)
		equal(t, report.DeviceTokens, 0)
		check(t, s.AuthenticateSession(replacement.Token) != nil)
	}
	c.Set(start + 1)
	put(t, path, strings.Replace(before, "{", "{\"future_field\":true,", 1))
	s = reopen(t, s, allowed)
	equal(t, len(s.ListSessions(alice)), 1)
	check(t, s.AuthenticateSession(a.Token) != nil)
}

func TestStoreFailure(t *testing.T) {
	s, c := fixture(t)
	for _, path := range []string{s.path, filepath.Join(s.path, "gone")} {
		if path == s.path {
			noErr(t, os.Mkdir(path, 0700))
		}
		_, e := OpenStore(path+"/missing/auth.json", allowed, c, Cookies{})
		check(t, e != nil)
	}
	_, e := OpenStore(s.path, allowed, c, Cookies{})
	check(t, e != nil)
	noErr(t, os.Remove(s.path))
	a := session(t, s, alice)
	before := bytesAt(t, s.path)
	tmp := s.path + ".tmp"
	noErr(t, os.Mkdir(tmp, 0700))
	_, e = s.CreateSession(alice, "")
	check(t, e != nil)
	_, e = s.CreateDeviceToken(alice, "a")
	check(t, e != nil)
	equal(t, len(s.ListSessions(alice)), 1)
	equal(t, len(s.ListDeviceTokens(alice)), 0)
	_, e = s.SignOut(a.Token)
	check(t, e != nil && s.AuthenticateSession(a.Token) == nil)
	_, e = s.RevokeDeviceToken(alice, "none")
	check(t, e != nil && s.Flush() != nil)
	equal(t, bytesAt(t, s.path), before)
	noErr(t, os.Remove(tmp))
	_, e = s.SignOutRequest(nil)
	noErr(t, e)
	check(t, reopen(t, s, allowed).AuthenticateSession(a.Token) == nil)
	d := device(t, s, bob)
	noErr(t, os.Mkdir(tmp, 0700))
	_, e = s.RevokeDeviceToken(bob, d.Info.ID)
	check(t, e != nil)
	noErr(t, os.Remove(tmp))
	c.Advance(29)
	check(t, s.AuthenticateDeviceToken(d.Token) == nil && strings.Contains(bytesAt(t, s.path), d.Info.ID))
	c.Advance(1)
	check(t, s.AuthenticateDeviceToken(d.Token) == nil && !strings.Contains(bytesAt(t, s.path), d.Info.ID))
}

func TestStoreWrites(t *testing.T) {
	s, c := fixture(t)
	noErr(t, s.Flush())
	_, e := s.PurgeExpired()
	noErr(t, e)
	equal(t, s.writes, 0)
	a := session(t, s, alice)
	d := device(t, s, bob)
	equal(t, s.writes, 2)
	for range 29 {
		c.Advance(1)
		s.AuthenticateSession(a.Token)
		s.AuthenticateDeviceToken(d.Token)
	}
	_, e = s.PurgeExpired()
	noErr(t, e)
	_, e = s.RevokeSession(alice, "no")
	noErr(t, e)
	equal(t, s.writes, 2)
	equal(t, reopen(t, s, allowed).ListSessions(alice)[0].LastUsed, uint64(start))
	c.Advance(1)
	s.AuthenticateSession(a.Token)
	equal(t, s.writes, 3)
	c.Advance(5)
	s.AuthenticateSession(a.Token)
	noErr(t, s.Flush())
	noErr(t, s.Flush())
	equal(t, s.writes, 4)
	equal(t, reopen(t, s, allowed).ListSessions(alice)[0].LastUsed, c.Now())
	noErr(t, os.Mkdir(s.path+".tmp", 0700))
	c.Advance(30)
	s.AuthenticateSession(a.Token)
	noErr(t, os.Remove(s.path+".tmp"))
	c.Advance(29)
	s.AuthenticateSession(a.Token)
	equal(t, s.writes, 4)
	c.Advance(1)
	s.AuthenticateSession(a.Token)
	equal(t, s.writes, 5)
	_, e = s.RevokeDeviceToken(bob, d.Info.ID)
	noErr(t, e)
	_, e = s.RevokeSession(alice, a.Info.ID)
	noErr(t, e)
	equal(t, s.writes, 7)
}

func TestConcurrentStore(t *testing.T) {
	s, c := fixture(t)
	a := session(t, s, alice)
	c.Advance(30)
	var wg sync.WaitGroup
	for range 50 {
		wg.Go(func() {
			if s.AuthenticateSession(a.Token) == nil {
				t.Error("session refused")
			}
		})
	}
	wg.Wait()
	equal(t, s.writes, 2)
	for range 12 {
		wg.Go(func() {
			v, e := s.CreateSession(bob, "")
			if e != nil || s.AuthenticateSession(v.Token) == nil {
				t.Error("create session", e)
				return
			}
			d, e := s.CreateDeviceToken(bob, "cli")
			if e != nil || s.AuthenticateDeviceToken(d.Token) == nil {
				t.Error("create token", e)
				return
			}
			if ok, e := s.RevokeDeviceToken(bob, d.Info.ID); !ok || e != nil {
				t.Error("revoke", e)
			}
			for range 5 {
				b, e := os.ReadFile(s.path)
				var file storeFile
				if e != nil || json.Unmarshal(b, &file) != nil {
					t.Error("partial store")
				}
			}
		})
	}
	wg.Wait()
	s = reopen(t, s, allowed)
	equal(t, len(s.ListSessions(bob)), 12)
	equal(t, len(s.ListDeviceTokens(bob)), 0)
}

func TestPurgeExpired(t *testing.T) {
	s, c := fixture(t)
	old := session(t, s, alice)
	c.Advance(10 * 86400)
	recent := session(t, s, bob)
	for i, want := range []int{0, 1, 0} {
		if i == 1 {
			c.Set(start + 30*86400)
		}
		n, err := s.PurgeExpired()
		noErr(t, err)
		equal(t, n, want)
	}
	data := bytesAt(t, s.path)
	check(t, !strings.Contains(data, old.Info.ID) && strings.Contains(data, recent.Info.ID))
	check(t, s.AuthenticateSession(recent.Token) != nil)
}

func TestStorePermissions(t *testing.T) {
	for _, mode := range []os.FileMode{0644, 0660, 0604, 0640, 0666, 0777, 0600, 0400} {
		s, _ := fixture(t)
		a := session(t, s, alice)
		noErr(t, os.Chmod(s.path, mode))
		saved := reopen(t, s, allowed)
		equal(t, saved.LoadReport().PermissionsCorrected, mode&077 != 0)
		info, err := os.Stat(s.path)
		noErr(t, err)
		equal(t, info.Mode().Perm(), min(mode, 0600))
		check(t, saved.AuthenticateSession(a.Token) != nil)
	}
}

func TestClockCorrectionLifetime(t *testing.T) {
	s, c := fixture(t)
	a := session(t, s, alice)
	c.Advance(20 * 86400)
	check(t, s.AuthenticateSession(a.Token) != nil)
	c.Set(start + 1)
	who := s.AuthenticateSession(a.Token)
	check(t, who != nil && who.SetCookie() != "")
	equal(t, s.ListSessions(alice)[0].LastUsed, c.Now())
	c.Advance(30 * 86400)
	check(t, s.AuthenticateSession(a.Token) == nil)
}

func TestRevokeRemovedIdentity(t *testing.T) {
	s, _ := fixture(t)
	a := session(t, s, alice)
	d := device(t, s, alice)
	b := session(t, s, bob)
	kept := device(t, s, bob)
	s.allow, _ = ParseAllowList("sub:robot-1")
	removed := s.dropWhere(func(id Identity) bool { return !s.allow.Allows(id) })
	equal(t, removed, 2)
	s.mu.Lock()
	err := s.revoked(removed)
	s.mu.Unlock()
	noErr(t, err)
	for _, store := range []*Store{s, reopen(t, s, allowed)} {
		check(t, store.AuthenticateSession(a.Token) == nil && store.AuthenticateDeviceToken(d.Token) == nil)
		check(t, store.AuthenticateSession(b.Token) != nil && store.AuthenticateDeviceToken(kept.Token) != nil)
	}
}
