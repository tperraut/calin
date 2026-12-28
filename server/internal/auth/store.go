package auth

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"calin/internal/secret"
)

var (
	ErrInvalidName = errors.New(
		"the device token name is empty, too long or has a control character",
	)
	ErrTooManyDeviceTokens = errors.New("this identity already has 100 device tokens")
)

type SessionInfo struct {
	ID                string
	Identity          Identity
	Created, LastUsed uint64
	UserAgent         string
}

func (r sessionRecord) info() SessionInfo {
	return SessionInfo{r.ID, r.Identity, r.Created, r.LastUsed, r.UserAgent}
}

type DeviceTokenInfo struct {
	ID       string
	Identity Identity
	Name     string
	Created  uint64
	LastUsed *uint64
}

func (r deviceRecord) info() DeviceTokenInfo {
	return DeviceTokenInfo{r.ID, r.Identity, r.Name, r.Created, clone(r.LastUsed)}
}

type NewSession struct {
	Info    SessionInfo
	Token   secret.Secret
	cookies Cookies
}

func (n NewSession) SetCookie() string { return n.cookies.SetSession(n.Token) }

type NewDeviceToken struct {
	Info  DeviceTokenInfo
	Token secret.Secret
}

func (s *Store) CreateSession(id Identity, agent string) (NewSession, error) {
	token, recordID, err := newCredential("")
	if err != nil {
		return NewSession{}, err
	}
	now := s.clock.Now()
	r := sessionRecord{recordID, hash(token), id, now, now, now, cleanText(agent)}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.allow.Allows(id) {
		return NewSession{}, fmt.Errorf("%s is not on the allow-list", id)
	}
	s.dropExpired(now)
	s.makeSessionRoom(id)
	s.file.Sessions = append(s.file.Sessions, r)
	s.generation++
	if err := s.save(true); err != nil {
		s.file.Sessions = slices.DeleteFunc(
			s.file.Sessions,
			func(v sessionRecord) bool { return v.ID == r.ID },
		)
		s.generation++
		return NewSession{}, err
	}
	return NewSession{r.info(), token, s.cookies}, nil
}

func (s *Store) makeSessionRoom(id Identity) {
	for {
		n, oldest := 0, -1
		for i, r := range s.file.Sessions {
			if r.Identity == id {
				n++
				if oldest < 0 || r.LastUsed < s.file.Sessions[oldest].LastUsed {
					oldest = i
				}
			}
		}
		if n < 100 {
			return
		}
		remove := s.file.Sessions[oldest].ID
		s.file.Sessions = slices.DeleteFunc(
			s.file.Sessions,
			func(v sessionRecord) bool { return v.ID == remove },
		)
	}
}

func validDeviceName(name string) bool {
	return name != "" && utf8.RuneCountInString(name) <= 80 && !strings.ContainsFunc(name, unicode.IsControl)
}

func (s *Store) CreateDeviceToken(id Identity, name string) (NewDeviceToken, error) {
	name = strings.TrimSpace(name)
	if !validDeviceName(name) {
		return NewDeviceToken{}, ErrInvalidName
	}
	token, recordID, err := newCredential(DeviceTokenPrefix)
	if err != nil {
		return NewDeviceToken{}, err
	}
	r := deviceRecord{recordID, hash(token), id, name, s.clock.Now(), nil}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.allow.Allows(id) {
		return NewDeviceToken{}, fmt.Errorf("%s is not on the allow-list", id)
	}
	count := 0
	for _, v := range s.file.Devices {
		if v.Identity == id {
			count++
		}
	}
	if count >= 100 {
		return NewDeviceToken{}, ErrTooManyDeviceTokens
	}
	s.file.Devices = append(s.file.Devices, r)
	s.generation++
	if err := s.save(true); err != nil {
		s.file.Devices = slices.DeleteFunc(
			s.file.Devices,
			func(v deviceRecord) bool { return v.ID == r.ID },
		)
		s.generation++
		return NewDeviceToken{}, err
	}
	return NewDeviceToken{r.info(), token}, nil
}

func (s *Store) ListSessions(id Identity) []SessionInfo {
	now := s.clock.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	var list []SessionInfo
	for _, r := range s.file.Sessions {
		if r.Identity == id && !r.expired(now) {
			list = append(list, r.info())
		}
	}
	slices.SortFunc(list, func(a, b SessionInfo) int {
		return cmp.Or(cmp.Compare(b.LastUsed, a.LastUsed), cmp.Compare(a.ID, b.ID))
	})
	return list
}

func (s *Store) ListDeviceTokens(id Identity) []DeviceTokenInfo {
	s.mu.Lock()
	defer s.mu.Unlock()
	var list []DeviceTokenInfo
	for _, r := range s.file.Devices {
		if r.Identity == id {
			list = append(list, r.info())
		}
	}
	slices.SortFunc(list, func(a, b DeviceTokenInfo) int {
		return cmp.Or(cmp.Compare(a.Created, b.Created), cmp.Compare(a.ID, b.ID))
	})
	return list
}

func revoke[T any](s *Store, records *[]T, remove func(T) bool) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := len(*records)
	*records = slices.DeleteFunc(*records, remove)
	removed := n - len(*records)
	return removed > 0, s.revoked(removed)
}

func (s *Store) RevokeSession(owner Identity, id string) (bool, error) {
	return revoke(s, &s.file.Sessions, func(r sessionRecord) bool { return r.Identity == owner && r.ID == id })
}

func (s *Store) RevokeDeviceToken(owner Identity, id string) (bool, error) {
	return revoke(s, &s.file.Devices, func(r deviceRecord) bool { return r.Identity == owner && r.ID == id })
}

func (s *Store) PurgeExpired() (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := s.dropExpired(s.clock.Now())
	return n, s.revoked(n)
}

func (s *Store) SignOut(token secret.Secret) (bool, error) {
	n, err := s.endSessions([]secret.Secret{token})
	return n > 0, err
}

func (s *Store) SignOutRequest(headers []string) (int, error) {
	return s.endSessions(s.cookies.sessions(headers))
}

func (s *Store) endSessions(tokens []secret.Secret) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	count := 0
	for _, token := range tokens {
		if i := s.findSession(token); i >= 0 {
			s.file.Sessions = slices.Delete(s.file.Sessions, i, i+1)
			count++
		}
	}
	return count, s.revoked(count)
}
