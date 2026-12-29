package push

import (
	"cmp"
	"crypto/sha256"
	"fmt"
	"log/slog"
	"math"
	"slices"
	"sync"

	"calin/internal/proto"
	"calin/internal/secret"
)

const (
	MaxSubscriptionsPerIdentity = 20
	MaxLabelChars               = 80
)

type SubscriptionStore struct {
	path        string
	clock       Clock
	report      LoadReport
	mu          sync.Mutex
	identities  map[string]*identity
	generation  uint64
	writer      secret.SnapshotWriter[storeFile]
	write       func(string, []byte) error
	lastAttempt uint64
}

func (s *SubscriptionStore) Format(f fmt.State, _ rune) {
	fmt.Fprintf(f, "SubscriptionStore(%s)", s.path)
}

func (s *SubscriptionStore) LoadReport() LoadReport { return s.report }

type target struct {
	id       string
	endpoint Endpoint
	keys     subscriberKeys
}

func (t target) Format(f fmt.State, _ rune) {
	fmt.Fprintf(f, "Target(%s, %s)", t.id, t.endpoint.Service())
}

func (s *SubscriptionStore) now() int64 { return int64(min(s.clock.NowMillis(), math.MaxInt64)) }
func (s *SubscriptionStore) Subscribe(who string, r proto.PushSubscriptionRequest, ua string, policy EndpointPolicy) (proto.PushSubscriptionInfo, error) {
	endpoint, err := ValidateEndpoint(r.Endpoint, policy)
	if err != nil {
		return proto.PushSubscriptionInfo{}, err
	}
	keys, err := subscriber(r.P256dh, r.Auth, true)
	if err != nil {
		return proto.PushSubscriptionInfo{}, err
	}
	label := ""
	if r.Label != nil {
		label = cleanText(*r.Label, MaxLabelChars)
	}
	if label == "" {
		label = DescribeUserAgent(ua)
	}
	sub := subscription{
		ID: randomID(), Endpoint: endpoint.url.Reveal(), P256dh: raw.EncodeToString(keys.public.Bytes()), Auth: raw.EncodeToString([]byte(keys.auth.Reveal())),
		Label: label, CreatedAt: s.now(),
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for name, owner := range s.identities {
		if name != who {
			owner.Subs = slices.DeleteFunc(owner.Subs, func(v subscription) bool { return v.Endpoint == sub.Endpoint })
		}
	}
	info := s.owner(who).upsert(sub).info()
	return info, s.changed()
}

func (s *SubscriptionStore) owner(name string) *identity {
	if s.identities[name] == nil {
		s.identities[name] = &identity{Preferences: proto.DefaultPushPreferences()}
	}
	return s.identities[name]
}

func (i *identity) upsert(v subscription) subscription {
	for n, old := range i.Subs {
		if old.Endpoint == v.Endpoint {
			v.CreatedAt, v.ID, v.LastSentAt = old.CreatedAt, old.ID, old.LastSentAt
			i.Subs[n] = v
			return v
		}
	}
	i.Subs = append(i.Subs, v)
	slices.SortStableFunc(i.Subs, func(a, b subscription) int { return cmp.Compare(a.CreatedAt, b.CreatedAt) })
	for len(i.Subs) > MaxSubscriptionsPerIdentity {
		n := 0
		if i.Subs[0].ID == v.ID {
			n = 1
		}
		i.Subs = slices.Delete(i.Subs, n, n+1)
	}
	return v
}

func (v subscription) info() proto.PushSubscriptionInfo {
	e, _ := ValidateEndpoint(v.Endpoint, AllowLoopbackHTTPForDevelopment)
	var last *int64
	if v.LastSentAt != nil {
		last = new(*v.LastSentAt)
	}
	return proto.PushSubscriptionInfo{ID: v.ID, Label: v.Label, EndpointSHA256: fmt.Sprintf("%x", sha256.Sum256([]byte(v.Endpoint))), Service: e.Service(), CreatedAt: v.CreatedAt, LastSentAt: last}
}

func (v subscription) target() (target, bool) {
	e, err := ValidateEndpoint(v.Endpoint, AllowLoopbackHTTPForDevelopment)
	if err != nil {
		return target{}, false
	}
	keys, err := subscriber(v.P256dh, v.Auth, false)
	return target{v.ID, e, keys}, err == nil
}

func (s *SubscriptionStore) targets(who string) (proto.PushPreferences, []target) {
	s.mu.Lock()
	defer s.mu.Unlock()
	owner := s.identities[who]
	if owner == nil {
		return proto.DefaultPushPreferences(), nil
	}
	out := make([]target, 0, len(owner.Subs))
	for _, v := range owner.Subs {
		if t, valid := v.target(); valid {
			out = append(out, t)
		}
	}
	return owner.Preferences, out
}

func (s *SubscriptionStore) List(who string) []proto.PushSubscriptionInfo {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []proto.PushSubscriptionInfo{}
	if owner := s.identities[who]; owner != nil {
		for _, v := range owner.Subs {
			out = append(out, v.info())
		}
	}
	return out
}

func (s *SubscriptionStore) Preferences(who string) proto.PushPreferences {
	s.mu.Lock()
	defer s.mu.Unlock()
	if i := s.identities[who]; i != nil {
		return i.Preferences
	}
	return proto.DefaultPushPreferences()
}

func (s *SubscriptionStore) SetPreferences(who string, p proto.PushPreferences) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.owner(who).Preferences = p
	return s.changed()
}

func (s *SubscriptionStore) Remove(who, id string) (bool, error) { return s.remove(who, id, "") }
func (s *SubscriptionStore) remove(who, id, url string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	owner := s.identities[who]
	if owner == nil {
		return false, nil
	}
	n := len(owner.Subs)
	owner.Subs = slices.DeleteFunc(owner.Subs, func(v subscription) bool { return v.ID == id && (url == "" || url == v.Endpoint) })
	if len(owner.Subs) == n {
		return false, nil
	}
	err := s.changed()
	return err == nil, err
}

func (s *SubscriptionStore) recordSuccess(who, id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	owner := s.identities[who]
	if owner == nil {
		return
	}
	for n, v := range owner.Subs {
		if v.ID == id {
			owner.Subs[n].LastSentAt = new(s.now())
			s.generation++
			if err := s.save(false); err != nil {
				slog.Warn("could not write the push subscription store", "error", err)
			}
			return
		}
	}
}

func (s *SubscriptionStore) changed() error {
	for k, v := range s.identities {
		if len(v.Subs) == 0 && v.Preferences == proto.DefaultPushPreferences() {
			delete(s.identities, k)
		}
	}
	s.generation++
	return s.save(true)
}

func (s *SubscriptionStore) Flush() error { s.mu.Lock(); defer s.mu.Unlock(); return s.save(true) }
func (s *SubscriptionStore) save(immediate bool) error {
	due := func() bool {
		now := s.clock.NowMillis()
		return immediate || now < s.lastAttempt || now-s.lastAttempt >= 30000
	}
	_, err := s.writer.Save(&s.mu, s.generation, due, s.snapshot, s.writeSnapshot)
	if err != nil {
		return storeError(s.path, err)
	}
	return nil
}

func (s *SubscriptionStore) snapshot() (storeFile, uint64) {
	s.lastAttempt = s.clock.NowMillis()
	owners := make(map[string]*identity, len(s.identities))
	for name, owner := range s.identities {
		owners[name] = &identity{owner.Preferences, slices.Clone(owner.Subs)}
	}
	return storeFile{1, owners}, s.generation
}

func (s *SubscriptionStore) writeSnapshot(file storeFile) error {
	b, err := pretty(file)
	if err != nil {
		return err
	}
	return s.write(s.path, b)
}
