package update

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"calin/internal/core"
	"calin/internal/proto"
	"calin/internal/testkit"
	"calin/internal/testkit/releases"
)

func TestMain(m *testing.M) { testkit.Main(m) }

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func contains(t *testing.T, text, part string) {
	t.Helper()
	if !strings.Contains(text, part) {
		t.Errorf("%q does not say %q", text, part)
	}
}

func program(version string) []byte {
	return []byte("#!/bin/sh\n[ \"$1\" = --version ] && echo calin " + version + "\n")
}

type fixture struct {
	*Updater
	t         *testing.T
	github    *releases.GitHub
	dir, path string
	changes   chan proto.UpdateStatus
	restarted atomic.Bool
}

// installed is a server of version 1.0.0 whose binary is a script, in a folder of its own.
func installed(t *testing.T, release releases.Release, change ...func(*Config)) *fixture {
	t.Helper()
	f := &fixture{t: t, github: releases.Start(t, release), dir: t.TempDir(), changes: make(chan proto.UpdateStatus, 100)}
	f.path = filepath.Join(f.dir, "calin")
	must(t, os.WriteFile(f.path, program("1.0.0"), 0o755))
	c := Config{Version: "1.0.0", DevURL: f.github.URL, Restart: func() { f.restarted.Store(true) }}
	c.Arrival = Arrive("1.0.0", BinaryAt(f.path))
	for _, edit := range change {
		edit(&c)
	}
	f.Updater = New(c)
	f.OnChange(func() { f.changes <- f.Status() })
	t.Cleanup(f.Close)
	return f
}

func (f *fixture) check() proto.UpdateStatus {
	f.t.Helper()
	must(f.t, f.Check(f.t.Context()))
	return f.Status()
}

func (f *fixture) refused(err error, why string) {
	f.t.Helper()
	if !core.IsKind(err, core.Conflict) {
		f.t.Errorf("%v is no refusal", err)
	}
	contains(f.t, fmt.Sprint(err), why)
}

// applied applies the version and waits for the end of it.
func (f *fixture) applied(version string) proto.UpdateStatus {
	f.t.Helper()
	must(f.t, f.Apply(version))
	f.work.Wait()
	return f.Status()
}

func (f *fixture) files() []string {
	f.t.Helper()
	entries, err := os.ReadDir(f.dir)
	must(f.t, err)
	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	return names
}

func (f *fixture) holds(name, version string) {
	f.t.Helper()
	data, err := os.ReadFile(filepath.Join(f.dir, name))
	must(f.t, err)
	if string(data) != string(program(version)) {
		f.t.Errorf("%s is not version %s: %q", name, version, data)
	}
}

func (f *fixture) untouched() {
	f.t.Helper()
	f.holds("calin", "1.0.0")
	if names := f.files(); !slices.Equal(names, []string{"calin"}) {
		f.t.Errorf("the folder holds %q", names)
	}
	if f.restarted.Load() || f.Installed() {
		f.t.Error("the server was restarted")
	}
}

func next() releases.Release {
	return releases.Release{Tag: "v1.1.0", Notes: "### Features\n\n- More", Binary: program("1.1.0")}
}

func TestVersions(t *testing.T) {
	for _, text := range []string{"dev", "", "1.2", "1.2.3.4", "v1.2.3", "1.2.3-rc.1", "01.2.3", "1.2.+3", "1.2.3\n", "1.2.1234567890"} {
		if _, ok := parseVersion(text); ok {
			t.Errorf("%q is read as a version", text)
		}
	}
	ordered := []string{"0.0.9", "0.1.0", "0.9.9", "0.10.0", "1.0.0", "1.0.10", "2.0.0"}
	for i, a := range ordered {
		for j, b := range ordered {
			first, ok := parseVersion(a)
			second, also := parseVersion(b)
			if !ok || !also || first.newerThan(second) != (i > j) {
				t.Errorf("%s and %s", a, b)
			}
		}
	}
}

func TestDevURL(t *testing.T) {
	for raw, want := range map[string]string{
		"http://127.0.0.1:8080": "http://127.0.0.1:8080", "http://localhost:8080/": "http://localhost:8080",
		"": "", "https://127.0.0.1:8080": "", "http://127.0.0.1": "", "http://example.org:8080": "", "http://192.0.2.1:8080": "",
		"http://127.0.0.1:8080/x": "", "http://127.0.0.1:8080?x": "", "http://a@127.0.0.1:8080": "", "127.0.0.1:8080": "", "1": "",
	} {
		got, err := ParseDevURL(raw)
		if got != want || (err == nil) != (want != "") {
			t.Errorf("%q: %q %v", raw, got, err)
		}
	}
	if s := sourceAt(""); s.api != "https://api.github.com" || s.site != "https://github.com" || s.standIn {
		t.Error(s)
	}
}

func TestACheckOffersANewerRelease(t *testing.T) {
	f := installed(t, next())
	status := f.check()
	if status.Version != "1.0.0" || !status.Checks || status.CheckedAt == nil || status.CheckError != nil || status.Phase != nil || status.Failure != nil {
		t.Errorf("%+v", status)
	}
	a := status.Available
	if a == nil || a.Version != "1.1.0" || a.Notes != "### Features\n\n- More" || a.URL != f.github.URL+"/tperraut/calin/releases/tag/v1.1.0" || a.Manual != nil {
		t.Fatalf("%+v", a)
	}
	f.check()
	if len(f.changes) != 1 {
		t.Errorf("%d changes were announced for one release", len(f.changes))
	}
}

func TestReleasesThatOfferNothing(t *testing.T) {
	for name, edit := range map[string]func(*releases.Release){
		"same version": func(r *releases.Release) { r.Tag = "v1.0.0" },
		"older":        func(r *releases.Release) { r.Tag = "v0.9.9" },
		"draft":        func(r *releases.Release) { r.Draft = true },
		"pre-release":  func(r *releases.Release) { r.Prerelease = true },
		"no v":         func(r *releases.Release) { r.Tag = "1.1.0" },
		"no version":   func(r *releases.Release) { r.Tag = "vnightly" },
		"other system": func(r *releases.Release) { r.Asset = "calin-plan9-386" },
		"no digest":    func(r *releases.Release) { r.Digest = "none" },
		"odd digest":   func(r *releases.Release) { r.Digest = "sha512:" + strings.Repeat("a", 64) },
		"short digest": func(r *releases.Release) { r.Digest = "sha256:abcd" },
	} {
		t.Run(name, func(t *testing.T) {
			release := next()
			edit(&release)
			f := installed(t, release)
			if status := f.check(); status.Available != nil || status.CheckError != nil || status.CheckedAt == nil {
				t.Errorf("%+v", status)
			}
		})
	}
}

func TestAFailedCheckKeepsWhatWasKnown(t *testing.T) {
	f := installed(t, next())
	f.check()
	bad := func(edit func(*releases.Release)) releases.Release {
		r := next()
		r.Tag = "v1.2.0"
		edit(&r)
		return r
	}
	for _, c := range []struct {
		release releases.Release
		says    string
	}{
		{releases.Release{}, "GitHub answered HTTP 404"},
		{releases.Release{Answer: "<html>"}, "not a release"},
		{releases.Release{Answer: `{"tag_name":7}`}, "not a release"},
		{releases.Release{Answer: `{"tag_name":"v1.2.0","assets":[{"name":"` + releases.Asset() + `","size":0,"digest":"sha256:` + strings.Repeat("a", 64) + `"}]}`}, "0 bytes"},
		{releases.Release{Answer: `"` + strings.Repeat("x", maxReleaseBytes) + `"`}, "larger than"},
		{bad(func(r *releases.Release) { r.Size = maxBinaryBytes + 1 }), "bytes"},
		{bad(func(r *releases.Release) { r.Size = -1 }), "bytes"},
		{bad(func(r *releases.Release) { r.URL = "https://example.org/calin" }), "not GitHub's"},
		{bad(func(r *releases.Release) { r.URL = "file:///etc/passwd" }), "not GitHub's"},
	} {
		f.github.Publish(c.release)
		status := f.check()
		if status.CheckError == nil || status.Available == nil || status.Available.Version != "1.1.0" {
			t.Fatalf("%s: %+v", c.says, status)
		}
		contains(t, *status.CheckError, c.says)
	}
	f.github.Publish(releases.Release{Tag: "v1.0.0"})
	if status := f.check(); status.CheckError != nil || status.Available != nil {
		t.Errorf("a check that works replaces what was known: %+v", status)
	}
}

func TestWhoNeverChecks(t *testing.T) {
	for _, c := range []struct {
		edit func(*Config)
		why  string
	}{
		{func(c *Config) { c.Version = "dev" }, "not a release"},
		{func(c *Config) { c.DryRun, c.DevURL = true, "" }, "dry run"},
	} {
		f := installed(t, next(), c.edit)
		f.refused(f.Check(t.Context()), c.why)
		f.Run(t.Context(), func() time.Duration { return time.Nanosecond })
		f.refused(f.Apply("1.1.0"), "not the one available")
		if f.Status().Checks || f.github.Checks.Load() != 0 {
			t.Error(f.Status())
		}
	}
	f := installed(t, next(), func(c *Config) { c.DryRun = true })
	if f.check().Available == nil {
		t.Error("a dry run does not read the stand-in")
	}
}

func TestChecksFollowTheInterval(t *testing.T) {
	f := installed(t, next())
	var every atomic.Int64
	ctx, stop := context.WithCancel(t.Context())
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		f.Run(ctx, func() time.Duration { return time.Duration(every.Load()) })
	}()
	reached := func(n int32) {
		t.Helper()
		for until := time.Now().Add(10 * time.Second); f.github.Checks.Load() < n; time.Sleep(time.Millisecond) {
			if time.Now().After(until) {
				t.Fatalf("%d checks, want %d", f.github.Checks.Load(), n)
			}
		}
	}
	time.Sleep(50 * time.Millisecond)
	if n := f.github.Checks.Load(); n != 0 {
		t.Errorf("%d checks with the interval at 0", n)
	}
	every.Store(int64(time.Hour))
	f.Wake()
	reached(1)
	f.Wake()
	time.Sleep(50 * time.Millisecond)
	if n := f.github.Checks.Load(); n != 1 {
		t.Errorf("%d checks in an hour", n)
	}
	every.Store(int64(time.Millisecond))
	f.Wake()
	reached(4)
	stop()
	<-ended
}

func TestOneCheckAtATime(t *testing.T) {
	f := installed(t, next())
	f.checking <- struct{}{}
	waited := make(chan error)
	go func() { waited <- f.Check(t.Context()) }()
	time.Sleep(20 * time.Millisecond)
	f.checked(nil, nil)
	<-f.checking
	must(t, <-waited)
	if n := f.github.Checks.Load(); n != 0 {
		t.Errorf("who waited for a check made %d more", n)
	}
	f.checking <- struct{}{}
	left, leave := context.WithCancel(t.Context())
	leave()
	if err := f.Check(left); err != context.Canceled {
		t.Error(err)
	}
	<-f.checking
}

func TestAnUpdateReplacesTheBinary(t *testing.T) {
	f := installed(t, next())
	link := filepath.Join(t.TempDir(), "calin")
	must(t, os.Symlink(f.path, link))
	f.config.Arrival.binary = BinaryAt(link)
	must(t, os.Chmod(f.path, 0o711))
	f.config.Arrival.binary = BinaryAt(link)
	old, young := filepath.Join(f.dir, "calin.update-1.tmp"), filepath.Join(f.dir, "calin.update-2.tmp")
	for _, leftover := range []string{old, young} {
		must(t, os.WriteFile(leftover, nil, 0o600))
	}
	must(t, os.Chtimes(old, time.Time{}, time.Now().Add(-2*staleAfter)))
	must(t, os.WriteFile(filepath.Join(f.dir, "calin.previous"), program("0.9.0"), 0o755))

	f.check()
	<-f.changes
	status := f.applied("1.1.0")
	if !f.Installed() || !f.restarted.Load() || status.Failure != nil {
		t.Fatalf("%+v", status)
	}
	for _, want := range []proto.UpdatePhase{proto.UpdatePhaseDownloading, proto.UpdatePhaseInstalling, proto.UpdatePhaseRestarting} {
		if got := <-f.changes; got.Phase == nil || *got.Phase != want {
			t.Errorf("announced %+v, want %s", got, want)
		}
	}
	f.holds("calin", "1.1.0")
	f.holds("calin.previous", "1.0.0")
	if names := f.files(); !slices.Equal(names, []string{"calin", "calin.previous", "calin.update-2.tmp"}) {
		t.Errorf("the folder holds %q", names)
	}
	for _, name := range []string{"calin", "calin.previous"} {
		if info, err := os.Stat(filepath.Join(f.dir, name)); err != nil || info.Mode().Perm() != 0o711 {
			t.Errorf("%s: %v %v", name, info.Mode(), err)
		}
	}
	if target, err := os.Readlink(link); err != nil || target != f.path {
		t.Errorf("the symlink leads to %s, %v", target, err)
	}
	f.refused(f.Apply("1.1.0"), "already running")
}

func TestAnUpdateThatFailsChangesNothing(t *testing.T) {
	good := next().Binary
	for _, c := range []struct {
		name string
		edit func(*releases.Release)
		says string
	}{
		{"wrong bytes", func(r *releases.Release) { r.Digest = "sha256:" + strings.Repeat("a", 64) }, "SHA-256 differs"},
		{"truncated", func(r *releases.Release) {
			r.Download = func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Length", fmt.Sprint(len(good)))
				_, _ = w.Write(good[:10])
			}
		}, "the download failed"},
		{"short", func(r *releases.Release) {
			r.Download = func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(good[:10]) }
		}, "10 bytes"},
		{"too long", func(r *releases.Release) { r.Size = len(good) - 1 }, "larger than"},
		{"gone", func(r *releases.Release) { r.Download = http.NotFound }, "HTTP 404"},
		{"plain http elsewhere", func(r *releases.Release) {
			r.Download = func(w http.ResponseWriter, r *http.Request) {
				http.Redirect(w, r, "http://example.org/calin", http.StatusFound)
			}
		}, "https"},
		{"another version", func(r *releases.Release) { r.Binary = program("1.0.9") }, `says it is "calin 1.0.9"`},
		{"no program", func(r *releases.Release) { r.Binary = []byte("\x7fELF nonsense") }, "does not run here"},
		{"exits", func(r *releases.Release) { r.Binary = []byte("#!/bin/sh\necho calin 1.1.0; exit 3\n") }, "exit status: 3"},
	} {
		t.Run(c.name, func(t *testing.T) {
			release := next()
			c.edit(&release)
			f := installed(t, release)
			f.check()
			status := f.applied("1.1.0")
			if status.Phase != nil || status.Failure == nil || status.Failure.WentBack || status.Failure.Version != "1.1.0" {
				t.Fatalf("%+v", status)
			}
			contains(t, status.Failure.Message, c.says)
			f.untouched()

			f.github.Publish(next())
			f.check()
			if status := f.applied("1.1.0"); status.Failure != nil || !f.Installed() {
				t.Errorf("a second try: %+v", status)
			}
		})
	}
}

func TestAFileStillOpenElsewhereIsTriedAgain(t *testing.T) {
	path := filepath.Join(t.TempDir(), "calin")
	must(t, os.WriteFile(path, program("1.1.0"), 0o755))
	open, err := os.OpenFile(path, os.O_WRONLY, 0)
	must(t, err)
	time.AfterFunc(50*time.Millisecond, func() { _ = open.Close() })
	must(t, tryVersion(t.Context(), path, "1.1.0"))
}

func TestAStartRemovesWhatAKilledUpdateLeft(t *testing.T) {
	f := installed(t, next())
	kept := []string{"calin", "calin.update-.tmp", "calin.update-1", "calin.update-notes.tmp"}
	for _, name := range append([]string{"calin.update-1.tmp"}, kept[1:]...) {
		file := filepath.Join(f.dir, name)
		must(t, os.WriteFile(file, nil, 0o600))
		must(t, os.Chtimes(file, time.Time{}, time.Now().Add(-2*staleAfter)))
	}
	ctx, stop := context.WithCancel(t.Context())
	stop()
	f.Run(ctx, func() time.Duration { return 0 })
	if names := f.files(); !slices.Equal(names, kept) {
		t.Errorf("the folder holds %q, want %q", names, kept)
	}
}

func TestADiskThatIsFull(t *testing.T) {
	full, err := os.OpenFile("/dev/full", os.O_WRONLY, 0)
	if err != nil {
		t.Skip("this system has no /dev/full")
	}
	defer full.Close()
	f := installed(t, next())
	f.check()
	err = f.source.download(t.Context(), *f.offer, full)
	contains(t, fmt.Sprint(err), "could not be written beside the binary: No space left on device")

	if kept, failed := f.config.Arrival.binary.write(func(*os.File) error { return err }); failed != err {
		t.Errorf("%s, %v", kept, failed)
	}
	f.untouched()
}

func TestABinaryReplacedMeanwhileIsLeftAlone(t *testing.T) {
	f := installed(t, next())
	f.check()
	other := filepath.Join(f.dir, "other")
	must(t, os.WriteFile(other, program("1.0.5"), 0o755))
	must(t, os.Rename(other, f.path))
	contains(t, f.applied("1.1.0").Failure.Message, "no longer the one this server runs")
	f.holds("calin", "1.0.5")
	must(t, os.Remove(f.path))
	contains(t, f.applied("1.1.0").Failure.Message, "no longer the one this server runs")
	if f.restarted.Load() || len(f.files()) != 0 {
		t.Error(f.files())
	}
}

func TestABinaryThatCannotBeReplaced(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root may write to a read-only folder")
	}
	f := installed(t, next())
	f.check()
	must(t, os.Chmod(f.dir, 0o555))
	defer func() { _ = os.Chmod(f.dir, 0o755) }()
	manual := f.Status().Available.Manual
	if manual == nil || len(manual.Commands) != 4 {
		t.Fatalf("%+v", manual)
	}
	contains(t, manual.Reason, "cannot write to "+f.dir)
	contains(t, manual.Commands[1], f.github.URL+"/tperraut/calin/releases/download/v1.1.0/"+releases.Asset())
	contains(t, manual.Commands[2], " "+f.path)
	f.refused(f.Apply("1.1.0"), "cannot write to")

	f.config.Arrival.binary = BinaryAt(filepath.Join(f.dir, "missing"))
	manual = f.Status().Available.Manual
	if manual == nil || len(manual.Commands) != 0 {
		t.Fatalf("%+v", manual)
	}
	f.refused(f.Apply("1.1.0"), "cannot find its own binary")
	f.untouched()
}

func TestRefusals(t *testing.T) {
	release := next()
	started, finish := make(chan struct{}), make(chan struct{})
	release.Download = func(w http.ResponseWriter, _ *http.Request) {
		close(started)
		<-finish
		_, _ = w.Write(next().Binary)
	}
	f := installed(t, release)
	f.refused(f.Apply(""), "not the one available")
	f.refused(f.Apply("1.1.0"), "not the one available")
	f.check()
	f.refused(f.Apply("1.0.5"), `"1.0.5" is not the one available`)
	must(t, f.Apply("1.1.0"))
	<-started
	f.refused(f.Apply("1.1.0"), "already running")
	close(finish)
	f.work.Wait()
	if n := f.github.Downloads.Load(); n != 1 || !f.Installed() {
		t.Errorf("%d downloads", n)
	}
}

func TestClosingStopsAnUpdate(t *testing.T) {
	release := next()
	started := make(chan struct{})
	release.Download = func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("#"))
		_ = http.NewResponseController(w).Flush()
		close(started)
		<-r.Context().Done()
	}
	f := installed(t, release)
	f.check()
	must(t, f.Apply("1.1.0"))
	<-started
	f.Close()
	f.untouched()
	f.refused(f.Apply("1.1.0"), "stopping")
}

func arriveWith(t *testing.T, version string, left any, path string) *Arrival {
	t.Helper()
	raw, isText := left.(string)
	if !isText {
		data, err := json.Marshal(left)
		must(t, err)
		raw = string(data)
	}
	t.Setenv(envHandover, raw)
	a := Arrive(version, BinaryAt(path))
	if _, still := os.LookupEnv(envHandover); still {
		t.Error("the handover stays in the environment, where agents would see it")
	}
	return a
}

func TestArrivals(t *testing.T) {
	path := filepath.Join(t.TempDir(), "calin")
	must(t, os.WriteFile(path, program("1.1.0"), 0o755))
	for _, c := range []struct {
		version  string
		left     any
		trial    bool
		wentBack bool
	}{
		{"1.1.0", handover{From: "1.0.0", To: "1.1.0"}, true, false},
		{"1.0.0", handover{From: "1.0.0", To: "1.1.0", Failed: "no"}, false, true},
		{"1.1.0", handover{From: "1.0.0", To: "1.1.0", Failed: "no"}, false, false},
		{"1.2.0", handover{From: "1.0.0", To: "1.1.0"}, false, false},
		{"1.1.0", "1", false, false},
		{"1.1.0", "", false, false},
	} {
		a := arriveWith(t, c.version, c.left, path)
		failure := New(Config{Version: c.version, Arrival: a}).Status().Failure
		if a.OnTrial() != c.trial || (failure != nil) != c.wentBack {
			t.Errorf("%+v: trial %v, %+v", c, a.OnTrial(), failure)
		}
		if c.wentBack && *failure != (proto.UpdateFailure{Version: "1.1.0", Message: "no", WentBack: true}) {
			t.Errorf("%+v", failure)
		}
	}
}

func TestOnlyAVersionOnTrialGoesBack(t *testing.T) {
	f := installed(t, next())
	previous := f.path + ".previous"
	must(t, os.WriteFile(previous, program("0.9.0"), 0o755))
	must(t, Arrive("1.0.0", BinaryAt(f.path)).GoBack("started by hand"))
	listening := arriveWith(t, "1.0.0", handover{From: "0.9.0", To: "1.0.0"}, f.path)
	listening.Listening()
	must(t, listening.GoBack("ended later"))
	f.holds("calin", "1.0.0")

	must(t, os.Remove(previous))
	alone := arriveWith(t, "1.0.0", handover{From: "0.9.0", To: "1.0.0"}, f.path)
	contains(t, fmt.Sprint(alone.GoBack("no")), "cannot go back to version 0.9.0")
	must(t, alone.GoBack("a second time"))
	f.holds("calin", "1.0.0")
}

func TestARelaunchTriesBothVersionsAndSaysSo(t *testing.T) {
	f := installed(t, next())
	f.check()
	f.applied("1.1.0")
	must(t, os.WriteFile(f.path, []byte("no program"), 0o755))
	must(t, os.WriteFile(f.path+".previous", []byte("no program either"), 0o755))
	contains(t, fmt.Sprint(f.Relaunch()), "cannot start "+f.path)
	if data, err := os.ReadFile(f.path); err != nil || string(data) != "no program either" {
		t.Errorf("the previous version is not back: %q %v", data, err)
	}
}
