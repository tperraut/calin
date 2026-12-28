package push

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"slices"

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
func (i *identity) UnmarshalJSON(data []byte) error {
	type record identity
	i.Preferences = proto.DefaultPushPreferences()
	i.Subs = []subscription{}
	if err := json.Unmarshal(data, (*record)(i)); err != nil {
		return err
	}
	if i.Subs == nil {
		return errors.New("invalid subscriptions")
	}
	return nil
}

func (v *subscription) UnmarshalJSON(data []byte) error {
	type record subscription
	var fields map[string]jsontext.Value
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	for _, k := range []string{"id", "endpoint", "p256dh", "auth", "label", "created_at"} {
		if b := fields[k]; len(b) == 0 || b.Kind() == 'n' {
			return errors.New("invalid subscription")
		}
	}
	return json.Unmarshal(data, (*record)(v))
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
	s := &SubscriptionStore{path: path, clock: c, lastAttempt: c.NowMillis(), identities: make(map[string]*identity)}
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
	if json.Unmarshal(b, &f) != nil || f.Identities == nil {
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
	s.dirty = r.InvalidDropped != 0
	return nil
}
