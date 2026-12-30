package push

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"calin/internal/auth"
	"calin/internal/proto"
	"calin/internal/secret"
	"calin/internal/text"
)

type LoadReport struct {
	File                          auth.LoadedFile
	PermissionsCorrected          bool
	InvalidDropped, Subscriptions int
	Reason, KeptAs                string
}
type storeFile struct {
	Version    uint32               `json:"version"`
	Identities map[string]*identity `json:"identities"`
}
type identity struct {
	Preferences proto.PushPreferences `json:"preferences"`
	Subs        []subscription        `json:"subscriptions"`
}
type subscription struct {
	ID         string `json:"id"`
	Endpoint   string `json:"endpoint"`
	P256dh     string `json:"p256dh"`
	Auth       string `json:"auth"`
	Label      string `json:"label"`
	CreatedAt  int64  `json:"created_at"`
	LastSentAt *int64 `json:"last_sent_at"`
}

func (subscription) Format(f fmt.State, _ rune) { fmt.Fprint(f, "Subscription(REDACTED)") }

var storeOptions = json.JoinOptions(jsontext.AllowDuplicateNames(true), jsontext.AllowInvalidUTF8(true),
	json.WithUnmarshalers(json.JoinUnmarshalers(
		json.UnmarshalFunc(func(raw []byte, s *string) error { return json.Unmarshal(raw, s) }),
		json.UnmarshalFunc(readPreferences),
	)))

func readPreferences(data []byte, p *proto.PushPreferences) error {
	if data[0] != '[' {
		var err error
		*p, err = proto.Unmarshal[proto.PushPreferences](data)
		return err
	}
	// The fourth was a kind that is no longer sent.
	var fields [4]*bool
	if err := json.Unmarshal(data, &fields); err != nil || slices.Contains(fields[:], nil) {
		return errors.New("invalid preferences")
	}
	*p = proto.PushPreferences{Waiting: *fields[0], Review: *fields[1], Failed: *fields[2]}
	return nil
}

func (i *identity) UnmarshalJSON(data []byte) error {
	i.Preferences = proto.DefaultPushPreferences()
	i.Subs = []subscription{}
	if err := auth.ReadObject(data, i, storeOptions); err != nil {
		return err
	}
	if i.Subs == nil {
		return errors.New("invalid subscriptions")
	}
	return nil
}

func (v *subscription) UnmarshalJSON(data []byte) error {
	return auth.ReadObject(data, v, storeOptions, "id", "endpoint", "p256dh", "auth", "label", "created_at")
}

func storeError(path string, err error) error {
	return fmt.Errorf("cannot access %s: %s", path, text.OSError(err))
}

func Open(path string, c Clock) (*SubscriptionStore, error) {
	if err := secret.WriteTemporary(path, nil); err != nil {
		return nil, storeError(path, err)
	}
	if err := os.Remove(path + ".tmp"); err != nil {
		return nil, storeError(path, err)
	}
	s := &SubscriptionStore{write: secret.WriteAtomically, path: path, clock: c, lastAttempt: c.NowMillis(), identities: make(map[string]*identity)}
	if err := s.load(); err != nil {
		return nil, storeError(path, err)
	}
	if err := s.Flush(); err != nil {
		return nil, err
	}
	return s, nil
}

func parseStore(b []byte) (storeFile, error) {
	var f storeFile
	if !bytes.HasPrefix(bytes.TrimSpace(b), []byte("{")) {
		return f, errors.New("not a JSON object")
	}
	if err := auth.ReadObject(b, &f, storeOptions, "version", "identities"); err != nil {
		if strings.HasPrefix(err.Error(), "missing field `version`") {
			return f, err
		}
		return f, errors.New("invalid JSON")
	}
	if f.Version != 1 {
		return f, fmt.Errorf("unsupported version %d", f.Version)
	}
	for _, i := range f.Identities {
		if i == nil {
			return f, errors.New("invalid identity")
		}
	}
	return f, nil
}

func (s *SubscriptionStore) load() error {
	r := &s.report
	b, err := os.ReadFile(s.path)
	if errors.Is(err, os.ErrNotExist) {
		r.File = auth.Missing
		return nil
	}
	if err != nil {
		return err
	}
	r.PermissionsCorrected, err = secret.Tighten(s.path)
	if err != nil {
		return err
	}
	f, err := parseStore(b)
	if err != nil {
		r.File = auth.Corrupt
		r.KeptAs = s.path + ".corrupt"
		r.Reason = err.Error()
		return os.Rename(s.path, r.KeptAs)
	}
	r.File = auth.Loaded
	s.identities = f.Identities
	for _, i := range s.identities {
		n := len(i.Subs)
		r.Subscriptions += n
		i.Subs = slices.DeleteFunc(i.Subs, func(v subscription) bool { _, valid := v.target(); return !valid })
		r.InvalidDropped += n - len(i.Subs)
	}
	if r.InvalidDropped != 0 {
		s.generation++
	}
	return nil
}
