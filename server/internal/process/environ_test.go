package process

import (
	"slices"
	"strings"
	"testing"
)

func TestEnvironLeavesOutTheNamedVariablesAndUserEnvironThoseOfThisServer(t *testing.T) {
	t.Setenv("CALIN_HOME", "/data")
	t.Setenv("CALIN_SESSION_ID", "x")
	t.Setenv("CALIN_OTHER", "kept")
	t.Setenv("GIT_DIR", "/elsewhere")
	names := func(environ []string) []string {
		for i, entry := range environ {
			environ[i], _, _ = strings.Cut(entry, "=")
		}
		return environ
	}
	own := names(Environ("GIT_DIR"))
	if slices.Contains(own, "GIT_DIR") || !slices.Contains(own, "CALIN_HOME") || !slices.Contains(own, "PATH") {
		t.Errorf("Environ gave %q", own)
	}
	user := names(UserEnviron("GIT_DIR"))
	for _, name := range []string{"GIT_DIR", "CALIN_HOME", "CALIN_SESSION_ID"} {
		if slices.Contains(user, name) {
			t.Errorf("UserEnviron gave %s", name)
		}
	}
	if !slices.Contains(user, "CALIN_OTHER") || !slices.Contains(user, "PATH") {
		t.Errorf("UserEnviron gave %q", user)
	}
}
