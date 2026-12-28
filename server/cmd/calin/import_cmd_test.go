package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const session = "01ARZ3NDEKTSV4RRFFQ69G5FAV"

func rustFolder(t *testing.T) string {
	t.Helper()
	source := filepath.Join(t.TempDir(), "rust")
	must(t, os.MkdirAll(source+"/sessions/"+session, 0o700))
	must(t, os.WriteFile(source+"/settings.json", []byte("{}"), 0o600))
	return source
}

func TestImportPrintsTheReportAndFailsWhenNothingCouldBeImported(t *testing.T) {
	user := environment(t, "CALIN_INSTANCE=go")
	source := rustFolder(t)
	before := tree(t, source)
	got := command(t, "import", "--from", source)
	if got.code != 1 {
		t.Errorf("%+v", got)
	}
	contains(t, got.stdout, "Sessions: 0 copied, 0 updated, 0 unchanged, 1 skipped\n", session+" skipped: ")
	contains(t, got.stderr, "Error: nothing could be imported\n")
	unchanged(t, source, before)
	_, err := os.Stat(user + "/.calin-go/settings.json")
	must(t, err)
}

func TestImportOfAFolderWithNoTasksSucceeds(t *testing.T) {
	user := environment(t)
	source := rustFolder(t)
	must(t, os.Remove(source+"/sessions/"+session))
	got := command(t, "import", "--from", source, "--home", user+"/go", "--overwrite-settings")
	if got.code != 0 {
		t.Errorf("%+v", got)
	}
	if got.stdout != "Sessions: 0 copied, 0 updated, 0 unchanged, 0 skipped\nno repos.json to import\nno repo_proposals.json to import\nno automations.json to import\nimported settings.json\n" {
		t.Errorf("%q", got.stdout)
	}
}

func TestImportRefusesAFolderThatHoldsNoData(t *testing.T) {
	user := environment(t, "CALIN_INSTANCE=go")
	for _, source := range []string{t.TempDir(), user + "/missing"} {
		got := command(t, "import", "--from", source)
		if got.code != 1 || got.stdout != "" || !strings.HasPrefix(got.stderr, "Error: ") {
			t.Errorf("%+v", got)
		}
	}
	if _, err := os.Lstat(user + "/.calin-go"); err == nil {
		t.Error("the data directory was created")
	}
}

func TestImportStops(t *testing.T) {
	environment(t, "CALIN_INSTANCE=go")
	source := rustFolder(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	var out, errs strings.Builder
	if code := calin(ctx, []string{"import", "--from", source}, &out, &errs); code != 1 {
		t.Error(code)
	}
	contains(t, errs.String(), "Error: the import was stopped")
}

func TestTheRustDataDirectoryCanBeImportedFrom(t *testing.T) {
	user := environment(t, "CALIN_INSTANCE=go")
	live := user + "/.calin"
	must(t, os.MkdirAll(live+"/sessions", 0o700))
	must(t, os.WriteFile(live+"/settings.json", []byte("{}"), 0o600))
	before := tree(t, live)
	got := command(t, "import", "--from", live)
	if got.code != 0 {
		t.Errorf("%+v", got)
	}
	unchanged(t, live, before)
	_, err := os.Stat(user + "/.calin-go/settings.json")
	must(t, err)
}
