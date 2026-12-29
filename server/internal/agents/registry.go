package agents

import (
	"context"
	"log/slog"
	"math"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"calin/internal/proto"
)

type RegistryConfig struct {
	DryRun bool
	Mock   MockRunner
	Claude *ClaudeRunner
	Codex  *CodexRunner
}

func ConfigFromEnv() RegistryConfig {
	return RegistryConfig{
		DryRun: strings.TrimSpace(os.Getenv("CALIN_DRY_RUN")) == "1",
		Mock:   MockRunner{Delay: milliseconds("CALIN_MOCK_DELAY_MS"), LimitReset: milliseconds("CALIN_MOCK_LIMIT_RESET_MS")},
		Claude: &ClaudeRunner{Bin: os.Getenv("CALIN_CLAUDE_BIN"), AdvisorOffInServer: os.Getenv(noAdvisor) == "1", Output: new(outputFromEnv())},
		Codex:  &CodexRunner{Bin: os.Getenv("CALIN_CODEX_BIN")},
	}
}

func milliseconds(key string) *time.Duration {
	n, err := strconv.ParseUint(strings.TrimSpace(os.Getenv(key)), 10, 64)
	if err != nil {
		return nil
	}
	return new(time.Duration(min(n, uint64(math.MaxInt64/time.Millisecond))) * time.Millisecond)
}

type Registry struct {
	dry     bool
	mock    *MockRunner
	runners []Runner
	gate    chan struct{}
	at      time.Time
	catalog []proto.RunnerInfo
}

func NewRegistry(ctx context.Context, c RegistryConfig) *Registry {
	r := &Registry{dry: c.DryRun, mock: &c.Mock, gate: make(chan struct{}, 1)}
	if !c.DryRun {
		if c.Claude != nil && available(ctx, ClaudeID, c.Claude.Binary(), "2.1.332") {
			r.Register(c.Claude)
		}
		if c.Codex != nil && available(ctx, CodexID, c.Codex.Binary(), "0.172.0") {
			r.Register(c.Codex)
		}
	}
	r.Register(r.mock)
	return r
}

func version(id, banner string) string {
	fields := strings.Fields(banner)
	i := 0
	if id == CodexID {
		if !strings.HasPrefix(banner, "codex") {
			return ""
		}
		i = 1
	}
	if len(fields) <= i || fields[i][0] < '0' || fields[i][0] > '9' {
		return ""
	}
	return fields[i]
}

func available(ctx context.Context, id, bin, tested string) bool {
	ok, out := statusOf(ctx, bin, "--version")
	v := version(id, out)
	if ok == nil || !*ok || v == "" {
		slog.Info("not available", "cli", id)
		return false
	}
	if v != tested {
		slog.Warn("not the version the runner was tested with", "version", v, "tested", tested, "cli", id)
	}
	return true
}

func (r *Registry) Register(v Runner) {
	for i, runner := range r.runners {
		if runner.ID() == v.ID() {
			r.runners[i] = v
			return
		}
	}
	r.runners = append(r.runners, v)
}

func (r *Registry) DryRun() bool { return r.dry }

func (r *Registry) IDs() []string {
	ids := make([]string, len(r.runners))
	for i, runner := range r.runners {
		ids[i] = runner.ID()
	}
	return ids
}

func (r *Registry) AdvisorProblem() *string {
	if !r.dry {
		for _, runner := range r.runners {
			if issue := runner.AdvisorProblem(); issue != nil {
				return issue
			}
		}
	}
	return nil
}

func (r *Registry) Resolve(id *string) Runner {
	if r.dry {
		return r.mock
	}
	for _, runner := range r.runners {
		if id == nil || runner.ID() == *id {
			return runner
		}
	}
	return nil
}

func (r *Registry) LimitRunners() []Runner {
	if r.dry {
		return []Runner{r.mock}
	}
	return slices.DeleteFunc(slices.Clone(r.runners), func(v Runner) bool { return v == r.mock })
}

func (r *Registry) Catalog(ctx context.Context) []proto.RunnerInfo {
	select {
	case r.gate <- struct{}{}:
		defer func() { <-r.gate }()
	case <-ctx.Done():
		return nil
	}
	if ctx.Err() != nil {
		return nil
	}
	if r.at.IsZero() || time.Since(r.at) >= time.Minute {
		runners := r.runners
		if r.dry {
			runners = []Runner{r.mock}
		}
		found := make([]Discovery, len(runners))
		var probes sync.WaitGroup
		for i, v := range runners {
			probes.Go(func() { found[i] = v.Discover(ctx) })
		}
		probes.Wait()
		list := make([]proto.RunnerInfo, len(runners))
		for i, v := range runners {
			info := proto.RunnerInfo{ID: v.ID(), Default: i == 0}
			for _, prev := range r.catalog {
				if prev.ID == info.ID {
					info.SignedIn, info.Models, info.CheckedAt = prev.SignedIn, prev.Models, prev.CheckedAt
					break
				}
			}
			if f := found[i]; f.SignedIn != nil {
				info.SignedIn = f.SignedIn
			}
			if f := found[i]; f.Err == nil {
				info.Models = f.Models
				info.CheckedAt = new(time.Now().UnixMilli())
			} else {
				info.Problem = new(clip(f.Err.Error(), 200))
			}
			list[i] = info
		}
		if ctx.Err() != nil {
			return nil
		}
		r.at = time.Now()
		r.catalog = list
	}
	out := slices.Clone(r.catalog)
	for i, v := range out {
		out[i].Models = slices.Clone(v.Models)
		for j, m := range out[i].Models {
			out[i].Models[j].OutputPrice = clonePtr(m.OutputPrice)
		}
		out[i].SignedIn = clonePtr(v.SignedIn)
		out[i].Problem = clonePtr(v.Problem)
		out[i].CheckedAt = clonePtr(v.CheckedAt)
	}
	return out
}

func clonePtr[T any](p *T) *T {
	if p == nil {
		return nil
	}
	return new(*p)
}
