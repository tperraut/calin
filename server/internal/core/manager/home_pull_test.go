package manager

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"calin/internal/core"
	"calin/internal/proto"
)

const pullStart int64 = 1_796_021_970_000
const minuteMS int64 = 60_000

type pulling struct {
	*fixture
	clock       *core.ManualClock
	home, other string
}

func homeClones(t *testing.T, dry, off bool, setting *bool) *pulling {
	t.Helper()
	clock := core.NewManualClock(pullStart)
	f := start(t, t.TempDir(), options{dryRun: dry, config: func(c *Config) { c.Clock = clock; c.HomePullDefaultOff = off }})
	work := t.TempDir()
	other := gitRepo(t, work, "other")
	runGit(t, work, "clone", "-q", other, "home")
	home := filepath.Join(work, "home")
	f.configure(proto.Settings{HomeRepo: &home, HomePull: setting})
	return &pulling{f, clock, home, other}
}

func (p *pulling) publish(name, contents string) {
	p.t.Helper()
	writeFile(p.t, p.other, name, contents)
	commitAll(p.t, p.other, name)
}

func (p *pulling) now() proto.HomePull {
	p.t.Helper()
	status, err := p.m.PullHomeNow(p.ctx)
	check(p.t, err)
	return status
}

func (p *pulling) hash() string { return runGit(p.t, p.home, "rev-parse", "--short", "HEAD") }

func TestHomePullEveryFiveMinutes(t *testing.T) {
	p := homeClones(t, false, false, nil)
	equal(t, p.m.HomePullStatus(), proto.HomePull{Enabled: true})
	p.m.homePullTick(p.ctx)
	want := proto.HomePull{Enabled: true, LastAttemptAt: new(pullStart), LastPulledAt: new(pullStart), Head: new(p.hash()), Outcome: &proto.HomePullOutcome{Kind: proto.HomePullKindUpToDate}, NextAt: new(pullStart + 5*minuteMS)}
	equal(t, p.m.HomePullStatus(), want)
	p.publish("new.txt", "new")
	p.clock.Advance(4 * minuteMS)
	p.m.homePullTick(p.ctx)
	equal(t, exists(filepath.Join(p.home, "new.txt")), false)
	equal(t, p.m.HomePullStatus(), want)
	p.clock.Advance(minuteMS)
	p.m.homePullTick(p.ctx)
	equal(t, exists(filepath.Join(p.home, "new.txt")), true)
	equal(t, p.m.HomePullStatus(), proto.HomePull{Enabled: true, LastAttemptAt: new(p.clock.NowMS()), LastPulledAt: new(p.clock.NowMS()), Head: new(p.hash()), Outcome: &proto.HomePullOutcome{Kind: proto.HomePullKindPulled}, NextAt: new(pullStart + 10*minuteMS)})
}

func TestHomePullDisabledStillPullsManually(t *testing.T) {
	for _, sideBySide := range []bool{false, true} {
		var setting *bool
		if !sideBySide {
			setting = new(false)
		}
		p := homeClones(t, false, sideBySide, setting)
		p.publish("new.txt", "new")
		p.m.homePullTick(p.ctx)
		p.clock.Advance(30 * minuteMS)
		p.m.homePullTick(p.ctx)
		equal(t, p.m.HomePullStatus(), proto.HomePull{})
		equal(t, exists(filepath.Join(p.home, "new.txt")), false)
		equal(t, p.now().Outcome.Kind, proto.HomePullKindPulled)
		equal(t, exists(filepath.Join(p.home, "new.txt")), true)
	}
}

func TestHomePullExplicitSettingEnablesStartupPull(t *testing.T) {
	p := homeClones(t, false, true, new(true))
	p.publish("new.txt", "new")
	next := p.restart(options{config: func(c *Config) { c.HomePullDefaultOff = true; c.HomePullPoll = time.Hour }})
	eventually(t, "startup pull", func() bool { return next.m.HomePullStatus().Outcome != nil })
	equal(t, next.m.HomePullStatus().Outcome.Kind, proto.HomePullKindPulled)
}

func TestHomePullWithoutHome(t *testing.T) {
	f := newFixture(t)
	f.m.homePullTick(f.ctx)
	equal(t, f.m.HomePullStatus(), proto.HomePull{})
	_, err := f.m.PullHomeNow(f.ctx)
	refused(t, err, core.Conflict, "no home repo is set: set one up in Settings first")
}

func TestHomePullDryRun(t *testing.T) {
	p := homeClones(t, true, false, nil)
	before := p.hash()
	p.publish("new.txt", "new")
	runGit(t, p.home, "remote", "set-url", "origin", "/nonexistent/calin/remote")
	p.m.homePullTick(p.ctx)
	equal(t, p.now(), proto.HomePull{Enabled: true, LastAttemptAt: new(pullStart), LastPulledAt: new(pullStart), Head: new("dry-run"), Outcome: &proto.HomePullOutcome{Kind: proto.HomePullKindUpToDate}, NextAt: new(pullStart + 5*minuteMS)})
	equal(t, p.hash(), before)
	equal(t, exists(filepath.Join(p.home, "new.txt")), false)
	equal(t, exists(p.m.store.Home().HomePullPath()), false)
}

func deliveryScript(t *testing.T, dir, name, script string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	check(t, os.WriteFile(path, []byte("#!/bin/sh\n"+script+"\n"), 0755))
	return path
}

type waitingCaller struct {
	context.Context
	waiting chan struct{}
}

func (c waitingCaller) Done() <-chan struct{} {
	select {
	case c.waiting <- struct{}{}:
	default:
	}
	return c.Context.Done()
}

func TestHomePullSharesOneResult(t *testing.T) {
	p := homeClones(t, false, false, nil)
	p.publish("new.txt", "new")
	dir := t.TempDir()
	pack := deliveryScript(t, dir, "slow", `echo visit >> '`+dir+`/visits'
while [ ! -e '`+dir+`/go' ]; do sleep 0.02; done
exec git upload-pack "$@"`)
	runGit(t, p.home, "config", "remote.origin.uploadpack", pack)
	var first, second proto.HomePull
	done := async(func() error { var err error; first, err = p.m.PullHomeNow(p.ctx); return err })
	defer writeFile(t, dir, "go", "")
	eventually(t, "remote visited", func() bool { return exists(filepath.Join(dir, "visits")) })
	equal(t, p.m.HomePullStatus().Running, true)
	ctx := waitingCaller{p.ctx, make(chan struct{}, 1)}
	joined := async(func() error { var err error; second, err = p.m.PullHomeNow(ctx); return err })
	select {
	case <-ctx.waiting:
	case <-time.After(patience):
		t.Fatal("second pull never waited")
	}
	writeFile(t, dir, "go", "")
	check(t, finish(t, done))
	check(t, finish(t, joined))
	visits, err := os.ReadFile(filepath.Join(dir, "visits"))
	check(t, err)
	equal(t, string(visits), "visit\n")
	equal(t, first, second)
	equal(t, first.Outcome.Kind, proto.HomePullKindPulled)
	equal(t, first.Running, false)
}

func TestHomePullReloadsRepos(t *testing.T) {
	p := homeClones(t, false, false, nil)
	yaml := "repos:\n"
	for _, name := range []string{"api", "web"} {
		yaml += "  " + name + ": {}\n"
		p.publish(".calin/repos.yaml", yaml)
		p.now()
		repo, err := p.m.repoNamed(name)
		check(t, err)
		equal(t, repo.Declared, true)
	}
}

func TestHomePullKeepsLastSuccessAcrossFailureAndRestart(t *testing.T) {
	p := homeClones(t, false, false, nil)
	p.now()
	hash := p.hash()
	runGit(t, p.home, "remote", "set-url", "origin", "/nonexistent/calin/remote")
	p.clock.Advance(7 * minuteMS)
	failed := p.now()
	equal(t, failed.Outcome.Kind, proto.HomePullKindFailed)
	equal(t, orEmpty(failed.Outcome.Message) != "", true)
	equal(t, *failed.LastAttemptAt, p.clock.NowMS())
	equal(t, *failed.LastPulledAt, pullStart)
	next := p.restart(options{})
	equal(t, next.m.HomePullStatus(), proto.HomePull{Enabled: true, LastPulledAt: new(pullStart), Head: &hash})
}
