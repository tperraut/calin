package core

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestTheFlagWinsOverTheEnvironmentAndTheDefault(t *testing.T) {
	flag := "/flag"
	for _, c := range []struct {
		explicit  *string
		env, user string
		want      string
		err       error
	}{
		{&flag, "/env", "/home/u", "/flag", nil},
		{nil, "/env", "/home/u", "/env", nil},
		{nil, "", "/home/u", "/home/u/.calin", nil},
		{nil, "", "", "", ErrNoUserHome},
	} {
		got, err := pickRoot(c.explicit, c.env, c.user)
		if got != c.want || !errors.Is(err, c.err) {
			t.Errorf("pickRoot(%v, %q, %q) = %q, %v", c.explicit, c.env, c.user, got, err)
		}
	}
}

func TestTheDataDirectoryIsAbsoluteAndNeedsSomewhereToBe(t *testing.T) {
	home, err := homeFrom(nil, "/env", "")
	if err != nil || home.Root() != "/env" {
		t.Errorf("from the environment: %q, %v", home.Root(), err)
	}
	relative := "data"
	home, err = homeFrom(&relative, "", "")
	here, _ := os.Getwd()
	if err != nil || home.Root() != filepath.Join(here, "data") {
		t.Errorf("from a relative path: %q, %v", home.Root(), err)
	}
	if _, err = homeFrom(nil, "", ""); !errors.Is(err, ErrNoUserHome) {
		t.Errorf("without anywhere to be: %v", err)
	}
	empty := ""
	if _, err = homeFrom(&empty, "", ""); !errors.Is(err, errEmptyPath) {
		t.Errorf("an empty flag: %v", err)
	}
	flag := "/flag"
	if home, err = ResolveHome(&flag); err != nil || home.Root() != "/flag" {
		t.Errorf("the flag needs no environment: %q, %v", home.Root(), err)
	}
}

func TestEveryPathIsUnderTheRoot(t *testing.T) {
	home := NewHome("/data")
	for got, want := range map[string]string{
		home.DBPath():             "/data/calin.db",
		home.LockPath():           "/data/calin.lock",
		home.LogPath("s1"):        "/data/sessions/s1/events.ndjson",
		home.MetaPath("s1"):       "/data/sessions/s1/session.json",
		home.WorkDir("s1"):        "/data/sessions/s1/work",
		home.ArtifactsDir("s1"):   "/data/sessions/s1/work/artifacts",
		home.AttachmentsDir("s1"): "/data/sessions/s1/attachments",
		home.UploadsDir():         "/data/uploads",
		home.ReposPath():          "/data/repos.json",
		home.RepoProposalsPath():  "/data/repo_proposals.json",
		home.SettingsPath():       "/data/settings.json",
		home.AutomationsPath():    "/data/automations.json",
		home.HomePullPath():       "/data/home-pull.json",
		home.DefaultCloneRoot():   "/data/repos",
	} {
		if got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}

func TestDotDotIsReadAfterTheLinksBeforeIt(t *testing.T) {
	root := t.TempDir()
	live, link := filepath.Join(root, "data"), filepath.Join(root, "elsewhere", "link")
	for _, folder := range []string{filepath.Dir(link), live + "/sessions"} {
		must(t, os.MkdirAll(folder, 0o700))
	}
	must(t, os.Symlink(live+"/sessions", link))
	path := link + "/.."
	home, err := ResolveHome(&path)
	must(t, err)
	real, err := filepath.EvalSymlinks(live)
	must(t, err)
	if home.Root() != real {
		t.Errorf("got %q, want %q", home.Root(), real)
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
