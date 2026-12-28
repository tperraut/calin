package main

import (
	"os"
	"strings"
	"testing"
)

func TestInitScaffoldsTheFolderItIsGiven(t *testing.T) {
	for instance, server := range map[string]string{"": "http://127.0.0.1:4680", "go": "http://127.0.0.1:4690"} {
		user := environment(t, "CALIN_INSTANCE="+instance, "GIT_CONFIG_NOSYSTEM=1")
		t.Chdir(user)
		got := command(t, "home", "init", "home", "--scan", ".")
		if got.code != 0 {
			t.Fatal(got.stderr)
		}
		for _, path := range []string{"/home/.git", "/home/.calin/repos.yaml", "/home/README.md"} {
			_, err := os.Stat(user + path)
			must(t, err)
		}
		contains(t, got.stdout, "Home repo: ", "curl -X PUT "+server+"/api/v1/settings")
	}
}

func TestInitReportsWhatStopsIt(t *testing.T) {
	dir := environment(t)
	must(t, os.WriteFile(dir+"/file", nil, 0o600))
	got := command(t, "home", "init", dir+"/file")
	if got.code != 1 || !strings.HasPrefix(got.stderr, "Error: ") || !strings.HasSuffix(got.stderr, "is a file, not a directory.\n") {
		t.Errorf("%+v", got)
	}
}

func TestARelativePathIsTakenFromTheCurrentFolder(t *testing.T) {
	t.Chdir("/")
	for path, want := range map[string]string{"staging/x": "/staging/x", "/srv/calin": "/srv/calin", ".": "/"} {
		if got, err := absolute(path); err != nil || got != want {
			t.Errorf("%q: %q %v", path, got, err)
		}
	}
}
