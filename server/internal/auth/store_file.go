package auth

import (
	"encoding/hex"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"syscall"
)

type digest [32]byte

func (h digest) MarshalText() ([]byte, error) { return []byte(hex.EncodeToString(h[:])), nil }
func (h *digest) UnmarshalText(text []byte) error {
	if len(text) == 64 && !strings.ContainsAny(string(text), "ABCDEF") {
		if _, err := hex.Decode(h[:], text); err == nil {
			return nil
		}
	}
	return errors.New("a hash is not 64 lowercase hex digits")
}

type sessionRecord struct {
	ID           string   `json:"id"`
	Hash         digest   `json:"token_sha256"`
	Identity     Identity `json:"identity"`
	Created      uint64   `json:"created"`
	LastUsed     uint64   `json:"last_used"`
	CookieIssued uint64   `json:"cookie_issued"`
	UserAgent    string   `json:"user_agent"`
}

func (r *sessionRecord) UnmarshalJSON(data []byte) error {
	type record sessionRecord
	return parseObject(
		data,
		(*record)(r),
		"id",
		"token_sha256",
		"identity",
		"created",
		"last_used",
		"cookie_issued",
		"user_agent",
	)
}

func (r sessionRecord) expired(now uint64) bool { return now >= plus(r.LastUsed, sessionLifetime) }

type deviceRecord struct {
	ID       string   `json:"id"`
	Hash     digest   `json:"token_sha256"`
	Identity Identity `json:"identity"`
	Name     string   `json:"name"`
	Created  uint64   `json:"created"`
	LastUsed *uint64  `json:"last_used"`
}

func (r *deviceRecord) UnmarshalJSON(data []byte) error {
	type record deviceRecord
	return parseObject(data, (*record)(r), "id", "token_sha256", "identity", "name", "created")
}

type storeFile struct {
	Version  uint32          `json:"version"`
	Sessions []sessionRecord `json:"sessions"`
	Devices  []deviceRecord  `json:"device_tokens"`
}

type LoadReport struct {
	File                   LoadedFile
	Sessions, DeviceTokens int
	Reason, KeptAs         string
	PermissionsCorrected   bool
	Revoked, Expired       int
}

type Store struct {
	write                       func(string, []byte) error
	mu                          sync.Mutex
	path                        string
	clock                       Clock
	cookies                     Cookies
	allow                       AllowList
	file                        storeFile
	report                      LoadReport
	writer                      sync.Mutex
	generation, persisted, owed uint64
	lastAttempt                 uint64
	writes                      int
}

func (s *Store) LoadReport() LoadReport { return s.report }
func OpenStore(path string, allow AllowList, c Clock, cookies Cookies) (*Store, error) {
	if err := writeTemporary(path, nil); err != nil {
		return nil, accessError(path, err)
	}
	if err := syscall.Unlink(path + ".tmp"); err != nil {
		return nil, accessError(path, err)
	}
	now := c.Now()
	s := &Store{
		write:       writeAtomically,
		path:        path,
		clock:       c,
		cookies:     cookies,
		allow:       allow,
		lastAttempt: now,
		file:        storeFile{Version: 1},
	}
	if err := s.load(); err != nil {
		return nil, accessError(path, err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.report.Expired = s.dropExpired(now)
	s.report.Revoked = s.dropWhere(func(id Identity) bool { return !allow.Allows(id) })
	if err := s.revoked(s.report.Expired + s.report.Revoked); err != nil {
		return nil, err
	}
	return s, nil
}

func accessError(path string, err error) error {
	if errno, ok := errors.AsType[syscall.Errno](err); ok {
		msg := errno.Error()
		return fmt.Errorf(
			"cannot access %s: %s%s (os error %d)",
			path,
			strings.ToUpper(msg[:1]),
			msg[1:],
			errno,
		)
	}
	return fmt.Errorf("cannot access %s: %w", path, err)
}

func (s *Store) load() error {
	b, err := os.ReadFile(s.path)
	if errors.Is(err, os.ErrNotExist) {
		s.report.File = Missing
		return nil
	}
	if err != nil {
		return err
	}
	m, err := os.Stat(s.path)
	if err != nil {
		return err
	}
	if m.Mode().Perm()&077 != 0 {
		if err = os.Chmod(s.path, 0600); err != nil {
			return err
		}
		s.report.PermissionsCorrected = true
	}
	var file storeFile
	err = parseObject(b, &file, "version", "sessions", "device_tokens")
	if err == nil && file.Version != 1 {
		err = fmt.Errorf("unsupported version %d", file.Version)
	}
	if err != nil {
		s.report.File = Corrupt
		s.report.Reason = logSafe(err.Error())
		s.report.KeptAs = s.path + ".corrupt"
		return os.Rename(s.path, s.report.KeptAs)
	}
	s.file = file
	s.report.File = Loaded
	s.report.Sessions = len(file.Sessions)
	s.report.DeviceTokens = len(file.Devices)
	return nil
}

func (s *Store) dropExpired(now uint64) int {
	before := len(s.file.Sessions)
	s.file.Sessions = slices.DeleteFunc(
		s.file.Sessions,
		func(r sessionRecord) bool { return r.expired(now) },
	)
	n := before - len(s.file.Sessions)
	if n > 0 {
		s.generation++
	}
	return n
}

func (s *Store) dropWhere(remove func(Identity) bool) int {
	f := &s.file
	before := len(f.Sessions) + len(f.Devices)
	f.Sessions = slices.DeleteFunc(f.Sessions, func(r sessionRecord) bool { return remove(r.Identity) })
	f.Devices = slices.DeleteFunc(f.Devices, func(r deviceRecord) bool { return remove(r.Identity) })
	return before - len(f.Sessions) - len(f.Devices)
}

func (s *Store) revoked(count int) error {
	if count == 0 {
		return s.persist(s.owed, true)
	}
	s.generation++
	return s.save(true)
}

func (s *Store) Flush() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.save(true)
}

func (s *Store) save(immediate bool) error {
	return s.persist(s.generation, immediate)
}

func (s *Store) due(target uint64, immediate bool) bool {
	if target <= s.persisted {
		return false
	}
	now := s.clock.Now()
	return immediate || now < s.lastAttempt || now >= plus(s.lastAttempt, 30)
}

// The caller holds mu on entry and return. Only the writer takes both locks.
func (s *Store) persist(target uint64, immediate bool) error {
	if immediate {
		s.owed = max(s.owed, target)
	}
	if !s.due(target, immediate) {
		return nil
	}
	s.mu.Unlock()
	s.writer.Lock()
	defer s.writer.Unlock()
	s.mu.Lock()
	if !s.due(target, immediate) {
		return nil
	}
	s.lastAttempt = s.clock.Now()
	s.dropExpired(s.lastAttempt)
	snapshot := s.file
	snapshot.Sessions = slices.Clone(snapshot.Sessions)
	snapshot.Devices = slices.Clone(snapshot.Devices)
	generation := s.generation
	s.mu.Unlock()
	err := s.writeSnapshot(snapshot)
	s.mu.Lock()
	if err != nil {
		return accessError(s.path, err)
	}
	s.persisted = generation
	s.writes++
	return nil
}

func (s *Store) writeSnapshot(file storeFile) error {
	b, err := json.Marshal(file, jsontext.WithIndent("  "))
	if err != nil {
		return err
	}
	return s.write(s.path, append(b, '\n'))
}
