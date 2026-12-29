package pushtest

import (
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"time"

	"calin/internal/proto"
)

type ReceivedPush struct {
	Device  string
	Payload proto.PushPayload
	Headers map[string]string
}
type device struct {
	name   string
	secret *ecdh.PrivateKey
	auth   []byte
}
type Service struct {
	server   *httptest.Server
	mu       sync.Mutex
	devices  map[string]device
	received []ReceivedPush
	arrived  chan struct{}
}

func Start() *Service {
	s := &Service{devices: make(map[string]device), arrived: make(chan struct{})}
	s.server = httptest.NewServer(http.HandlerFunc(s.handle))
	return s
}

func (s *Service) Origin() string { return s.server.URL }
func (s *Service) Close()         { s.server.Close() }
func (s *Service) Subscription(name string) proto.PushSubscriptionRequest {
	return s.device(name, "/push/"+name)
}

func (s *Service) GoneSubscription(name string) proto.PushSubscriptionRequest {
	return s.device(name, "/gone/"+name)
}

func (s *Service) device(name, path string) proto.PushSubscriptionRequest {
	k, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		panic(err)
	}
	a := make([]byte, 16)
	rand.Read(a)
	s.mu.Lock()
	s.devices[path] = device{name, k, a}
	s.mu.Unlock()
	enc := base64.RawURLEncoding.EncodeToString
	return proto.PushSubscriptionRequest{Endpoint: s.Origin() + path, P256dh: enc(k.PublicKey().Bytes()), Auth: enc(a), Label: &name}
}

func (s *Service) Received() []ReceivedPush {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.received)
}

func (s *Service) WaitFor(n int, timeout time.Duration) []ReceivedPush {
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	for {
		s.mu.Lock()
		if len(s.received) >= n {
			r := slices.Clone(s.received)
			s.mu.Unlock()
			return r
		}
		next := s.arrived
		s.mu.Unlock()
		select {
		case <-next:
		case <-timer.C:
			panic("missing push messages")
		}
	}
}

func (s *Service) handle(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	d, ok := s.devices[r.URL.Path]
	s.mu.Unlock()
	if !ok {
		w.WriteHeader(404)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/gone/") {
		w.WriteHeader(410)
		return
	}
	b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 4096))
	if err != nil {
		w.WriteHeader(413)
		return
	}
	raw, err := Decrypt(b, d.secret, d.auth)
	if err != nil {
		w.WriteHeader(400)
		return
	}
	p, err := proto.Unmarshal[proto.PushPayload](raw)
	if err != nil {
		w.WriteHeader(400)
		return
	}
	headers := make(map[string]string)
	for k := range r.Header {
		headers[strings.ToLower(k)] = r.Header.Get(k)
	}
	s.mu.Lock()
	s.received = append(s.received, ReceivedPush{d.name, p, headers})
	close(s.arrived)
	s.arrived = make(chan struct{})
	s.mu.Unlock()
	w.WriteHeader(201)
}
