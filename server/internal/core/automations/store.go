package automations

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"reflect"
	"slices"
	"sync"

	"calin/internal/core"
	"calin/internal/proto"
)

type file struct {
	Version     uint32   `json:"version"`
	Automations []Stored `json:"automations"`
}
type Stored struct {
	ID              string                  `json:"id"`
	Name            string                  `json:"name"`
	Enabled         bool                    `json:"enabled"`
	Trigger         proto.AutomationTrigger `json:"trigger"`
	Session         proto.AutomationSession `json:"session"`
	AutoArchive     bool                    `json:"auto_archive"`
	Once            bool                    `json:"once"`
	CreatedAt       int64                   `json:"created_at"`
	EnabledAt       *int64                  `json:"enabled_at"`
	DisabledReason  *string                 `json:"disabled_reason"`
	LastPollAt      *int64                  `json:"last_poll_at"`
	LastPollProblem *string                 `json:"last_poll_problem"`
	Seen            []uint32                `json:"seen"`
	NeedsBaseline   bool                    `json:"needs_baseline"`
	Runs            []StoredRun             `json:"runs"`
}
type StoredRun struct {
	ID        string                  `json:"id"`
	At        int64                   `json:"at"`
	Cause     string                  `json:"cause"`
	Outcome   proto.AutomationOutcome `json:"outcome"`
	SessionID *string                 `json:"session_id"`
	Detail    *string                 `json:"detail"`
	Archived  bool                    `json:"archived"`
}
type Store struct {
	path  string
	mu    sync.Mutex
	state []Stored
}

func Load(home core.Home) *Store {
	s := &Store{path: home.AutomationsPath()}
	data, err := os.ReadFile(s.path)
	if err != nil {
		if !os.IsNotExist(err) {
			slog.Warn("cannot read the automations; starting with none", "path", s.path, "error", err)
		}
		return s
	}
	var f file
	if err = checkObject(data, []string{"version", "automations"}); err == nil {
		err = json.Unmarshal(data, &f)
	}
	if err != nil {
		aside := s.path + ".corrupt"
		if os.WriteFile(aside, data, 0666) != nil {
			aside = "nowhere"
		}
		slog.Warn("the automations file is corrupt; starting with none", "path", s.path, "error", err, "kept", aside)
		return s
	}
	s.state = f.Automations
	return s
}
func checkObject(data []byte, required []string, defaults ...string) error {
	var fields map[string]jsontext.Value
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	for _, key := range required {
		if fields[key] == nil {
			return fmt.Errorf("missing field `%s`", key)
		}
	}
	for _, key := range append(required, defaults...) {
		if fields[key].Kind() == 'n' {
			return fmt.Errorf("unexpected null in `%s`", key)
		}
	}
	return nil
}

func (s *Stored) UnmarshalJSON(data []byte) error {
	if err := checkObject(data, []string{"id", "name", "enabled", "trigger", "session", "created_at"}, "auto_archive", "once", "seen", "needs_baseline", "runs"); err != nil {
		return err
	}
	type raw Stored
	var obj struct {
		raw
		Trigger jsontext.Value `json:"trigger"`
		Seen    []*uint32      `json:"seen"`
	}
	if err := json.Unmarshal(data, &obj); err != nil {
		return err
	}
	*s = Stored(obj.raw)
	for _, n := range obj.Seen {
		if n == nil {
			return errors.New("null trigger number")
		}
		s.Seen = append(s.Seen, *n)
	}
	s.normalize()
	trigger, err := proto.Unmarshal[proto.AutomationTrigger](obj.Trigger)
	s.Trigger = trigger
	return err
}
func (r *StoredRun) UnmarshalJSON(data []byte) error {
	if err := checkObject(data, []string{"id", "at", "cause", "outcome"}, "archived"); err != nil {
		return err
	}
	type raw StoredRun
	return json.Unmarshal(data, (*raw)(r))
}
func (s *Stored) normalize() {
	slices.Sort(s.Seen)
	s.Seen = slices.Compact(s.Seen)
	if s.Session.Repos == nil {
		s.Session.Repos = []proto.AttachRepoRequest{}
	}
	if len(s.Runs) == 0 {
		s.Runs = nil
	}
}
func copyPtr[T any](p *T) *T {
	if p == nil {
		return nil
	}
	return new(*p)
}
func (s Stored) clone() Stored {
	switch t := s.Trigger.(type) {
	case *proto.TriggerSchedule:
		s.Trigger = new(*t)
	case *proto.TriggerIssue:
		s.Trigger = &proto.TriggerIssue{RepoID: t.RepoID, Label: copyPtr(t.Label)}
	case *proto.TriggerPullRequest:
		s.Trigger = new(*t)
	}
	a := &s.Session
	a.Workflow, a.Runner, a.Model, a.Effort = copyPtr(a.Workflow), copyPtr(a.Runner), copyPtr(a.Model), copyPtr(a.Effort)
	a.Repos = slices.Clone(a.Repos)
	for i, r := range a.Repos {
		a.Repos[i].Mode = copyPtr(r.Mode)
	}
	s.EnabledAt, s.DisabledReason = copyPtr(s.EnabledAt), copyPtr(s.DisabledReason)
	s.LastPollAt, s.LastPollProblem = copyPtr(s.LastPollAt), copyPtr(s.LastPollProblem)
	s.Seen = slices.Clone(s.Seen)
	s.Runs = slices.Clone(s.Runs)
	for i, r := range s.Runs {
		s.Runs[i].SessionID, s.Runs[i].Detail = copyPtr(r.SessionID), copyPtr(r.Detail)
	}
	return s
}
func clone(list []Stored) []Stored {
	out := make([]Stored, len(list))
	for i, a := range list {
		out[i] = a.clone()
	}
	return out
}
func (s *Store) All() []Stored {
	s.mu.Lock()
	defer s.mu.Unlock()
	return clone(s.state)
}
func (s *Store) Get(id string) *Stored {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, a := range s.state {
		if a.ID == id {
			return new(a.clone())
		}
	}
	return nil
}
func (s *Store) Change(change func(*[]Stored) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := clone(s.state)
	if err := change(&next); err != nil {
		return err
	}
	for i := range next {
		next[i].normalize()
	}
	if len(next) == 0 && len(s.state) == 0 || reflect.DeepEqual(next, s.state) {
		return nil
	}
	if err := core.WriteJSON(s.path, file{1, next}); err != nil {
		return err
	}
	s.state = clone(next)
	return nil
}
