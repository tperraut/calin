package agents

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"calin/internal/proto"
)

func TestRegistryEnv(t *testing.T) {
	for key, value := range map[string]string{"CALIN_DRY_RUN": " 1 ", "CALIN_MOCK_DELAY_MS": "0", "CALIN_MOCK_LIMIT_RESET_MS": "2000", "CALIN_CLAUDE_BIN": "/fake/claude", "CALIN_CODEX_BIN": "/fake/codex", noAdvisor: "1", "HOME": t.TempDir()} {
		t.Setenv(key, value)
	}
	cfg := ConfigFromEnv()
	if !cfg.DryRun || *cfg.Mock.Delay != 0 || *cfg.Mock.LimitReset != 2*time.Second || cfg.Claude.Binary() != "/fake/claude" || cfg.Codex.Binary() != "/fake/codex" || cfg.Claude.AdvisorProblem() == nil {
		t.Fatal(cfg)
	}
	t.Setenv("CALIN_DRY_RUN", "true")
	t.Setenv("CALIN_MOCK_DELAY_MS", "soon")
	t.Setenv("CALIN_MOCK_LIMIT_RESET_MS", "later")
	t.Setenv("CALIN_CLAUDE_BIN", "")
	t.Setenv("CALIN_CODEX_BIN", "")
	cfg = ConfigFromEnv()
	if cfg.DryRun || cfg.Mock.Delay != nil || cfg.Mock.LimitReset != nil || cfg.Claude.Binary() != "claude" || cfg.Codex.Binary() != "codex" {
		t.Fatal(cfg)
	}
}

func TestRegistryVersions(t *testing.T) {
	claude := &ClaudeRunner{Bin: script(t, `test "$*" = --version || exit 1;echo "2.1.332 (Claude Code)"`), AdvisorOffInServer: true}
	codex := &CodexRunner{Bin: script(t, `test "$*" = --version || exit 1;echo "codex-cli 0.172.0"`)}
	ctx := t.Context()
	dry := NewRegistry(ctx, RegistryConfig{DryRun: true, Claude: claude, Codex: codex})
	if !dry.DryRun() || dry.AdvisorProblem() != nil || dry.Resolve(new("x")).ID() != "mock" {
		t.Fatal(dry.IDs())
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(claude.Bin), "pids")); !os.IsNotExist(err) {
		t.Fatal("dry run probed")
	}
	live := NewRegistry(ctx, RegistryConfig{Claude: claude, Codex: codex})
	if !slices.Equal(live.IDs(), []string{"claude", "codex", "mock"}) || live.Resolve(nil) != claude || live.Resolve(new("codex")) != codex || live.AdvisorProblem() == nil {
		t.Fatal(live.IDs())
	}
	if _, err := claude.Start(ctx, StartParams{Cwd: "/nonexistent/calin"}); err == nil {
		t.Fatal("missing directory")
	}
	missing := filepath.Join(t.TempDir(), "missing")
	claude.Bin = missing
	codex.Bin = missing
	if _, err := codex.Start(ctx, StartParams{Cwd: t.TempDir()}); err == nil {
		t.Fatal("missing program")
	}
	reg := NewRegistry(ctx, RegistryConfig{Claude: claude, Codex: codex})
	if !slices.Equal(reg.IDs(), []string{"mock"}) || reg.Resolve(nil).ID() != "mock" || reg.Resolve(new("other")) != nil {
		t.Fatal(reg.IDs())
	}
	for _, tc := range []struct{ id, banner, want string }{
		{"claude", "2.1.333 (Claude Code)", "2.1.333"}, {"claude", "Claude 2", ""}, {"claude", "", ""},
		{"codex", "codex 0.172.1", "0.172.1"}, {"codex", "other 0.2", ""}, {"codex", "codex-cli gibberish", ""},
	} {
		if v := version(tc.id, tc.banner); v != tc.want {
			t.Fatal(tc, v)
		}
	}
}

type flaky struct {
	MockRunner
	calls int
}

func (*flaky) ID() string { return "other" }

func (r *flaky) Discover(context.Context) Discovery {
	r.calls++
	if r.calls > 1 {
		return Discovery{Err: errors.New(" down ")}
	}
	return Discovery{SignedIn: new(true), Models: []proto.ModelInfo{{ID: "m"}}}
}

func TestRegistryCatalog(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := t.Context()
		for _, dry := range []bool{false, true} {
			reg := NewRegistry(ctx, RegistryConfig{DryRun: dry})
			r := &flaky{}
			reg.Register(&flaky{})
			reg.Register(r)
			if !slices.Equal(reg.IDs(), []string{"mock", "other"}) {
				t.Fatal(reg.IDs())
			}
			list := reg.Catalog(ctx)
			if !list[0].Default || list[0].ID != "mock" || !list[0].Models[0].Default || list[0].Models[1].ID != "mock-2" || list[0].CheckedAt == nil {
				t.Fatal(list)
			}
			limits := reg.LimitRunners()
			if dry {
				if len(list) != 1 || r.calls != 0 || len(limits) != 1 || limits[0].ID() != "mock" || reg.Resolve(new("other")).ID() != "mock" {
					t.Fatal(list)
				}
				windows, err := limits[0].LimitsNow(ctx)
				if err != nil || windows[0].Used != .1 {
					t.Fatal(windows, err)
				}
				continue
			}
			if len(limits) != 1 || limits[0] != r || reg.Resolve(new("other")) != r || !reflect.DeepEqual(list, reg.Catalog(ctx)) || r.calls != 1 {
				t.Fatal(list)
			}
			list[1].Models[0].ID = "changed"
			time.Sleep(time.Minute)
			result := reg.Catalog(ctx)[1]
			if r.calls != 2 || result.Models[0].ID != "m" || !same(result.CheckedAt, list[1].CheckedAt) || !*result.SignedIn || *result.Problem != "down" || result.Default {
				t.Fatal(result)
			}
		}
	})
}

type blockingDiscovery struct {
	MockRunner
	started chan struct{}
	calls   int
}

func (r *blockingDiscovery) Discover(ctx context.Context) Discovery {
	r.calls++
	if r.calls == 1 {
		close(r.started)
		<-ctx.Done()
		return Discovery{Err: ctx.Err()}
	}
	return Discovery{Models: []proto.ModelInfo{{ID: "fresh"}}}
}

func TestRegistryCanceledCatalog(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		reg := NewRegistry(t.Context(), RegistryConfig{})
		r := &blockingDiscovery{started: make(chan struct{})}
		reg.Register(r)
		owner, cancelOwner := context.WithCancel(t.Context())
		defer cancelOwner()
		first := make(chan []proto.RunnerInfo, 1)
		go func() { first <- reg.Catalog(owner) }()
		<-r.started
		waiter, cancelWaiter := context.WithCancel(t.Context())
		second := make(chan []proto.RunnerInfo, 1)
		go func() { second <- reg.Catalog(waiter) }()
		synctest.Wait()
		cancelWaiter()
		select {
		case list := <-second:
			if list != nil {
				t.Error("canceled waiter", list)
			}
		case <-time.After(2 * time.Second):
			t.Error("canceled waiter blocked")
		}
		cancelOwner()
		if list := <-first; list != nil {
			t.Error("canceled owner", list)
		}
		list := reg.Catalog(t.Context())
		if r.calls != 2 || len(list[0].Models) != 1 || list[0].Models[0].ID != "fresh" {
			t.Fatal("canceled result cached", list)
		}
	})
}
