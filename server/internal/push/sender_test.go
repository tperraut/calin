package push

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"calin/internal/proto"
	"calin/internal/push/pushtest"
	"calin/internal/text"
)

const (
	waiting  = proto.PushKindWaiting
	review   = proto.PushKindReview
	failed   = proto.PushKindFailed
	merged   = proto.PushKindMerged
	testKind = proto.PushKindTest
)

type sentRequest struct {
	path    string
	headers http.Header
	body    []byte
}
type deliveryFixture struct {
	*Sender
	t            *testing.T
	c            *ManualClock
	server       *httptest.Server
	mu           sync.Mutex
	requests     []sentRequest
	active, peak atomic.Int32
}

func deliveries(t *testing.T) *deliveryFixture {
	s, c := fixture(t)
	_, keys := keyFile(t)
	cfg := NewConfig(subject)
	cfg.EndpointPolicy = dev
	cfg.Concurrency = 3
	cfg.RequestTimeout = 300 * time.Millisecond
	sender, err := NewSender(keys, s, c, cfg)
	check(t, err)
	f := &deliveryFixture{Sender: sender, t: t, c: c}
	f.server = httptest.NewServer(http.HandlerFunc(f.answer))
	t.Cleanup(f.server.Close)
	t.Cleanup(sender.Close)
	return f
}

func (f *deliveryFixture) answer(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		f.t.Error("expected POST")
	}
	body, err := io.ReadAll(r.Body)
	if err != nil {
		f.t.Error(err)
		return
	}
	n := f.active.Add(1)
	defer f.active.Add(-1)
	f.mu.Lock()
	f.requests = append(f.requests, sentRequest{r.URL.Path, r.Header.Clone(), body})
	f.peak.Store(max(n, f.peak.Load()))
	f.mu.Unlock()
	parts := strings.Split(r.URL.Path, "/")
	status, _ := strconv.Atoi(parts[1])
	switch parts[2] {
	case "secret-capability":
		w.WriteHeader(status)
		token := r.Header.Get("Authorization")
		jwt, key, _ := strings.Cut(token[8:], ", k=")
		fmt.Fprintln(w, "bad\nrequest", f.server.URL+r.RequestURI, r.RequestURI, public, authKey, token, jwt, key)
		return
	case "limit":
		w.WriteHeader(status)
		_, _ = io.WriteString(w, strings.Repeat(" ", 4095)+"xy")
		return
	case "slow":
		<-r.Context().Done()
		return
	case "delay":
		time.Sleep(40 * time.Millisecond)
	case "redirect":
		w.Header().Set("Location", f.server.URL+"/201/followed")
	case "big":
		w.Header().Set("Content-Length", "100000000")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, strings.Repeat("z", 8192))
		return
	}
	w.WriteHeader(status)
	_, _ = io.WriteString(w, " service said\né ")
}

func (f *deliveryFixture) received() []sentRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]sentRequest(nil), f.requests...)
}

func (f *deliveryFixture) add(who, path string) string {
	f.t.Helper()
	info, err := f.store.Subscribe(who, request(f.server.URL+path), "", dev)
	check(f.t, err)
	return info.ID
}

func payload(kind proto.PushKind, id string) proto.PushPayload {
	p := proto.PushPayload{Kind: kind, Title: "Calin", Body: "It works.", Path: "/"}
	if id != "" {
		p.SessionID = &id
	}
	return p
}

func (f *deliveryFixture) send(who string, k proto.PushKind, id string) SendReport {
	f.t.Helper()
	r, err := f.Send(f.t.Context(), who, k, payload(k, id))
	check(f.t, err)
	return r
}

func (f *deliveryFixture) once() Delivery { return f.send("a", waiting, "sess-1").Deliveries[0] }
func TestRoundTrip(t *testing.T) {
	f := deliveries(t)
	id := f.add("a", "/201/device-a")
	r := f.once()
	equal(t, r.SubscriptionID, id)
	equal(t, r.Service, "127.0.0.1")
	equal(t, r.Outcome, Accepted)
	all := f.received()
	equal(t, len(all), 1)
	v := all[0]
	equal(t, v.path, "/201/device-a")
	for h, want := range map[string]string{"Content-Encoding": "aes128gcm", "Content-Type": "application/octet-stream", "TTL": "86400", "Urgency": "high", "User-Agent": "calin-push/0.0.1"} {
		equal(t, v.headers.Get(h), want)
	}
	topic := v.headers.Get("Topic")
	equal(t, len(topic), 32)
	equal(t, len(un64(t, topic)), 24)
	equal(t, strings.Contains(topic, "sess-1"), false)
	b := v.body
	equal(t, len(b) <= 4096, true)
	equal(t, binary.BigEndian.Uint32(b[16:20]), uint32(4096))
	equal(t, b[20], byte(65))
	equal(t, b[21], byte(4))
	pub := f.keys.PushKey().PublicKey
	equal(t, raw.EncodeToString(b[21:86]) == pub, false)
	verifyToken(t, v.headers.Get("Authorization"), pub, f.server.URL, start/1000+43200)
	p, err := proto.Unmarshal[proto.PushPayload]([]byte(decrypt(t, b)))
	check(t, err)
	equal(t, reflect.DeepEqual(p, payload(waiting, "sess-1")), true)
	equal(t, *f.store.List("a")[0].LastSentAt, int64(start))
}

func TestFakeService(t *testing.T) {
	f := deliveries(t)
	service := pushtest.Start()
	defer service.Close()
	for _, r := range []proto.PushSubscriptionRequest{service.Subscription("phone"), service.GoneSubscription("old")} {
		_, err := f.store.Subscribe("a", r, "", dev)
		check(t, err)
	}
	equal(t, len(f.send("a", testKind, "").Deliveries), 2)
	received := service.WaitFor(1, 5*time.Second)
	equal(t, len(received), 1)
	equal(t, received[0].Device, "phone")
	equal(t, received[0].Payload, payload(testKind, ""))
	equal(t, len(f.store.List("a")), 1)
}

func TestPushConnections(t *testing.T) {
	f := deliveries(t)
	f.config.Concurrency = 5
	arrived := make(chan string, 5)
	release := make(chan struct{}, 5)
	closed := make(chan struct{}, 10)
	s := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		arrived <- r.RemoteAddr
		select {
		case <-release:
		case <-r.Context().Done():
			return
		}
		w.WriteHeader(201)
	}))
	s.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		if state == http.StateClosed {
			closed <- struct{}{}
		}
	}
	s.Start()
	defer s.Close()
	for n := range 5 {
		_, err := f.store.Subscribe("a", request(fmt.Sprintf("%s/%d", s.URL, n)), "", dev)
		check(t, err)
	}
	peers := map[string]bool{}
	for n := range 2 {
		done := make(chan error, 1)
		go func() {
			r, err := f.Send(t.Context(), "a", waiting, payload(waiting, fmt.Sprint(n)))
			for _, d := range r.Deliveries {
				if d.Outcome != Accepted {
					t.Error(d.Outcome)
				}
			}
			done <- err
		}()
		for range 5 {
			select {
			case addr := <-arrived:
				peers[addr] = true
			case <-time.After(2 * time.Second):
				t.Fatal("missing connection")
			}
		}
		for range 5 {
			release <- struct{}{}
		}
		check(t, <-done)
	}
	equal(t, len(peers), 6)
	f.Close()
	for range len(peers) {
		select {
		case <-closed:
		case <-time.After(2 * time.Second):
			t.Fatal("connection still open")
		}
	}
}

func TestStatuses(t *testing.T) {
	f := deliveries(t)
	for code, want := range map[int]Outcome{201: Accepted, 202: Accepted, 404: Gone, 410: Gone, 413: Failed, 429: Failed, 500: Failed, 503: Failed, 403: Failed, 200: Failed} {
		who := fmt.Sprint(code)
		id := f.add(who, "/"+who+"/a")
		d := f.send(who, review, "s").Deliveries[0]
		equal(t, d.Outcome, want)
		equal(t, d.Removed, want == Gone)
		list := f.store.List(who)
		equal(t, len(list) == 0, want == Gone)
		if want == Failed {
			equal(t, list[0].ID, id)
			equal(t, list[0].LastSentAt, nil)
			x := d.Failure
			equal(t, x.Status, code)
			equal(t, x.IsRetryable(), code == 429 || code >= 500)
			equal(t, x.Error(), text.LogSafe(x.Error(), 500))
			equal(t, strings.Contains(x.Error(), "127.0.0.1"), false)
			if code == 500 {
				equal(t, x.Error(), "the push service failed with 500: service said??")
			}
		}
	}
}

func TestTimeout(t *testing.T) {
	f := deliveries(t)
	f.add("a", "/201/slow")
	begin := time.Now()
	x := f.once().Failure
	equal(t, x.Kind, Timeout)
	equal(t, x.Error(), "no answer within 300ms")
	equal(t, x.IsRetryable(), true)
	equal(t, time.Since(begin) < 3*time.Second, true)
}

func TestTransport(t *testing.T) {
	f := deliveries(t)
	f.add("a", "/201/a")
	f.server.Close()
	x := f.once().Failure
	equal(t, x.Kind, Transport)
	equal(t, x.IsRetryable(), true)
}

func TestRedirect(t *testing.T) {
	f := deliveries(t)
	f.add("a", "/307/redirect")
	x := f.once().Failure
	equal(t, x.Kind, Redirect)
	equal(t, x.Status, 307)
	equal(t, len(f.received()), 1)
}

func TestBigResponse(t *testing.T) {
	f := deliveries(t)
	f.add("a", "/201/big")
	f.add("b", "/500/big")
	begin := time.Now()
	equal(t, f.once().Outcome, Accepted)
	x := f.send("b", review, "s").Deliveries[0].Failure
	equal(t, x.Status, 500)
	equal(t, x.Excerpt, strings.Repeat("z", 200)+"...")
	f.add("c", "/500/limit")
	equal(t, f.send("c", review, "s").Deliveries[0].Failure.Excerpt, "x")
	equal(t, time.Since(begin) < 3*time.Second, true)
}

func TestFilter(t *testing.T) {
	f := deliveries(t)
	f.add("a", "/201/a")
	check(t, f.store.SetPreferences("a", proto.PushPreferences{Review: true, Merged: true}))
	for _, k := range []proto.PushKind{waiting, failed} {
		equal(t, f.send("a", k, string(k)).Status, Disabled)
	}
	for _, k := range []proto.PushKind{review, merged} {
		equal(t, len(f.send("a", k, string(k)).Deliveries), 1)
	}
	equal(t, len(f.send("a", testKind, "").Deliveries), 1)
	a := f.received()
	equal(t, len(a), 3)
	for _, v := range a {
		equal(t, v.headers.Get("Urgency"), "normal")
	}
	equal(t, a[2].headers.Get("Topic"), "")
	p, err := proto.Unmarshal[proto.PushPayload]([]byte(decrypt(t, a[2].body)))
	check(t, err)
	equal(t, p.Kind, testKind)
}

func TestEmpty(t *testing.T) {
	f := deliveries(t)
	r := f.send("a", waiting, "x")
	equal(t, r.Status, Sent)
	equal(t, len(r.Deliveries), 0)
	f.add("a", "/201/a")
	equal(t, len(f.send("a", waiting, "x").Deliveries), 1)
}

func TestSessionThrottle(t *testing.T) {
	f := deliveries(t)
	f.add("a", "/201/a")
	f.add("b", "/201/b")
	equal(t, len(f.send("a", waiting, "1").Deliveries), 1)
	equal(t, f.send("a", review, "1").Status, Throttled)
	equal(t, len(f.send("a", waiting, "2").Deliveries), 1)
	equal(t, len(f.send("b", waiting, "1").Deliveries), 1)
	equal(t, len(f.send("a", testKind, "").Deliveries), 1)
	f.c.Advance(59 * time.Second)
	equal(t, f.send("a", failed, "1").Status, Throttled)
	f.c.Advance(time.Second)
	equal(t, len(f.send("a", failed, "1").Deliveries), 1)
	f.c.Advance(time.Minute)
	check(t, f.store.SetPreferences("a", proto.PushPreferences{Review: true}))
	equal(t, f.send("a", waiting, "1").Status, Disabled)
	equal(t, len(f.send("a", review, "1").Deliveries), 1)
}

func TestTestThrottle(t *testing.T) {
	f := deliveries(t)
	f.add("a", "/201/a")
	equal(t, len(f.send("a", testKind, "").Deliveries), 1)
	f.c.Advance(9 * time.Second)
	equal(t, f.send("a", testKind, "").Status, Throttled)
	f.c.Advance(time.Second)
	equal(t, len(f.send("a", testKind, "").Deliveries), 1)
}

func TestClockBack(t *testing.T) {
	f := deliveries(t)
	f.add("a", "/201/a")
	equal(t, f.once().Outcome, Accepted)
	f.c.Set(start - 3600000)
	equal(t, f.once().Outcome, Accepted)
}

func TestConcurrency(t *testing.T) {
	f := deliveries(t)
	for i := range 7 {
		f.add("a", fmt.Sprintf("/201/delay/%d", i))
	}
	f.add("a", "/410/gone")
	begin := time.Now()
	d := f.send("a", waiting, "s").Deliveries
	equal(t, len(d), 8)
	listed := f.store.List("a")
	equal(t, len(listed), 7)
	for n, v := range listed {
		equal(t, d[n].SubscriptionID, v.ID)
		equal(t, d[n].Outcome, Accepted)
	}
	equal(t, f.peak.Load() > 1 && f.peak.Load() <= 3, true)
	equal(t, time.Since(begin) < 1800*time.Millisecond, true)
}

func TestClaimOnce(t *testing.T) {
	f := deliveries(t)
	f.add("a", "/201/a")
	var wg sync.WaitGroup
	var sent atomic.Int32
	for range 8 {
		wg.Go(func() {
			r, err := f.Send(t.Context(), "a", waiting, payload(waiting, "x"))
			if err != nil {
				t.Error(err)
			}
			if r.Status == Sent {
				sent.Add(1)
			}
		})
	}
	wg.Wait()
	equal(t, sent.Load(), int32(1))
	equal(t, len(f.received()), 1)
}

func TestLongText(t *testing.T) {
	f := deliveries(t)
	f.add("a", "/201/a")
	p := payload(waiting, "s")
	p.Title = strings.Repeat("t", 200)
	p.Body = strings.Repeat("é", 500)
	r, err := f.Send(t.Context(), "a", review, p)
	check(t, err)
	equal(t, r.Deliveries[0].Outcome, Accepted)
	got, err := proto.Unmarshal[proto.PushPayload]([]byte(decrypt(t, f.received()[0].body)))
	check(t, err)
	equal(t, got.Title, strings.Repeat("t", 120))
	equal(t, got.Body, strings.Repeat("é", 300))
	equal(t, got.Kind, review)
	p.Path = strings.Repeat("p", 4000)
	_, err = f.Send(t.Context(), "a", waiting, p)
	_, ok := err.(PayloadTooLarge)
	equal(t, ok, true)
	equal(t, len(f.received()), 1)
	p.Title = strings.Repeat("\U0010ffff", 120)
	p.Body = strings.Repeat("\"", 300)
	p.Path = strings.Repeat("x", 200)
	p.SessionID = &p.Path
	_, err = f.Send(t.Context(), "a", waiting, p)
	check(t, err)
}

func TestStrictSender(t *testing.T) {
	f := deliveries(t)
	f.add("a", "/201/a")
	s, err := NewSender(f.keys, f.store, f.c, NewConfig(subject))
	check(t, err)
	f.Sender = s
	equal(t, f.once().Failure.Error(), ErrNotHTTPS.Error())
	equal(t, len(f.received()), 0)
}

func TestSubject(t *testing.T) {
	f := deliveries(t)
	for s, ok := range map[string]bool{subject: true, "https://example.com/contact": true, "mailto:": false, "mailto:not an address": false, "ops@example.com": false, "http://example.com": false, "https://": false, "": false} {
		_, err := NewSender(f.keys, f.store, f.c, NewConfig(s))
		equal(t, err == nil, ok)
	}
}

func TestNoSecrets(t *testing.T) {
	var log bytes.Buffer
	defer slog.SetDefault(slog.Default())
	slog.SetDefault(slog.New(slog.NewTextHandler(&log, nil)))
	f := deliveries(t)
	f.add("a", "/500/secret-capability")
	d := f.once()
	token := f.received()[0].headers.Get("Authorization")
	jwt, _, _ := strings.Cut(token[8:], ", ")
	for _, v := range []any{d, d.Failure, d.Failure.Error(), f.Sender, f.store, log.String()} {
		hidden(t, v, "secret-capability", authKey, public, jwt, token, f.keys.public)
	}
	equal(t, d.Failure.Excerpt, "bad?request"+strings.Repeat(" REDACTED", 7))
	equal(t, strings.Contains(log.String(), d.Failure.Error()), true)
	equal(t, strings.Count(log.String(), "\n"), 1)
}
