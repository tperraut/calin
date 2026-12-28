package importer

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"calin/internal/core"
	"calin/internal/core/settings"
	"calin/internal/core/store"
	"calin/internal/process"
)

func TestRefusals(t *testing.T) {
	for _, name := range []string{"empty target", "missing source", "dangling target", "invalid parent", "same", "parent", "child", "link", "alias child", "default", "lock", "sessions", "database", "hard link", "new repos", "new automations", "log link", "source permission", "target permission"} {
		t.Run(name, func(t *testing.T) {
			live, dst := homes(t)
			src := core.NewHome(t.TempDir() + "/rust")
			task(t, src)
			check(t, os.MkdirAll(dst.Root(), 0700))
			want := ""
			switch name {
			case "empty target":
				dst = core.NewHome("")
			case "missing source":
				check(t, os.Rename(src.Root(), src.Root()+".gone"))
			case "dangling target":
				check(t, os.Symlink(src.Root()+"/missing", dst.Root()+"/alias"))
				dst = core.NewHome(dst.Root() + "/alias")
			case "invalid parent":
				dst = core.NewHome(dst.Root() + "/missing/../go")
			case "same":
				dst = src
			case "parent":
				dst = core.NewHome(filepath.Dir(src.Root()))
			case "child":
				dst = core.NewHome(src.Root() + "/missing/go")
			case "link":
				check(t, os.Symlink(src.Root(), dst.Root()+"/alias"))
				dst = core.NewHome(dst.Root() + "/alias")
			case "alias child":
				check(t, os.Symlink(src.Root(), dst.Root()+"/alias"))
				dst = core.NewHome(dst.Root() + "/alias/new")
			case "default":
				dst = live
			case "lock":
				open(t, dst)
			case "sessions":
				check(t, os.Symlink(src.SessionsDir(), dst.SessionsDir()))
			case "database":
				check(t, os.Symlink(src.DBPath(), dst.DBPath()))
			case "hard link":
				check(t, os.Link(src.LogPath(id), dst.DBPath()))
			case "new repos":
				write(t, src.ReposPath(), `{"version":2,"repos":[]}`)
				want = "version"
			case "new automations":
				write(t, src.AutomationsPath(), `{"version":2,"automations":[]}`)
				want = "version"
			case "log link":
				check(t, os.Rename(src.LogPath(id), src.DBPath()))
				check(t, os.Symlink(src.DBPath(), src.LogPath(id)))
			case "source permission":
				check(t, os.Chmod(src.LogPath(id), 0))
				want = "permission"
			case "target permission":
				check(t, os.Chmod(dst.Root(), 0500))
				want = "permission"
				defer os.Chmod(dst.Root(), 0700)
			}
			var before map[string]string
			if name != "source permission" && name != "missing source" {
				before = listing(t, src.Root())
			}
			_, err := Run(t.Context(), src, dst, Options{})
			if err == nil || !strings.Contains(strings.ToLower(err.Error()), want) {
				t.Fatalf("expected refusal %q, got %v", want, err)
			}
			if before != nil {
				unchanged(t, src.Root(), before)
			}
			if name == "default" {
				missing(t, dst.Root())
			}
		})
	}
}

func TestInterruptedImport(t *testing.T) {
	for stop := 1; stop <= 5; stop++ {
		t.Run(fmt.Sprint(stop), func(t *testing.T) {
			src, dst := homes(t)
			task(t, src)
			write(t, src.SettingsPath(), "{}")
			write(t, src.ReposPath(), `{"version":1,"repos":[]}`)
			key := "01ARZ3NDEKTSV4RRFFQ69G5FAW"
			write(t, src.MetaPath(key), meta(rustSession(t), key))
			write(t, src.LogPath(key), running(key))
			run(t, src, dst)
			write(t, src.LogPath(id), running(id)+event(id, 2, `"type":"future"`))
			write(t, src.ArtifactsDir(id)+"/a", "file")
			write(t, src.ArtifactsDir(id)+"/b", "file")
			more := "01ARZ3NDEKTSV4RRFFQ69G5FAX"
			write(t, src.MetaPath(more), meta(rustSession(t), more))
			write(t, src.LogPath(more), running(more))
			before := listing(t, src.Root())
			calls := 0
			_, err := runWithRename(t.Context(), src, dst, Options{}, func(from, to string) error {
				calls++
				if calls == stop {
					return syscall.ENOSPC
				}
				return os.Rename(from, to)
			})
			if !errors.Is(err, syscall.ENOSPC) {
				t.Fatalf("expected ENOSPC at %d, got %v", stop, err)
			}
			unchanged(t, src.Root(), before)
			s := open(t, dst)
			all, err := s.Sessions(t.Context())
			check(t, err)
			for _, session := range all {
				if session.Imported == nil || !*session.Imported {
					t.Fatal("unmarked during import")
				}
			}
			check(t, s.Close())
			run(t, src, dst)
			unchanged(t, src.Root(), before)
			s = open(t, dst)
			all, err = s.Sessions(t.Context())
			check(t, err)
			if len(all) != 3 || read(t, dst.LogPath(id)) != read(t, src.LogPath(id)) || read(t, dst.ArtifactsDir(id)+"/a") != "file" || read(t, dst.ArtifactsDir(id)+"/b") != "file" {
				t.Fatal("failed to resume")
			}
		})
	}
}

func TestConcurrentWriter(t *testing.T) {
	src, dst := homes(t)
	task(t, src)
	f, err := os.OpenFile(src.LogPath(id), os.O_APPEND|os.O_WRONLY, 0)
	check(t, err)
	defer f.Close()
	before := listing(t, src.Root())
	done := make(chan error, 1)
	go func() {
		for i := 2; i <= 400; i++ {
			line := event(id, i, `"type":"future"`)
			for _, piece := range []string{line[:40], line[40:]} {
				if _, err := f.WriteString(piece); err != nil {
					done <- err
					return
				}
			}
		}
		done <- nil
	}()
	run(t, src, dst)
	check(t, <-done)
	got := read(t, dst.LogPath(id))
	if !strings.HasSuffix(got, "\n") || !strings.HasPrefix(read(t, src.LogPath(id)), got) {
		t.Fatal("invalid prefix")
	}
	var want strings.Builder
	want.WriteString(running(id))
	for n := 2; n <= 400; n++ {
		want.WriteString(event(id, n, `"type":"future"`))
	}
	if read(t, src.LogPath(id)) != want.String() {
		t.Fatal("source differs from writer output")
	}
	after := listing(t, src.Root())
	key := strings.TrimPrefix(src.LogPath(id), src.Root())
	before[key] = after[key]
	unchanged(t, src.Root(), before)
	run(t, src, dst)
	if read(t, dst.LogPath(id)) != read(t, src.LogPath(id)) {
		t.Fatal("missed tail")
	}
}

func TestKilledBetweenRenames(t *testing.T) {
	if stop, ok := strings.CutPrefix(os.Args[len(os.Args)-1], "stop-at-"); ok {
		step := 0
		_, err := runWithRename(t.Context(), core.NewHome(".calin"), core.NewHome("go"), Options{}, func(from, to string) error {
			if err := os.Rename(from, to); err != nil {
				return err
			}
			step++
			if fmt.Sprint(step) == stop {
				return syscall.Kill(os.Getpid(), syscall.SIGKILL)
			}
			return nil
		})
		t.Fatal("did not stop", err)
	}
	for stop := 1; stop <= 7; stop++ {
		t.Run(fmt.Sprint(stop), func(t *testing.T) {
			src, dst := homes(t)
			task(t, src)
			write(t, src.ReposPath(), `{"version":1,"repos":[]}`)
			write(t, src.SettingsPath(), "{}")
			write(t, src.AutomationsPath(), `{"version":1,"automations":[]}`)
			write(t, src.RepoProposalsPath(), `{"proposals":[]}`)
			if stop > 5 {
				run(t, src, dst)
				write(t, src.LogPath(id), running(id)+event(id, 2, `"type":"future"`))
			}
			before := listing(t, src.Root())
			exe, err := os.Executable()
			check(t, err)
			cmd := exec.Command(exe, "-test.run=^TestKilledBetweenRenames$", "--", fmt.Sprintf("stop-at-%d", 1+(stop-1)%5))
			cmd.Dir = filepath.Dir(src.Root())
			child, err := process.StartSingle(cmd, 0)
			check(t, err)
			status, err := child.Wait(t.Context())
			check(t, err)
			if !strings.Contains(status.String(), "SIGKILL") {
				t.Fatal(status)
			}
			unchanged(t, src.Root(), before)
			s := open(t, dst)
			all, err := s.Sessions(t.Context())
			check(t, err)
			if len(all) > 0 && all[0].Imported == nil {
				t.Fatal("visible task was writable")
			}
			check(t, s.Close())
			run(t, src, dst)
			unchanged(t, src.Root(), before)
			var m store.ImportMark
			check(t, json.Unmarshal([]byte(read(t, dst.ImportedPath(id))), &m))
			if m.Bytes != int64(len(read(t, src.LogPath(id)))) || read(t, dst.LogPath(id)) != read(t, src.LogPath(id)) {
				t.Fatal("incomplete after retry")
			}
		})
	}
}

func TestMappingAppearsAfterFirstImport(t *testing.T) {
	src, dst := homes(t)
	task(t, src)
	write(t, src.ReposPath(), `{"version":1,"repos":[{"id":"rust","name":"clone","path":"/clone"}]}`)
	write(t, src.LogPath(id), running(id)+event(id, 2, `"type":"repo_attached","repo":{"id":"a","session_id":"`+id+`","repo_id":"rust","name":"clone","mode":"read","path":"/clone","primary":true}`))
	run(t, src, dst)
	write(t, dst.ReposPath(), `{"version":1,"repos":[{"id":"go","name":"clone","path":"/clone"}]}`)
	run(t, src, dst)
	s := open(t, dst)
	detail, err := s.Session(t.Context(), id)
	check(t, err)
	if detail.Repos[0].RepoID != "go" {
		t.Fatal("stale repo id from the index")
	}
}

func TestDefaultSettingsAndRepeatedLog(t *testing.T) {
	src, dst := homes(t)
	task(t, src)
	run(t, src, dst)
	settings := settings.Load(dst).Get()
	if settings.HomePull == nil || *settings.HomePull || settings.ProjectAutoMove == nil || *settings.ProjectAutoMove {
		t.Fatal("unsafe defaults")
	}
	write(t, dst.LogPath(id), strings.Replace(running(id), "running", "waiting", 1))
	if !strings.Contains(run(t, src, dst).String(), "prefix") {
		t.Fatal("target divergence overlooked")
	}
}

func TestOnlyExtendTheSameImport(t *testing.T) {
	src, dst := homes(t)
	task(t, src)
	run(t, src, dst)
	write(t, src.LogPath(id), running(id)+event(id, 2, `"type":"future"`))
	original := read(t, dst.ImportedPath(id))
	for _, change := range []struct{ from, to string }{
		{`"version": 1`, `"version": 2`},
		{src.Root(), "/other"},
		{id, "01ARZ3NDEKTSV4RRFFQ69G5FAW"},
	} {
		write(t, dst.ImportedPath(id), strings.Replace(original, change.from, change.to, 1))
		if run(t, src, dst).Skipped != 1 || read(t, dst.LogPath(id)) != running(id) {
			t.Fatal("extended an unrelated import")
		}
	}
}

func TestDifferentCloneWithSameName(t *testing.T) {
	src, dst := homes(t)
	task(t, src)
	write(t, src.ReposPath(), `{"version":1,"repos":[{"id":"rust","name":"clone","path":"/rust"}]}`)
	write(t, dst.ReposPath(), `{"version":1,"repos":[{"id":"go","name":"clone","path":"/go"}]}`)
	run(t, src, dst)
	if strings.Contains(read(t, dst.ImportedPath(id)), `"rust": "go"`) || !strings.Contains(read(t, dst.ReposPath()), "/rust") {
		t.Fatal("different clones were conflated")
	}
}

func TestRejectInvalidSource(t *testing.T) {
	src, dst := homes(t)
	task(t, src)
	write(t, src.LogPath(id), running(id)+private+"\n")
	report := run(t, src, dst)
	if !strings.Contains(report.String(), "invalid event") || strings.Contains(report.String(), private) {
		t.Fatal("unsafe or missing report")
	}
	missing(t, dst.SessionDir(id))
	write(t, src.SettingsPath(), `{"version":2}`)
	if _, err := Run(t.Context(), src, dst, Options{}); err == nil {
		t.Fatal("ignored a newer source when keeping settings")
	}
}

func TestImportDoesNotLockTheSource(t *testing.T) {
	src, dst := homes(t)
	task(t, src)
	write(t, src.LockPath(), "")
	lock, err := os.Open(src.LockPath())
	check(t, err)
	defer lock.Close()
	check(t, syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB))
	write(t, src.DBPath(), private)
	check(t, os.Chmod(src.DBPath(), 0))
	if run(t, src, dst).Copied != 1 {
		t.Fatal("busy source was not copied")
	}
}

func TestSourceAndTargetLinksInWorkFolders(t *testing.T) {
	src, dst := homes(t)
	task(t, src)
	check(t, os.Symlink(src.Root(), src.WorkDir(id)))
	run(t, src, dst)
	missing(t, dst.WorkDir(id))
	check(t, os.Rename(src.WorkDir(id), src.WorkDir(id)+"-old"))
	write(t, src.ArtifactsDir(id)+"/secret", "test")
	check(t, os.Symlink(src.Root(), dst.WorkDir(id)))
	before := listing(t, src.Root())
	if _, err := Run(t.Context(), src, dst, Options{}); err == nil {
		t.Fatal("target link followed")
	}
	unchanged(t, src.Root(), before)
}

func TestCanceledImport(t *testing.T) {
	src, dst := homes(t)
	task(t, src)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := Run(ctx, src, dst, Options{})
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	missing(t, dst.SessionDir(id))
	if run(t, src, dst).Copied != 1 {
		t.Fatal("not recovered")
	}
}
