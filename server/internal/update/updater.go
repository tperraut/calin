// Package update finds new versions of Calin and replaces the running one
// (docs/specs/2026-12-30-releases-and-updates.md, sections 4 and 5).
package update

import (
	"context"
	"log/slog"
	"os"
	"sync"
	"time"

	"calin/internal/core"
	"calin/internal/install"
	"calin/internal/proto"
	"calin/internal/text"
)

type Config struct {
	// Version is the one that runs. One that is no release, such as dev, never updates.
	Version string
	Arrival *Arrival
	// DryRun keeps the updater from GitHub.
	DryRun bool
	// DevURL stands in for GitHub, also in dry run. It comes from [ParseDevURL].
	DevURL string
	// Restart stops the server; its owner then calls [Updater.Relaunch].
	Restart func()
}

// Updater is safe for concurrent use. Its owner closes it.
type Updater struct {
	config   Config
	source   source
	current  version
	released bool

	ctx  context.Context
	stop context.CancelFunc
	work sync.WaitGroup
	// wake makes Run read the interval again.
	wake chan struct{}
	// checking holds one value while a check runs.
	checking chan struct{}

	// announcing keeps the announcements in the order of what they say.
	announcing sync.Mutex

	mu         sync.Mutex
	changed    func()
	checks     int
	checkedAt  time.Time
	checkError string
	offer      *offer
	phase      proto.UpdatePhase
	failure    *proto.UpdateFailure
	installed  string
}

func New(c Config) *Updater {
	if c.Arrival == nil {
		c.Arrival = &Arrival{binary: Binary{err: os.ErrNotExist}}
	}
	u := &Updater{
		config: c, source: sourceAt(c.DevURL), changed: func() {}, failure: c.Arrival.failure(),
		wake: make(chan struct{}, 1), checking: make(chan struct{}, 1),
	}
	u.current, u.released = parseVersion(c.Version)
	u.ctx, u.stop = context.WithCancel(context.Background())
	return u
}

// OnChange sets what is called when an update was found, started, moved on or failed.
func (u *Updater) OnChange(changed func()) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.changed = changed
}

// Listening says that the server listens: a new version stays from here on.
func (u *Updater) Listening() { u.config.Arrival.Listening() }

// Close stops an update that has not replaced the binary yet, and waits for it.
func (u *Updater) Close() {
	u.mu.Lock()
	u.stop()
	u.mu.Unlock()
	u.work.Wait()
}

func (u *Updater) enabled() bool { return u.disabled() == "" }

func (u *Updater) disabled() string {
	switch {
	case !u.released:
		return "this build of Calin is not a release: it does not update itself"
	case u.config.DryRun && !u.source.standIn:
		return "a dry run does not look for new versions"
	}
	return ""
}

// Run checks now and then every interval, until ctx is done. An interval of zero is never.
func (u *Updater) Run(ctx context.Context, interval func() time.Duration) {
	if !u.enabled() {
		return
	}
	if u.config.Arrival.binary.obstacle() == "" {
		u.config.Arrival.binary.sweep()
	}
	var last time.Time
	for {
		var due <-chan time.Time
		if every := interval(); every > 0 {
			due = time.After(time.Until(last.Add(every)))
		}
		select {
		case <-ctx.Done():
			return
		case <-u.wake:
		case <-due:
			_ = u.Check(ctx)
			last = time.Now()
		}
	}
}

// Wake makes a new interval apply at once.
func (u *Updater) Wake() {
	select {
	case u.wake <- struct{}{}:
	default:
	}
}

func (u *Updater) checksEnded() int {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.checks
}

// Check looks for a new version, or waits for the check that runs. Its error says why it did not
// look; a check that failed is in the status.
func (u *Updater) Check(ctx context.Context) error {
	if reason := u.disabled(); reason != "" {
		return core.Errorf(core.Conflict, "%s", reason)
	}
	before := u.checksEnded()
	select {
	case u.checking <- struct{}{}:
		defer func() { <-u.checking }()
	case <-ctx.Done():
		return ctx.Err()
	}
	if u.checksEnded() != before {
		return nil
	}
	found, err := u.source.latest(ctx, u.current)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	u.checked(found, err)
	return nil
}

func (u *Updater) checked(found *offer, err error) {
	u.mu.Lock()
	u.checks++
	u.checkedAt, u.checkError = time.Now(), ""
	news := false
	if err != nil {
		u.checkError = err.Error()
	} else {
		news = versionOf(found) != versionOf(u.offer)
		u.offer = found
	}
	u.mu.Unlock()
	if err != nil {
		slog.Warn("could not look for a new version of Calin", "error", err)
	}
	if news {
		if found != nil {
			slog.Info("a new version of Calin is available", "version", found.version)
		}
		u.announce()
	}
}

func versionOf(o *offer) string {
	if o == nil {
		return ""
	}
	return o.version
}

func (u *Updater) announce() {
	u.announcing.Lock()
	defer u.announcing.Unlock()
	u.mu.Lock()
	changed := u.changed
	u.mu.Unlock()
	changed()
}

// Status leaves the running tasks to the caller.
func (u *Updater) Status() proto.UpdateStatus {
	u.mu.Lock()
	defer u.mu.Unlock()
	status := proto.UpdateStatus{Version: u.config.Version, Checks: u.enabled(), Failure: u.failure}
	if !u.checkedAt.IsZero() {
		status.CheckedAt = new(u.checkedAt.UnixMilli())
	}
	if u.checkError != "" {
		status.CheckError = new(u.checkError)
	}
	if u.phase != "" {
		status.Phase = new(u.phase)
	}
	if o := u.offer; o != nil {
		status.Available = &proto.AvailableUpdate{Version: o.version, Notes: o.notes, URL: o.page, Manual: u.manual(o)}
	}
	return status
}

func (u *Updater) manual(o *offer) *proto.ManualUpdate {
	b := u.config.Arrival.binary
	reason := b.obstacle()
	if reason == "" {
		return nil
	}
	m := &proto.ManualUpdate{Reason: reason, Commands: []string{}}
	if b.err == nil {
		m.Commands = install.ReplaceCommands(o.binary, b.path)
	}
	return m
}

// Apply starts replacing the running version by this one, which must be the one on offer.
func (u *Updater) Apply(version string) error {
	u.mu.Lock()
	refusal := u.refusal(version)
	if refusal == "" {
		u.phase, u.failure = proto.UpdatePhaseDownloading, nil
		wanted := *u.offer
		u.work.Go(func() { u.apply(wanted) })
	}
	u.mu.Unlock()
	if refusal != "" {
		return core.Errorf(core.Conflict, "%s", refusal)
	}
	u.announce()
	return nil
}

func (u *Updater) refusal(version string) string {
	switch {
	case u.ctx.Err() != nil:
		return "the server is stopping"
	case u.phase != "":
		return "an update is already running"
	case u.offer == nil || u.offer.version != version:
		return "version " + text.Quote(version) + " is not the one available now"
	}
	return u.config.Arrival.binary.obstacle()
}

func (u *Updater) enter(phase proto.UpdatePhase) {
	u.mu.Lock()
	u.phase = phase
	u.mu.Unlock()
	u.announce()
}

func (u *Updater) apply(wanted offer) {
	slog.Info("updating Calin", "from", u.config.Version, "to", wanted.version)
	if err := u.replace(wanted); err != nil {
		slog.Error("the update failed and changed nothing", "version", wanted.version, "error", err)
		u.mu.Lock()
		u.failure = &proto.UpdateFailure{Version: wanted.version, Message: err.Error()}
		u.mu.Unlock()
		u.enter("")
		return
	}
	u.mu.Lock()
	u.installed = wanted.version
	u.mu.Unlock()
	u.enter(proto.UpdatePhaseRestarting)
	u.config.Restart()
}

func (u *Updater) replace(wanted offer) error {
	binary := u.config.Arrival.binary
	binary.sweep()
	file, err := binary.write(func(file *os.File) error { return u.source.download(u.ctx, wanted, file) })
	if err != nil {
		return err
	}
	defer os.Remove(file)
	u.enter(proto.UpdatePhaseInstalling)
	if err := tryVersion(u.ctx, file, wanted.version); err != nil {
		return err
	}
	return binary.put(u.ctx, file)
}

// Installed is true once the new version is in place and waits for [Updater.Relaunch].
func (u *Updater) Installed() bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.installed != ""
}

// Relaunch becomes the version put in place, or the previous one when that cannot be started. The
// server has stopped and closed all it opened. It returns only when neither could be started.
func (u *Updater) Relaunch() error {
	binary := u.config.Arrival.binary
	left := handover{From: u.config.Version, To: u.installed}
	err := binary.become(left)
	slog.Error("the new version could not be started: going back to the previous one", "error", err)
	return binary.goBack(left, err.Error())
}
