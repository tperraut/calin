package server

import (
	"net/http"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"calin/internal/agents"
	"calin/internal/proto"
	"calin/internal/testkit/releases"
	"calin/internal/update"
)

// updatable is an app of version 1.0.0 whose binary is a script.
func updatable(t *testing.T, github *releases.GitHub, restarts *atomic.Int32) managedOptions {
	path := filepath.Join(t.TempDir(), "calin")
	check(t, os.WriteFile(path, calinScript("1.0.0"), 0o755))
	return managedOptions{app: func(c *Config) {
		c.Updates = update.New(update.Config{
			Version: "1.0.0", DryRun: true, DevURL: github.URL, Restart: func() { restarts.Add(1) },
			Arrival: update.Arrive("1.0.0", update.BinaryAt(path)),
		})
	}}
}

func calinScript(version string) []byte { return []byte("#!/bin/sh\necho calin " + version + "\n") }

const (
	toNext  = `{"version":"1.1.0"}`
	confirm = `{"action":"update","version":"1.1.0"}`
)

func TestUpdateRoutes(t *testing.T) {
	started, finish := make(chan struct{}), make(chan struct{})
	github := releases.Start(t, releases.Release{Tag: "v1.1.0", Notes: "Better.", Binary: calinScript("1.1.0"),
		Download: func(w http.ResponseWriter, _ *http.Request) {
			close(started)
			<-finish
			_, _ = w.Write(calinScript("1.1.0"))
		}})
	var restarts atomic.Int32
	with := updatable(t, github, &restarts)
	with.registry = agents.RegistryConfig{Mock: agents.MockRunner{Delay: new(time.Hour)}}
	s := serve(t, with)
	client := s.connect("/ws")
	client.subscribe(proto.TopicSessions)
	client.wants(&proto.ServerSubscribed{Topic: proto.TopicSessions})

	before := getOne[proto.UpdateStatus](s.managed, "/update")
	same(t, before, proto.UpdateStatus{Version: "1.0.0", Checks: true})
	s.confirmed(409, "POST", "/update", confirm, toNext)

	found := read[proto.UpdateStatus](t, s.call("POST", "/update/check", ""), 200)
	want := proto.UpdateStatus{Version: "1.0.0", Checks: true, CheckedAt: found.CheckedAt,
		Available: &proto.AvailableUpdate{Version: "1.1.0", Notes: "Better.", URL: github.URL + "/tperraut/calin/releases/tag/v1.1.0"}}
	equal(t, found.CheckedAt != nil, true)
	same(t, found, want)
	client.wants(&proto.ServerUpdateChanged{Update: want})

	id := s.start("work")
	s.reaches(id, proto.SessionStatusRunning)
	equal(t, getOne[proto.UpdateStatus](s.managed, "/update").RunningTasks, 1)

	s.expect(403, "POST", "/update", toNext)
	s.confirmed(403, "POST", "/update", confirm, `{"version":"1.2.0"}`)
	s.confirmed(400, "POST", "/update", confirm, `{}`)
	s.confirmed(202, "POST", "/update", confirm, toNext)
	equal(t, *getOne[proto.UpdateStatus](s.managed, "/update").Phase, proto.UpdatePhaseDownloading)
	<-started
	s.confirmed(409, "POST", "/update", confirm, toNext)
	close(finish)
	for phases := []proto.UpdatePhase{"downloading", "installing", "restarting"}; len(phases) > 0; {
		if m, ok := client.frame().(*proto.ServerUpdateChanged); ok {
			equal(t, *m.Update.Phase, phases[0])
			phases = phases[1:]
		}
	}
	for until := time.Now().Add(patience); restarts.Load() != 1; time.Sleep(time.Millisecond) {
		if time.Now().After(until) {
			t.Fatal("the server is not told to restart")
		}
	}
}

func TestAnUpdateThatFailsIsAnnounced(t *testing.T) {
	github := releases.Start(t, releases.Release{Tag: "v1.1.0", Binary: calinScript("1.0.5")})
	var restarts atomic.Int32
	s := serve(t, updatable(t, github, &restarts))
	s.expect(200, "POST", "/update/check", "")
	client := s.connect("/ws")
	client.subscribe(proto.TopicSessions)
	client.wants(&proto.ServerSubscribed{Topic: proto.TopicSessions})
	s.confirmed(202, "POST", "/update", confirm, toNext)
	for {
		m, ok := client.frame().(*proto.ServerUpdateChanged)
		if !ok {
			t.Fatal("not about the update")
		}
		if f := m.Update.Failure; f != nil {
			same(t, *f, proto.UpdateFailure{Version: "1.1.0", Message: `the new version says it is "calin 1.0.5", not calin 1.1.0`})
			equal(t, m.Update.Phase == nil, true)
			break
		}
	}
	equal(t, restarts.Load(), 0)
}

func TestABuildThatIsNoReleaseDoesNotUpdate(t *testing.T) {
	m := manage(t, managedOptions{})
	same(t, getOne[proto.UpdateStatus](m, "/update"), proto.UpdateStatus{Version: "dev"})
	m.expect(409, "POST", "/update/check", "")
	m.confirmed(409, "POST", "/update", confirm, toNext)
}

func TestTheIntervalOfTheChecksAppliesAtOnce(t *testing.T) {
	github := releases.Start(t, releases.Release{Tag: "v1.1.0", Binary: calinScript("1.1.0")})
	var restarts atomic.Int32
	m := manage(t, updatable(t, github, &restarts))
	equal(t, *getOne[proto.Settings](m, "/settings").UpdateCheckMinutes, 15)
	m.configure(`{"scan_roots":[],"update_check_minutes":0}`)
	m.expect(400, "PUT", "/settings", `{"scan_roots":[],"update_check_minutes":1441}`)
	watching := make(chan struct{})
	go func() {
		defer close(watching)
		m.WatchUpdates(m.closing)
	}()
	time.Sleep(50 * time.Millisecond)
	equal(t, github.Checks.Load(), 0)
	m.configure(`{"scan_roots":[],"update_check_minutes":1440}`)
	for until := time.Now().Add(patience); github.Checks.Load() == 0; time.Sleep(time.Millisecond) {
		if time.Now().After(until) {
			t.Fatal("no check after the setting changed")
		}
	}
	m.shutdown()
	<-watching
}
