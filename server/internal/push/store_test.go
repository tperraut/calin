package push

import (
	"crypto/sha256"
	"encoding/json/v2"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"calin/internal/auth"
	"calin/internal/proto"
	"calin/internal/secret"
)

const start = 1800000000000

func fixture(t *testing.T) (*SubscriptionStore, *ManualClock) {
	t.Helper()
	c := NewManualClock(start)
	s, err := Open(filepath.Join(t.TempDir(), "push.json"), c)
	check(t, err)
	return s, c
}

func reopen(t *testing.T, s *SubscriptionStore) *SubscriptionStore {
	t.Helper()
	r, err := Open(s.path, s.clock)
	check(t, err)
	return r
}

func request(url string) proto.PushSubscriptionRequest {
	return proto.PushSubscriptionRequest{Endpoint: url, P256dh: public, Auth: authKey}
}

func subscribe(t *testing.T, s *SubscriptionStore, who, path string) proto.PushSubscriptionInfo {
	t.Helper()
	info, err := s.Subscribe(who, request(base+path), "", strict)
	check(t, err)
	return info
}

func TestList(t *testing.T) {
	s, _ := fixture(t)
	const url = "https://updates.push.services.mozilla.com/wpush/v2/x"
	info, err := s.Subscribe("alice", request(url), "Mozilla Linux Firefox/3", strict)
	check(t, err)
	equal(t, info.Label, "Firefox on Linux")
	equal(t, info.Service, "updates.push.services.mozilla.com")
	equal(t, info.EndpointSHA256, fmt.Sprintf("%x", sha256.Sum256([]byte(url))))
	equal(t, info.CreatedAt, int64(start))
	equal(t, info.LastSentAt, nil)
	equal(t, len(s.List("bob")), 0)
	for _, store := range []*SubscriptionStore{s, reopen(t, s)} {
		equal(t, reflect.DeepEqual(store.List("alice"), []proto.PushSubscriptionInfo{info}), true)
	}
}

func TestLabels(t *testing.T) {
	s, _ := fixture(t)
	for label, want := range map[string]string{" My\x00phone ": "Myphone", strings.Repeat("😀", 81): strings.Repeat("😀", 80), " \n": "Unknown browser"} {
		r := request(base)
		r.Label = &label
		i, err := s.Subscribe("a", r, "", strict)
		check(t, err)
		equal(t, i.Label, want)
	}
}

func TestSubscriptionValidation(t *testing.T) {
	s, _ := fixture(t)
	p := un64(t, public)
	off := un64(t, public)
	off[40] ^= 0x55
	enc := raw.EncodeToString
	for _, bad := range []string{"not base64!", "", enc(p[:64]), enc(append(p, 0)), enc(off), enc(append([]byte{2}, p[1:33]...)), enc(append([]byte{5}, p[1:]...)), enc(make([]byte, 65))} {
		r := request(base)
		r.P256dh = bad
		_, err := s.Subscribe("a", r, "", strict)
		equal(t, err, ErrP256dh)
	}
	for _, bad := range []string{"", "%%%", enc(make([]byte, 15)), enc(make([]byte, 17))} {
		r := request(base)
		r.Auth = bad
		_, err := s.Subscribe("a", r, "", strict)
		equal(t, err, ErrAuth)
	}
	r := request(base)
	r.Auth += "=="
	r.P256dh += "="
	_, err := s.Subscribe("a", r, "", strict)
	check(t, err)
	for _, url := range []string{"http://push.example.net/p", "https://127.0.0.1/p", "https://localhost/p", "https://push.example.net:8443/p", "https://u:p@push.example.net/p", "https://x.internal/p", base + strings.Repeat("x", 2048), "http://127.0.0.1:9/p"} {
		_, err := s.Subscribe("a", request(url), "", strict)
		_, want := ValidateEndpoint(url, strict)
		equal(t, err, want)
		equal(t, err != nil, true)
	}
	_, err = s.Subscribe("a", request("http://127.0.0.1:9/p"), "", dev)
	check(t, err)
}

func TestResubscribe(t *testing.T) {
	s, c := fixture(t)
	a := subscribe(t, s, "a", "x")
	s.recordSuccess("a", a.ID)
	c.Advance(time.Second)
	r := request(base + "x")
	r.Label = new("Phone")
	r.Auth = raw.EncodeToString(make([]byte, 16))
	r.P256dh = "BP4z9KsN6nGRTbVYI_c7VJSPQTBtkgcy27mlmlMoZIIgDll6e3vCYLocInmYWAmS6TlzAC8wEqKK6PBru3jl7A8"
	b, err := s.Subscribe("a", r, "", strict)
	check(t, err)
	equal(t, b.ID, a.ID)
	equal(t, b.CreatedAt, a.CreatedAt)
	equal(t, b.LastSentAt != nil && *b.LastSentAt == start, true)
	equal(t, b.Label, "Phone")
	equal(t, reflect.DeepEqual(s.List("a"), []proto.PushSubscriptionInfo{b}), true)
	_, targets := s.targets("a")
	equal(t, raw.EncodeToString(targets[0].keys.public.Bytes()), r.P256dh)
	equal(t, raw.EncodeToString([]byte(targets[0].keys.auth.Reveal())), r.Auth)
}

func TestLastOwner(t *testing.T) {
	s, _ := fixture(t)
	subscribe(t, s, "a", "x")
	subscribe(t, s, "b", "x")
	equal(t, len(s.List("a")), 0)
	equal(t, len(s.List("b")), 1)
}

func TestCap(t *testing.T) {
	s, c := fixture(t)
	subscribe(t, s, "b", "b")
	var all []proto.PushSubscriptionInfo
	for i := range 21 {
		all = append(all, subscribe(t, s, "a", fmt.Sprint(i)))
		c.Advance(time.Second)
	}
	equal(t, reflect.DeepEqual(s.List("a"), all[1:]), true)
	equal(t, len(s.List("b")), 1)
	c.Set(1)
	last := subscribe(t, s, "a", "late")
	equal(t, len(s.List("a")), 20)
	equal(t, s.List("a")[0].ID, last.ID)
}

func TestRemove(t *testing.T) {
	s, _ := fixture(t)
	a := subscribe(t, s, "a", "x")
	for _, p := range [][2]string{{"b", a.ID}, {"a", "nope"}, {"a", a.ID}} {
		ok, err := s.Remove(p[0], p[1])
		check(t, err)
		equal(t, ok, p[0] == "a" && p[1] == a.ID)
	}
	equal(t, len(s.List("a")), 0)
	equal(t, len(reopen(t, s).List("a")), 0)
}

func TestPreferences(t *testing.T) {
	s, _ := fixture(t)
	all := proto.DefaultPushPreferences()
	equal(t, all, proto.PushPreferences{Waiting: true, Review: true, Failed: true, Merged: true})
	equal(t, s.Preferences("a"), all)
	quiet := proto.PushPreferences{}
	check(t, s.SetPreferences("alice", quiet))
	equal(t, s.Preferences("alice"), quiet)
	equal(t, s.Preferences("bob"), all)
	equal(t, reopen(t, s).Preferences("alice"), quiet)
	check(t, s.SetPreferences("alice", all))
	equal(t, strings.Contains(read(t, s.path), "alice"), false)
}

func TestPrivateStore(t *testing.T) {
	s, _ := fixture(t)
	_, err := os.Stat(s.path)
	equal(t, os.IsNotExist(err), true)
	subscribe(t, s, "a", "x")
	private(t, s.path)
	var data map[string]any
	check(t, json.Unmarshal([]byte(read(t, s.path)), &data))
	equal(t, data["version"], any(float64(1)))
	check(t, os.Chmod(s.path, 0644))
	report := reopen(t, s).LoadReport()
	equal(t, report.PermissionsCorrected, true)
	private(t, s.path)
	equal(t, report.Subscriptions, 1)
}

func TestConcurrentWrites(t *testing.T) {
	s, _ := fixture(t)
	var wg sync.WaitGroup
	for i := range 16 {
		wg.Go(func() {
			_, err := s.Subscribe("a", request(base+fmt.Sprint(i)), "", strict)
			if err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	r := reopen(t, s)
	equal(t, len(r.List("a")), 16)
	equal(t, reflect.DeepEqual(r.List("a"), s.List("a")), true)
	files, err := os.ReadDir(filepath.Dir(s.path))
	check(t, err)
	equal(t, len(files), 1)
	equal(t, files[0].Name(), "push.json")
}

func TestMissingPreferences(t *testing.T) {
	s, _ := fixture(t)
	write(t, s.path, `{"version":1,"identities":{"alice":{}}}`)
	r := reopen(t, s)
	equal(t, r.LoadReport().File, auth.Loaded)
	equal(t, r.Preferences("alice"), proto.DefaultPushPreferences())
}

func TestPreferencesSequence(t *testing.T) {
	s, _ := fixture(t)
	write(t, s.path, `{"version":1,"identities":{"alice":{"preferences":[true,false,false,true]}}}`)
	r := reopen(t, s)
	equal(t, r.LoadReport().File, auth.Loaded)
	equal(t, r.Preferences("alice"), proto.PushPreferences{Waiting: true, Merged: true})
}

func TestMissingVersion(t *testing.T) {
	s, _ := fixture(t)
	write(t, s.path, "{\n  \"identities\": {}\n}\n")
	r := reopen(t, s).LoadReport()
	equal(t, r.File, auth.Corrupt)
	equal(t, r.Reason, "missing field `version` at line 3 column 1")
	write(t, s.path, `{"version":0,"identities":{}}`)
	equal(t, reopen(t, s).LoadReport().Reason, "unsupported version 0")
}

func TestLoadUnknownValues(t *testing.T) {
	s, _ := fixture(t)
	a := subscribe(t, s, "alice", "x")
	good := read(t, s.path)
	for name, extra := range map[string]string{
		"duplicate": `"extra":{"a":1,"a":2},`,
		"unknown":   `"extra":1,"extra":2,`,
		"utf8":      "\"extra\":\"\xff\",",
		"surrogate": `"extra":"\ud800",`,
	} {
		for _, field := range []string{"version", "subscriptions", "id", "waiting"} {
			t.Run(name+"/"+field, func(t *testing.T) {
				key := fmt.Sprintf("%q:", field)
				b := strings.Replace(good, key, extra+key, 1)
				equal(t, b != good, true)
				write(t, s.path, b)
				r := reopen(t, s)
				equal(t, r.LoadReport().File, auth.Loaded)
				equal(t, r.List("alice")[0].ID, a.ID)
			})
		}
	}
}

func TestDuplicateIdentity(t *testing.T) {
	s, _ := fixture(t)
	a := subscribe(t, s, "alice", "x")
	write(t, s.path, strings.Replace(read(t, s.path), `"alice":`, `"alice":{}, "alice":`, 1))
	r := reopen(t, s)
	equal(t, r.LoadReport().File, auth.Loaded)
	equal(t, r.List("alice")[0].ID, a.ID)
}

func TestInvalidKnownFields(t *testing.T) {
	s, _ := fixture(t)
	subscribe(t, s, "alice", "x")
	good := read(t, s.path)
	for _, bad := range []string{
		strings.Replace(good, `"id":`, `"id":"twice","id":`, 1),
		strings.Replace(good, `"version":`, `"version":1,"version":`, 1),
		strings.Replace(good, "Unknown browser", "\xff", 1),
		strings.Replace(good, "alice", `\ud800`, 1),
	} {
		write(t, s.path, bad)
		equal(t, reopen(t, s).LoadReport().File, auth.Corrupt)
	}
}

func TestCorruptStore(t *testing.T) {
	for _, bad := range []string{"{not json", "[]", "", `{"version":9,"identities":{}}`, `{"version":1,"identities":{"alice":{"subscriptions":[{}]}}}`} {
		s, _ := fixture(t)
		write(t, s.path, bad)
		r := reopen(t, s)
		report := r.LoadReport()
		equal(t, report.File, auth.Corrupt)
		equal(t, report.KeptAs, s.path+".corrupt")
		equal(t, report.Reason != "", true)
		equal(t, read(t, report.KeptAs), bad)
		equal(t, len(r.List("alice")), 0)
		subscribe(t, r, "alice", "x")
		again := reopen(t, r).LoadReport()
		equal(t, again.File, auth.Loaded)
		equal(t, again.Subscriptions, 1)
	}
}

func TestDropInvalid(t *testing.T) {
	s, _ := fixture(t)
	for _, path := range []string{"good", "bad", "bad2"} {
		subscribe(t, s, "a", path)
	}
	write(t, s.path, strings.ReplaceAll(read(t, s.path), base+"bad", "https://localhost/bad"))
	r := reopen(t, s)
	equal(t, r.LoadReport().InvalidDropped, 2)
	equal(t, len(r.List("a")), 1)
	equal(t, strings.Contains(read(t, s.path), "localhost"), false)
}

func TestListDuringStoreWrite(t *testing.T) {
	for _, fail := range []bool{false, true} {
		s, c := fixture(t)
		a := subscribe(t, s, "a", "x")
		started, release := make(chan struct{}), make(chan struct{})
		s.write = func(path string, data []byte) error {
			close(started)
			<-release
			if fail {
				return os.ErrPermission
			}
			return secret.WriteAtomically(path, data)
		}
		writing := make(chan error, 1)
		go func() { _, err := s.Subscribe("b", request(base+"y"), "", strict); writing <- err }()
		<-started
		c.Advance(time.Second)
		read := make(chan int, 1)
		go func() {
			s.recordSuccess("a", a.ID)
			read <- len(s.List("b"))
		}()
		select {
		case n := <-read:
			close(release)
			equal(t, n, 1)
		case <-time.After(time.Second):
			close(release)
			<-writing
			<-read
			t.Fatal("subscription access waited for disk")
		}
		equal(t, <-writing != nil, fail)
		s.write = secret.WriteAtomically
		check(t, s.Flush())
		saved := reopen(t, s)
		equal(t, *saved.List("a")[0].LastSentAt, int64(start+1000))
		equal(t, len(saved.List("b")), 1)
	}
}

func TestSuccessCoalesced(t *testing.T) {
	s, c := fixture(t)
	a := subscribe(t, s, "a", "x")
	for range 10 {
		c.Advance(time.Second)
		s.recordSuccess("a", a.ID)
	}
	equal(t, *s.List("a")[0].LastSentAt, int64(start+10000))
	equal(t, reopen(t, s).List("a")[0].LastSentAt, nil)
	c.Advance(30 * time.Second)
	s.recordSuccess("a", a.ID)
	equal(t, *reopen(t, s).List("a")[0].LastSentAt, int64(start+40000))
	c.Advance(time.Second)
	s.recordSuccess("a", a.ID)
	equal(t, *reopen(t, s).List("a")[0].LastSentAt, int64(start+40000))
	check(t, s.Flush())
	equal(t, *reopen(t, s).List("a")[0].LastSentAt, int64(start+41000))
	fi, err := os.Stat(s.path)
	check(t, err)
	check(t, s.Flush())
	s.recordSuccess("a", "none")
	s.recordSuccess("b", a.ID)
	check(t, s.Flush())
	after, err := os.Stat(s.path)
	check(t, err)
	equal(t, os.SameFile(fi, after), true)
}

func TestGone(t *testing.T) {
	s, _ := fixture(t)
	a := subscribe(t, s, "a", "x")
	for _, p := range [][2]string{{"a", "y"}, {"b", "x"}, {"a", "x"}} {
		ok, err := s.remove(p[0], a.ID, base+p[1])
		check(t, err)
		equal(t, ok, p[0] == "a" && p[1] == "x")
	}
	equal(t, len(reopen(t, s).List("a")), 0)
}

func TestUnwritableStore(t *testing.T) {
	_, err := Open(filepath.Join(t.TempDir(), "no", "such"), SystemClock{})
	equal(t, err != nil, true)
}

func TestUnreadableStore(t *testing.T) {
	path := t.TempDir()
	_, err := Open(path, SystemClock{})
	equal(t, strings.Contains(err.Error(), path), true)
	fi, err := os.Stat(path)
	check(t, err)
	equal(t, fi.IsDir(), true)
	_, err = os.Stat(path + ".corrupt")
	equal(t, os.IsNotExist(err), true)
}

func TestHideEndpoints(t *testing.T) {
	s, _ := fixture(t)
	subscribe(t, s, "a", "secret-capability-path")
	_, targets := s.targets("a")
	equal(t, strings.Contains(fmt.Sprint(targets), "push.example.net"), true)
	for _, v := range []any{s, targets, targets[0].endpoint} {
		hidden(t, v, "secret-capability-path", public, authKey)
	}
}

func hidden(t *testing.T, v any, secrets ...string) {
	t.Helper()
	out := fmt.Sprintf("%v %+v %#v %x", v, v, v, v)
	for _, s := range secrets {
		if strings.Contains(out, s) {
			t.Fatal("secret shown")
		}
	}
}

func TestRemovalThatWasNotSaved(t *testing.T) {
	s, _ := fixture(t)
	a := subscribe(t, s, "a", "x")
	s.write = func(string, []byte) error { return os.ErrPermission }
	removed, err := s.Remove("a", a.ID)
	equal(t, removed, false)
	equal(t, err != nil, true)
}
