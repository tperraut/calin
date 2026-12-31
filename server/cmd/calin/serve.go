package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/netip"
	"os"
	"strconv"
	"strings"

	"calin/internal/agents"
	"calin/internal/auth"
	"calin/internal/core"
	"calin/internal/server"
	"calin/internal/text"
	"calin/internal/update"
)

const (
	defaultBind    = "127.0.0.1:4680"
	envUnsafeHTTP  = "CALIN_UNSAFE_DEV_ALLOW_HTTP_LOOPBACK"
	envPushContact = "CALIN_PUSH_CONTACT"
)

// config is what run serves with, read and checked before anything is opened.
type config struct {
	addr netip.AddrPort
	home core.Home
	// mode is what server.New reads again from the environment, with devHTTP as its Dev.
	mode    auth.Mode
	devHTTP bool
	agents  agents.RegistryConfig

	handoff     *handoff
	claudeDir   string
	checkOutput bool
	ghBin       string // empty: gh
	shortResume bool   // a dry run whose mock limit resets in milliseconds waits a second after it
	gcloudBin   string // empty: gcloud
	// containerBin is the container engine to use; empty: podman and docker, and none in dry run.
	containerBin string
	updateURL    string // empty: GitHub
	updates      *update.Updater
}

type handoff struct {
	observeOnly bool
	atOnce      bool // after no idle time and from one token on
}

func serve(ctx context.Context, inv invocation, stdout io.Writer) error {
	cfg, err := readSettings(inv)
	if err != nil {
		return err
	}
	announceMode(cfg)
	ctx, stop := untilStopped(ctx)
	defer stop()
	serving, restart := context.WithCancel(ctx)
	defer restart()
	cfg.updates = update.New(update.Config{
		Version: version, Arrival: inv.arrival, DryRun: cfg.agents.DryRun, DevURL: cfg.updateURL, Restart: restart,
	})
	err = run(serving, cfg, stdout)
	if !cfg.updates.Installed() || ctx.Err() != nil {
		return err
	}
	if err != nil {
		slog.Error("the server did not stop cleanly; the new version starts all the same", "error", err)
	}
	stop()
	return cfg.updates.Relaunch()
}

func readSettings(inv invocation) (config, error) {
	bind, ok := inv.lookup("bind")
	if !ok {
		bind = defaultBind
	}
	addr, err := parseBind(bind)
	if err != nil {
		return config{}, err
	}
	// Before anything is opened: a server that was meant to ask for sign-in must not come up
	// without it.
	mode, dev, err := readMode(os.LookupEnv)
	if err != nil {
		return config{}, err
	}
	var explicit *string
	if value, ok := inv.lookup("home"); ok {
		explicit = &value
	}
	home, err := core.ResolveHome(explicit)
	if err != nil {
		return config{}, err
	}
	if err := checkPushContact(mode); err != nil {
		return config{}, err
	}
	updateURL := os.Getenv(update.EnvDevURL)
	if updateURL != "" {
		if updateURL, err = update.ParseDevURL(updateURL); err != nil {
			return config{}, err
		}
	}
	registry := agents.ConfigFromEnv()
	return config{
		addr: addr, home: home, mode: mode, devHTTP: dev, agents: registry,
		handoff:      idleHandoff(os.Getenv("CALIN_IDLE_HANDOFF"), registry.DryRun),
		claudeDir:    agents.ClaudeConfigDir(),
		checkOutput:  os.Getenv("CALIN_CHECK_OUTPUT") == "1",
		ghBin:        os.Getenv("CALIN_GH_BIN"),
		shortResume:  os.Getenv("CALIN_MOCK_LIMIT_RESET_MS") != "",
		gcloudBin:    os.Getenv("CALIN_GCLOUD_BIN"),
		containerBin: os.Getenv("CALIN_CONTAINER_BIN"),
		updateURL:    updateURL,
	}, nil
}

func idleHandoff(value string, dryRun bool) *handoff {
	switch {
	case value == "observe":
		return &handoff{observeOnly: true}
	case value == "fresh":
		return &handoff{}
	case value == "mock" && dryRun:
		return &handoff{atOnce: true}
	}
	return nil
}

// parseBind reads --bind and refuses anything a remote machine could reach.
func parseBind(bind string) (netip.AddrPort, error) {
	var addr netip.AddrPort
	if port, ok := strings.CutPrefix(bind, "localhost:"); ok {
		n, err := text.Uint16(port)
		if err != nil {
			return addr, caused{"invalid port in --bind " + bind, err}
		}
		addr = netip.AddrPortFrom(netip.AddrFrom4([4]byte{127, 0, 0, 1}), n)
	} else {
		var err error
		if addr, err = socketAddr(bind); err != nil {
			return addr, caused{"invalid --bind " + bind + ": expected <addr:port>, for example " + defaultBind, err}
		}
	}
	if ip := addr.Addr(); ip.Is4In6() || !ip.WithZone("").IsLoopback() {
		//lint:ignore ST1005 several sentences, printed as they are.
		return addr, fmt.Errorf("refusing to listen on %s: Calin only binds loopback addresses (for example "+
			"%s), with or without sign-in. To reach it from another machine, put a "+
			"reverse proxy in front of it and set CALIN_PUBLIC_URL, name its tailnet address in "+
			"CALIN_PRIVATE_URLS, or forward the port over SSH.", addr, defaultBind)
	}
	return addr, nil
}

// socketAddr takes the zone of an IPv6 address as a number only.
func socketAddr(bind string) (netip.AddrPort, error) {
	addr, err := netip.ParseAddrPort(bind)
	if zone := addr.Addr().Zone(); err == nil && zone != "" {
		_, err = strconv.ParseUint(zone, 10, 32)
	}
	if err != nil {
		return netip.AddrPort{}, errors.New("invalid socket address syntax")
	}
	return addr, nil
}

// readMode reads the mode with the development switch applied. Every problem is in the error,
// one per line.
func readMode(lookup func(string) (string, bool)) (auth.Mode, bool, error) {
	var problems []string
	dev := false
	// Anything but 1 is refused: a switch that turns a check off is not guessed at.
	switch value, _ := lookup(envUnsafeHTTP); value {
	case "":
	case "1":
		dev = true
	default:
		problems = append(problems, envUnsafeHTTP+" must be 1 or not set")
	}
	mode, err := auth.FromLookup(lookup, dev)
	if err != nil {
		if bad, ok := errors.AsType[*auth.ConfigError](err); ok {
			problems = append(problems, bad.Problems...)
		} else {
			problems = append(problems, err.Error())
		}
	}
	if len(problems) > 0 {
		return auth.Mode{}, false, fmt.Errorf("the mode is not configured correctly, so the server did not start:\n  - %s",
			strings.Join(problems, "\n  - "))
	}
	return mode, dev, nil
}

func checkPushContact(mode auth.Mode) error {
	contact := os.Getenv(envPushContact)
	if mode.Public == nil || contact == "" {
		return nil
	}
	if _, err := server.VAPIDSubject(mode.Public.Origin, &contact); err != nil {
		return fmt.Errorf("%s: %w", envPushContact, err)
	}
	return nil
}

func announceMode(cfg config) {
	if cfg.updateURL != "" {
		slog.Warn(update.EnvDevURL+" is set: new versions of Calin come from there. This is for development only.", "url", cfg.updateURL)
	}
	switch {
	case cfg.mode.Public != nil:
		if cfg.devHTTP {
			slog.Warn(envUnsafeHTTP + " is set: plain http is accepted for loopback URLs. This is for development only.")
		}
		slog.Info("public mode: sign-in is required", "public_url", cfg.mode.Public.Origin)
	case cfg.mode.Private != nil:
		var listen []string
		for _, addr := range cfg.mode.Private.ListenAddrs() {
			listen = append(listen, addr.String())
		}
		slog.Info("private network mode: paired browsers only through the private origins", "listen", strings.Join(listen, ", "))
	}
}
