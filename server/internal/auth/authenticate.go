package auth

import (
	"log/slog"
	"slices"

	"calin/internal/secret"
)

type Authenticated struct {
	Identity Identity
	ID       string
	Device   bool
	cookie   secret.Secret
}

func (a Authenticated) SetCookie() string { return a.cookie.Reveal() }
func (s *Store) AuthenticateRequest(cookies, authorization []string) *Authenticated {
	if len(authorization) > 1 {
		return nil
	}
	if len(authorization) == 1 && isBearer(authorization[0]) {
		return s.AuthenticateDeviceToken(DeviceFromHeader(authorization[0]))
	}
	return s.AuthenticateSession(s.cookies.Session(cookies))
}

func (s *Store) findSession(token secret.Secret) int {
	if !tokenShape(token.Reveal()) {
		return -1
	}
	h := hash(token)
	i := -1
	for j, r := range s.file.Sessions {
		if sameHash(r.Hash, h) {
			i = j
		}
	}
	return i
}

func (s *Store) AuthenticateSession(token secret.Secret) *Authenticated {
	if !tokenShape(token.Reveal()) {
		return nil
	}
	now := s.clock.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	defer s.afterLookup()
	i := s.findSession(token)
	if i < 0 {
		return nil
	}
	r := &s.file.Sessions[i]
	if r.Created > plus(now, 60) {
		return nil
	}
	if r.expired(now) {
		s.file.Sessions = slices.Delete(s.file.Sessions, i, i+1)
		s.dirty = true
		return nil
	}
	if !s.allowed(r.Identity) {
		return nil
	}
	a := &Authenticated{Identity: r.Identity, ID: r.ID}
	if now != r.LastUsed {
		r.LastUsed = now
		s.dirty = true
	}
	if now < r.CookieIssued || now-r.CookieIssued >= 86400 {
		r.CookieIssued = now
		s.dirty = true
		a.cookie = secret.New(s.cookies.SetSession(token))
	}
	return a
}

func (s *Store) AuthenticateDeviceToken(token secret.Secret) *Authenticated {
	if ParseDeviceToken(token.Reveal()).Reveal() == "" {
		return nil
	}
	now := s.clock.Now()
	h := hash(token)
	s.mu.Lock()
	defer s.mu.Unlock()
	defer s.afterLookup()
	i := -1
	for j, r := range s.file.Devices {
		if sameHash(h, r.Hash) {
			i = j
		}
	}
	if i < 0 {
		return nil
	}
	r := &s.file.Devices[i]
	if r.Created > plus(now, 60) || !s.allowed(r.Identity) {
		return nil
	}
	if r.LastUsed == nil || *r.LastUsed != now {
		r.LastUsed = &now
		s.dirty = true
	}
	return &Authenticated{Identity: r.Identity, ID: r.ID, Device: true}
}

func (s *Store) allowed(id Identity) bool {
	if s.allow.Allows(id) {
		return true
	}
	s.dropWhere(func(owner Identity) bool { return owner == id })
	s.dirty = true
	if err := s.save(true); err != nil {
		slog.Warn("could not write the sign-in store", "error", err)
	}
	return false
}

func (s *Store) afterLookup() {
	if err := s.save(false); err != nil {
		slog.Warn("could not write the sign-in store", "error", err)
	}
}
