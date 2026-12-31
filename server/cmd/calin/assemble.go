package main

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"runtime"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	"calin/internal/agents"
	"calin/internal/containers"
	"calin/internal/core/manager"
	"calin/internal/core/store"
	"calin/internal/install"
	"calin/internal/server"
)

func run(ctx context.Context, cfg config, stdout io.Writer) error {
	uninterrupted := context.WithoutCancel(ctx)
	registry := agents.NewRegistry(uninterrupted, cfg.agents)
	announceRunners(registry)
	data, err := store.Open(cfg.home)
	if err != nil {
		return caused{"cannot open the data directory " + cfg.home.Root(), err}
	}
	defer runtime.KeepAlive(collectOften())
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

// collectOften keeps the server's memory small under load. Not before the index is caught up,
// which it would slow down by a quarter. What it returns counts as memory in use for the collector
// and takes none, since nothing writes to it: a small heap is then not collected all the time.
func collectOften() []byte {
	if os.Getenv("GOGC") != "" {
		return nil
	}
	debug.SetGCPercent(50)
	return make([]byte, 8<<20)
}

func serveData(ctx context.Context, cfg config, registry *agents.Registry, data *store.Store, stdout io.Writer) error {
	uninterrupted := context.WithoutCancel(ctx)
	// First what can fail: recovery writes to the sessions.
	app, err := server.New(server.Config{Home: cfg.home.Root(), Dev: cfg.devHTTP, GcloudBin: cfg.gcloudBin, Updates: cfg.updates})
	if err != nil {
		return err
	}
	sessions, err := manager.Start(uninterrupted, data, registry, managerConfig(cfg))
	if err != nil {
		abandon(app)
		return caused{"cannot recover the sessions of the previous run", err}
	}
	defer sessions.Shutdown()
	app.Manage(sessions)
	listening, err := server.Bind(cfg.addr, app)
	if err != nil {
		abandon(app)
		return caused{"cannot listen on " + cfg.addr.String(), err}
	}
	if !server.HasWebApp() {
		slog.Warn("this binary has no web app in it; `make build` produces one that does")
	}

	background, stop := context.WithCancel(ctx)
	var pending sync.WaitGroup
	defer pending.Wait()
	defer stop()
	pending.Go(func() { app.WarmUp(background) })
	pending.Go(func() { app.WatchUpdates(background) })
	if wantsPrices(registry.DryRun(), registry.IDs()) {
		pending.Go(func() { refreshPrices(background, data, install.SystemProbes{}.GetLimited) })
	}
	pending.Go(func() {
		<-background.Done()
		if ctx.Err() != nil {
			slog.Info("shutting down")
		}
	})

	if ctx.Err() == nil {
		announceServing(cfg, listening, registry.DryRun(), stdout)
	}
	return listening.Run(ctx)
}

func abandon(app *server.App) {
	if err := app.Close(); err != nil {
		slog.Error("cannot save the sign-in data", "error", err)
	}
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
	c.ClaudeDir, c.CheckOutput = cfg.claudeDir, cfg.checkOutput
	if cfg.ghBin != "" {
		c.GHBin = cfg.ghBin
	}
	switch {
	case cfg.containerBin != "":
		c.Containers = containers.New(cfg.containerBin)
	case !cfg.agents.DryRun:
		c.Containers = containers.New("podman", "docker")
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
