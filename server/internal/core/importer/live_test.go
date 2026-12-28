package importer

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"testing/iotest"

	"calin/internal/core/store"
)

func TestUnreadableTaskDoesNotStopTheImport(t *testing.T) {
	for _, name := range []string{"log link", "source permission", "missing metadata", "non-file metadata", "missing log", "non-file log"} {
		t.Run(name, func(t *testing.T) {
			src, dst := homes(t)
			task(t, src)
			other := "01ARZ3NDEKTSV4RRFFQ69G5FAW"
			write(t, src.MetaPath(other), meta(rustSession(t), other))
			write(t, src.LogPath(other), running(other))
			filename := "events.ndjson"
			switch name {
			case "log link":
				check(t, os.Rename(src.LogPath(id), src.DBPath()))
				check(t, os.Symlink(src.DBPath(), src.LogPath(id)))
			case "source permission":
				check(t, os.Chmod(src.LogPath(id), 0))
			case "missing metadata", "non-file metadata":
				filename = "session.json"
				check(t, os.Rename(src.MetaPath(id), src.MetaPath(id)+".gone"))
				if name == "non-file metadata" {
					check(t, os.Mkdir(src.MetaPath(id), 0700))
				}
			case "missing log", "non-file log":
				check(t, os.Rename(src.LogPath(id), src.LogPath(id)+".gone"))
				if name == "non-file log" {
					check(t, os.Mkdir(src.LogPath(id), 0700))
				}
			}
			var before map[string]string
			if name != "source permission" {
				before = listing(t, src.Root())
			}
			report := run(t, src, dst)
			if report.Copied != 1 || report.Skipped != 1 || !strings.Contains(report.String(), id+" skipped") || !strings.Contains(report.String(), filename) {
				t.Fatal(report)
			}
			if name == "source permission" && !strings.Contains(strings.ToLower(report.String()), "permission") {
				t.Fatal(report)
			}
			if before != nil {
				unchanged(t, src.Root(), before)
			}
			missing(t, dst.SessionDir(id))
			if read(t, dst.LogPath(other)) != running(other) {
				t.Fatal("healthy task missing")
			}
		})
	}
}

func TestUnreadableExtrasAreRetried(t *testing.T) {
	src, dst := homes(t)
	task(t, src)
	unreadable := src.ArtifactsDir(id) + "/" + private
	write(t, unreadable, "later")
	check(t, os.Chmod(unreadable, 0))
	write(t, src.ArtifactsDir(id)+"/good", "ok")
	write(t, src.AttachmentsDir(id)+"/a/good", "ok")
	pipe := src.AttachmentsDir(id) + "/a/pipe"
	check(t, syscall.Mkfifo(pipe, 0600))
	report := run(t, src, dst)
	if report.Copied != 1 || !strings.Contains(report.String(), id+" 2 files could not be read") || strings.Contains(report.String(), private) {
		t.Fatal(report)
	}
	if read(t, dst.ArtifactsDir(id)+"/good") != "ok" || read(t, dst.AttachmentsDir(id)+"/a/good") != "ok" {
		t.Fatal("lost readable files")
	}
	missing(t, dst.ArtifactsDir(id)+"/"+private)
	missing(t, dst.AttachmentsDir(id)+"/a/pipe")
	check(t, os.Chmod(unreadable, 0600))
	check(t, os.Rename(pipe, src.Root()+"/old"))
	write(t, pipe, "now")
	if run(t, src, dst).Updated != 1 || read(t, dst.ArtifactsDir(id)+"/"+private) != "later" || read(t, dst.AttachmentsDir(id)+"/a/pipe") != "now" {
		t.Fatal("retry failed")
	}
}

func TestSourceHardLinksAreCopied(t *testing.T) {
	src, dst := homes(t)
	task(t, src)
	write(t, src.ArtifactsDir(id)+"/hard", "shared")
	for n, path := range []string{src.ArtifactsDir(id) + "/hard", src.MetaPath(id), src.LogPath(id)} {
		check(t, os.Link(path, filepath.Join(src.Root(), fmt.Sprint(n))))
	}
	before := listing(t, src.Root())
	if run(t, src, dst).Copied != 1 {
		t.Fatal("skipped hard links")
	}
	write(t, dst.ArtifactsDir(id)+"/hard", "independent")
	unchanged(t, src.Root(), before)
}

func TestBadSourceConfigurations(t *testing.T) {
	src, dst := homes(t)
	task(t, src)
	write(t, src.ReposPath(), private)
	write(t, src.AutomationsPath(), `{"version":2,"automations":[]}`)
	write(t, src.RepoProposalsPath(), `{"proposals":[1]}`)
	write(t, src.SettingsPath(), private)
	check(t, os.Chmod(src.SettingsPath(), 0))
	report := run(t, src, dst)
	if report.Copied != 1 || strings.Contains(report.String(), private) {
		t.Fatal(report)
	}
	for _, path := range []string{dst.ReposPath(), dst.AutomationsPath(), dst.SettingsPath(), dst.RepoProposalsPath()} {
		if !strings.Contains(report.String(), "skipped "+filepath.Base(path)) {
			t.Fatal(report)
		}
		missing(t, path)
	}
	write(t, src.ReposPath(), `{"version":2}`)
	if _, err := Run(t.Context(), src, dst, Options{}); err == nil || !strings.Contains(err.Error(), "version") {
		t.Fatal("accepted newer repos", err)
	}
}

func TestBadTargetStillStopsTheImport(t *testing.T) {
	src, dst := homes(t)
	task(t, src)
	write(t, src.ReposPath(), `{"version":1,"repos":[]}`)
	write(t, dst.ReposPath(), private)
	if _, err := Run(t.Context(), src, dst, Options{}); err == nil || strings.Contains(err.Error(), private) {
		t.Fatal(err)
	}
	missing(t, dst.SessionDir(id))
	write(t, dst.ReposPath(), `{"version":1,"repos":[]}`)
	run(t, src, dst)
	write(t, src.ArtifactsDir(id)+"/more", "test")
	_, err := runWithRename(t.Context(), src, dst, Options{}, func(string, string) error { return syscall.EACCES })
	if !errors.Is(err, syscall.EACCES) {
		t.Fatal(err)
	}
}

func TestSourceReplacedDuringImport(t *testing.T) {
	src, dst := homes(t)
	task(t, src)
	item := src.ArtifactsDir(id) + "/changing"
	write(t, item, "data")
	write(t, src.ArtifactsDir(id)+"/fixed", "ok")
	settings := src.SettingsPath()
	write(t, settings, "{}")
	metadata := src.MetaPath(id)
	original := read(t, metadata)
	stop, done := make(chan struct{}), make(chan error, 1)
	started := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			default:
			}
			for _, f := range []struct{ path, value string }{{item, "data"}, {metadata, original}, {settings, "{}"}} {
				tmp := src.Root() + "/tmp"
				if err := os.WriteFile(tmp, []byte(f.value), 0600); err != nil {
					done <- err
					return
				}
				if f.path == item {
					if err := os.Remove(item); err != nil {
						done <- err
						return
					}
				}
				if err := os.Rename(tmp, f.path); err != nil {
					done <- err
					return
				}
			}
			if i == 0 {
				close(started)
			}
		}
	}()
	select {
	case <-started:
	case err := <-done:
		t.Fatal(err)
	}
	r, err := Run(t.Context(), src, dst, Options{})
	close(stop)
	check(t, <-done)
	check(t, err)
	if r.Copied+r.Skipped != 1 || strings.Contains(r.String(), private) {
		t.Fatal(r)
	}
	run(t, src, dst)
	if read(t, dst.ArtifactsDir(id)+"/fixed") != "ok" || read(t, dst.ArtifactsDir(id)+"/changing") != "data" || read(t, dst.MetaPath(id)) != original {
		t.Fatal("incomplete retry")
	}
}

func TestUnreadableRegistryKeepsPreviousMapping(t *testing.T) {
	src, dst := homes(t)
	task(t, src)
	write(t, src.ReposPath(), `{"version":1,"repos":[{"id":"rust","name":"clone","path":"/clone"}]}`)
	write(t, dst.ReposPath(), `{"version":1,"repos":[{"id":"go","name":"clone","path":"/clone"}]}`)
	run(t, src, dst)
	write(t, src.ReposPath(), private)
	write(t, src.LogPath(id), running(id)+event(id, 2, `"type":"future"`))
	r := run(t, src, dst)
	if r.Updated != 1 || !strings.Contains(read(t, dst.ImportedPath(id)), `"rust": "go"`) {
		t.Fatal("lost known repo mapping")
	}
}

func TestMissingConfigurationIsReported(t *testing.T) {
	src, dst := homes(t)
	task(t, src)
	r := run(t, src, dst)
	for _, path := range []string{src.ReposPath(), src.AutomationsPath(), src.RepoProposalsPath()} {
		if !strings.Contains(r.String(), "no "+filepath.Base(path)+" to import") {
			t.Fatal(r)
		}
	}
}

func TestLogErrorsKeepTheirOrigin(t *testing.T) {
	input := io.MultiReader(strings.NewReader(running(id)), iotest.ErrReader(syscall.EIO))
	_, err := store.CopyLog(t.Context(), id, io.Discard, sourceReader{input})
	if !failedSource(err) || !errors.Is(err, syscall.EIO) {
		t.Fatal(err)
	}
	_, err = store.CopyLog(t.Context(), id, brokenTarget{}, sourceReader{strings.NewReader(running(id))})
	if failedSource(err) || !errors.Is(err, syscall.EIO) {
		t.Fatal(err)
	}
}

type brokenTarget struct{}

func (brokenTarget) Write([]byte) (int, error) { return 0, syscall.EIO }
