package settings

import (
	"context"
	"log/slog"
	"os"
	"slices"
	"strings"
	"sync"

	"calin/internal/core"
	"calin/internal/proto"
)

const (
	DefaultMaxParallel          = 4
	DefaultGithubRefreshMinutes = 5
	DefaultUpdateCheckMinutes   = 15
	maxUpdateCheckMinutes       = 24 * 60
)

type Store struct {
	mu      sync.Mutex
	home    core.Home
	current proto.Settings
}

func Load(h core.Home) *Store {
	s := &Store{home: h}
	raw, err := os.ReadFile(h.SettingsPath())
	if err == nil {
		s.current, err = proto.Unmarshal[proto.Settings](raw)
		if err != nil {
			slog.Warn("the settings are corrupt; using the defaults", "path", h.SettingsPath(), "error", err)
		}
	} else if !os.IsNotExist(err) {
		slog.Warn("cannot read the settings; using the defaults", "path", h.SettingsPath(), "error", err)
	}
	return s
}

func clone(s proto.Settings) proto.Settings {
	data, err := proto.Marshal(&s)
	if err != nil {
		panic(err)
	}
	v, err := proto.Unmarshal[proto.Settings](data)
	if err != nil {
		panic(err)
	}
	return v
}
func (s *Store) Get() proto.Settings {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.effective(clone(s.current))
}
func (s *Store) Replace(ctx context.Context, wanted proto.Settings) (proto.Settings, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.save(ctx, clone(wanted))
}
func (s *Store) Modify(ctx context.Context, change func(*proto.Settings)) (proto.Settings, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v := clone(s.current)
	change(&v)
	return s.save(ctx, v)
}
func (s *Store) save(ctx context.Context, v proto.Settings) (proto.Settings, error) {
	if err := validate(ctx, &v); err != nil {
		return proto.Settings{}, err
	}
	if err := core.WriteJSON(s.home.SettingsPath(), v); err != nil {
		return proto.Settings{}, err
	}
	s.current = clone(v)
	return s.effective(v), nil
}
func or[T any](p *T, def T) T {
	if p == nil {
		return def
	}
	return *p
}
func MaxChildren(s proto.Settings) int { return int(min(max(or(s.MaxChildren, 4), 1), 16)) }
func MaxDepth(s proto.Settings) int    { return int(min(max(or(s.MaxDepth, 3), 1), 8)) }
func DefaultPermissionMode(s proto.Settings) proto.PermissionMode {
	return or(s.DefaultPermissionMode, proto.PermissionModeAutonomous)
}
func threshold(s proto.Settings) uint32 {
	return min(max(or(s.CompactionThresholdPercent, 25), 1), 100)
}
func (s *Store) effective(v proto.Settings) proto.Settings {
	if v.CloneRoot == nil {
		v.CloneRoot = new(s.home.DefaultCloneRoot())
	}
	v.MaxParallel = new(min(max(or(v.MaxParallel, DefaultMaxParallel), 1), 64))
	v.GithubRefreshMinutes = new(min(or(v.GithubRefreshMinutes, DefaultGithubRefreshMinutes), 120))
	v.UpdateCheckMinutes = new(min(or(v.UpdateCheckMinutes, DefaultUpdateCheckMinutes), maxUpdateCheckMinutes))
	v.DefaultPermissionMode = new(DefaultPermissionMode(v))
	v.Roles = new(Roles(v))
	v.LeadRole = new(LeadRole(v))
	v.MaxChildren = new(uint32(MaxChildren(v)))
	v.MaxDepth = new(uint32(MaxDepth(v)))
	v.CompactionThresholdPercent = new(threshold(v))
	return v
}
func (s *Store) CompactionThreshold() uint32 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return threshold(s.current)
}
func (s *Store) TaskPreferences(overrides *proto.TaskPreferences) proto.TaskPreferences {
	s.mu.Lock()
	defer s.mu.Unlock()
	prefs := or(overrides, proto.TaskPreferences{})
	d := or(s.current.TaskPreferences, proto.TaskPreferences{})
	if prefs.IdleHandoff == nil && d.IdleHandoff != nil {
		prefs.IdleHandoff = new(*d.IdleHandoff)
	}
	if prefs.CheckOutput == nil && d.CheckOutput != nil {
		prefs.CheckOutput = new(*d.CheckOutput)
	}
	return prefs
}

func WithDefaults(list []proto.RunnerInfo, s proto.Settings) {
	if s.DefaultRunner != nil {
		index := slices.IndexFunc(list, func(r proto.RunnerInfo) bool { return r.ID == *s.DefaultRunner })
		if index >= 0 {
			first := list[index]
			copy(list[1:], list[:index])
			list[0] = first
			for i := range list {
				list[i].Default = list[i].ID == *s.DefaultRunner
			}
		}
	}
	for _, r := range list {
		model, ok := s.DefaultModels[r.ID]
		if ok && slices.ContainsFunc(r.Models, func(m proto.ModelInfo) bool { return m.ID == model }) {
			for i := range r.Models {
				r.Models[i].Default = r.Models[i].ID == model
			}
		}
	}
}
func Filled(p *string) *string {
	if p != nil {
		if s := strings.TrimSpace(*p); s != "" {
			return &s
		}
	}
	return nil
}
