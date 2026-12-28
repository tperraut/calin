package main

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"sync"
	"time"

	"calin/internal/agents"
	"calin/internal/core/manager"
	"calin/internal/core/store"
	"calin/internal/install"
	"calin/internal/proto"
	"calin/internal/server"
)

// run serves with the settings until ctx is done, then closes all it opened.
func run(ctx context.Context, cfg config, stdout io.Writer) error {
	// A signal during the start lets it finish: the recovery of the sessions is never cut short.
	whole := context.WithoutCancel(ctx)
	registry := agents.NewRegistry(whole, cfg.agents)
	announceRunners(registry)
	data, err := store.Open(cfg.home)
	if err != nil {
		return caused{"cannot open the data directory " + cfg.home.Root(), err}
	}
	err = serveData(ctx, cfg, registry, data, stdout)
	if closed := data.Close(); closed != nil {
		if err == nil {
			return caused{"cannot close the data directory", closed}
		}
		slog.Error("cannot close the data directory", "error", closed)
	}
	if err == nil {
		slog.Info("server stopped")
	}
	return err
}

func serveData(ctx context.Context, cfg config, registry *agents.Registry, data *store.Store, stdout io.Writer) error {
	sessions, err := manager.Start(context.WithoutCancel(ctx), data, registry, managerConfig(cfg))
	if err != nil {
		return caused{"cannot recover the sessions of the previous run", err}
	}
	defer sessions.Shutdown()
	app, err := server.New(server.Config{
		Home: cfg.home.Root(), Dev: cfg.devHTTP, GcloudBin: cfg.gcloudBin,
		Version: version, Manager: sessions, Health: health(sessions),
	})
	if err != nil {
		return err
	}
	listening, err := server.Bind(cfg.addr, app)
	if err != nil {
		if closed := app.Close(); closed != nil {
			slog.Error("cannot save the sign-in data", "error", closed)
		}
		return caused{"cannot listen on " + cfg.addr.String(), err}
	}
	if !server.HasWebApp() {
		slog.Warn("this binary has no web app in it; `make go-build` produces one that does")
	}

	background, stop := context.WithCancel(ctx)
	var pending sync.WaitGroup
	defer pending.Wait()
	defer stop()
	pending.Go(func() { app.WarmUp(background) })
	if wantsPrices(registry.DryRun(), registry.IDs()) {
		pending.Go(func() { refreshPrices(background, data, install.SystemProbes{}.GetLimited) })
	}
	pending.Go(func() {
		<-background.Done()
		if ctx.Err() != nil {
			slog.Info("shutting down")
		}
	})

	announceServing(cfg, listening, registry.DryRun(), stdout)
	return listening.Run(ctx)
}

func announceRunners(registry *agents.Registry) {
	runners := registry.IDs()
	if registry.DryRun() || len(runners) == 0 {
		slog.Info("dry run: every agent runs on the mock runner")
		return
	}
	slog.Info("runners available", "runners", strings.Join(runners, ", "), "default", runners[0])
}

func announceServing(cfg config, listening *server.Server, dryRun bool, stdout io.Writer) {
	addr := listening.LocalAddr()
	_, _ = fmt.Fprintf(stdout, "Calin is serving on http://%s\n", addr)
	if cfg.mode.Private != nil {
		for _, origin := range cfg.mode.Private.Origins {
			_, _ = fmt.Fprintf(stdout, "and to paired browsers on %s\n", origin.Origin)
		}
	}
	slog.Info("server started", "addr", addr, "home", cfg.home.Root(), "dry_run", dryRun)
}

func managerConfig(cfg config) manager.Config {
	c := manager.DefaultConfig()
	c.ClaudeDir, c.CheckOutput, c.HomePullDefaultOff = cfg.claudeDir, cfg.checkOutput, cfg.homePullOff
	if cfg.ghBin != "" {
		c.GHBin = cfg.ghBin
	}
	if cfg.shortResume {
		c.AutoResume.Margin, c.AutoResume.MinDelay = time.Second, time.Second
	}
	if cfg.handoff != nil {
		policy := manager.DefaultIdleHandoff()
		policy.ObserveOnly = cfg.handoff.observeOnly
		if cfg.handoff.atOnce {
			policy.MinIdle, policy.MinTokens = 0, 1
		}
		c.IdleHandoff = &policy
	}
	return c
}

func health(sessions *manager.Manager) func(context.Context) proto.Health {
	return func(ctx context.Context) proto.Health {
		registry := sessions.Registry()
		h := proto.Health{
			Name: "calin", Version: version, DryRun: registry.DryRun(), Runners: registry.IDs(),
			AdvisorProblem: registry.AdvisorProblem(),
		}
		if problem := sessions.GitHubProblem(ctx); problem != "" {
			h.GithubProblem = &problem
		}
		return h
	}
}
