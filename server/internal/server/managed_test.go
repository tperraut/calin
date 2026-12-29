package server

import (
	"context"
	"net/http/httptest"
	"testing"
	"time"

	"calin/internal/agents"
	"calin/internal/core"
	"calin/internal/core/manager"
	"calin/internal/core/store"
	"calin/internal/proto"
)

// managed is an app on a real session manager, called as a paired browser of this machine.
type managed struct {
	*App
	t       *testing.T
	home    string
	browser []string
}

type managedOptions struct {
	home     string
	live     bool
	registry agents.RegistryConfig
	runners  []agents.Runner
	config   func(*manager.Config)
	app      func(*Config)
}

// manage runs mock agents without delay, in dry run unless live. The GitHub CLI is one that does not
// exist, and no pull of the home repo runs on its own.
func manage(t *testing.T, with managedOptions) *managed {
	t.Helper()
	t.Parallel()
	return startManaged(t, with)
}

func startManaged(t *testing.T, with managedOptions) *managed {
	t.Helper()
	c := config(t, nil)
	if with.home != "" {
		c.Home = with.home
	}
	s, err := store.Open(core.NewHome(c.Home))
	check(t, err)
	t.Cleanup(func() { check(t, s.Close()) })
	with.registry.DryRun = !with.live
	if with.registry.Mock.Delay == nil {
		with.registry.Mock.Delay = new(time.Duration)
	}
	settings := manager.DefaultConfig()
	settings.GHBin, settings.HomePullPoll = "/nonexistent/calin/gh", 0
	if with.config != nil {
		with.config(&settings)
	}
	registry := agents.NewRegistry(t.Context(), with.registry)
	for _, runner := range with.runners {
		registry.Register(runner)
	}
	sessions, err := manager.Start(context.Background(), s, registry, settings)
	check(t, err)
	t.Cleanup(sessions.Shutdown)
	c.GcloudBin, c.Shell = "/nonexistent/calin/gcloud", []string{"/bin/sh"}
	if with.app != nil {
		with.app(&c)
	}
	a := open(t, c)
	a.Manage(sessions)
	t.Cleanup(func() { check(t, a.Close()) })
	m := &managed{App: a, t: t, home: c.Home}
	if a.public == nil {
		m.browser = pair(t, a, local, "")
	}
	return m
}

func (m *managed) call(method, path, body string, headers ...string) *httptest.ResponseRecorder {
	return call(m, method, apiRoot+path, body, append(m.browser[:len(m.browser):len(m.browser)], headers...)...)
}

func TestSessionsList(t *testing.T) {
	m := manage(t, managedOptions{})
	w := m.call("GET", "/sessions", "")
	status(t, w, 200)
	equal(t, w.Body.String(), "[]")
	created, err := m.manager.CreateSession(t.Context(), proto.CreateSessionRequest{Prompt: "hello"})
	check(t, err)
	listed, err := proto.UnmarshalList[proto.Session](m.call("GET", "/sessions", "").Body.Bytes())
	check(t, err)
	equal(t, len(listed), 1)
	equal(t, listed[0].ID, created.Session.ID)
}
