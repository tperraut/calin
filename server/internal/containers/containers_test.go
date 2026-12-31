package containers

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"calin/internal/testkit"
)

func TestMain(m *testing.M) { testkit.Main(m) }

var (
	dbID    = strings.Repeat("ab", 32)
	cacheID = strings.Repeat("cd", 32)
)

const twoContainers = `[
{"Id":"DB","Name":"/shop-db-1","Image":"sha256:1","ImageName":"ignored","State":{"Status":"running","Running":true},"Config":{"Image":"postgres:17","Labels":{"calin.session":"s1","other":"x"}},"HostConfig":{"AutoRemove":true}},
{"Id":"CACHE","Name":"cache","State":{"Running":false},"Config":{"Image":"redis","Labels":{"calin.session":"s2"}},"HostConfig":{"AutoRemove":false}}]`

// engine is a program at path that records its arguments in path.log and runs script.
func engine(t *testing.T, path, script string) string {
	t.Helper()
	text := "#!/bin/sh\n[ \"$1\" = --warm ] && exit 0\nprintf '%s\\n' \"$*\" >> '" + path + ".log'\n" +
		strings.NewReplacer("DB", dbID, "CACHE", cacheID).Replace(script) + "\n"
	// Written by another process: a fork of this one could still hold the file open for writing.
	writer := exec.Command("sh", "-c", `cat > "$0" && chmod 755 "$0" && "$0" --warm`, path)
	writer.Stdin = strings.NewReader(text)
	if err := writer.Run(); err != nil {
		t.Fatal(err)
	}
	return path
}

const listing = "case \"$2\" in\nls) echo DB; echo CACHE ;;\ninspect) cat <<'END'\n" + twoContainers + "\nEND\n;;\nesac"

func calls(t *testing.T, path string) []string {
	t.Helper()
	log, err := os.ReadFile(path + ".log")
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSpace(string(log)), "\n")
}

func want(t *testing.T, got, want any) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got  %+v\nwant %+v", got, want)
	}
}

func wantError(t *testing.T, err error, words string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), words) {
		t.Fatalf("got %v, not an error saying %q", err, words)
	}
}

func TestListReadsEveryLabelledContainerOnce(t *testing.T) {
	dir := t.TempDir()
	podman, docker := engine(t, filepath.Join(dir, "podman"), listing), engine(t, filepath.Join(dir, "docker"), listing)
	db := Container{ID: dbID, Engine: "podman", Name: "shop-db-1", Image: "postgres:17", Session: "s1", Running: true, AutoRemove: true}
	cache := Container{ID: cacheID, Engine: "podman", Name: "cache", Image: "redis", Session: "s2"}
	engines := New(podman, docker)
	want(t, engines.List(t.Context()), []Container{db, cache})
	want(t, calls(t, podman), []string{"container ls --all --quiet --no-trunc --filter label=calin.session", "container inspect " + dbID + " " + cacheID})
	want(t, len(calls(t, docker)), 2)
}

func TestListFindsTheEnginesOnPath(t *testing.T) {
	dir := t.TempDir()
	engine(t, filepath.Join(dir, "docker"), listing)
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	found := New("podman-that-is-not-installed", "docker").List(t.Context())
	want(t, len(found), 2)
	want(t, found[0].Engine, "docker")
}

func TestListKeepsWhatIsLeftWhenAContainerGoesMeanwhile(t *testing.T) {
	path := engine(t, filepath.Join(t.TempDir(), "podman"), listing+"\n[ \"$2\" = inspect ] && { echo 'Error: no such container' >&2; exit 125; } || exit 0")
	want(t, len(New(path).List(t.Context())), 2)
}

func TestListIsEmptyWithoutAWorkingEngine(t *testing.T) {
	dir := t.TempDir()
	for name, programs := range map[string][]string{
		"none":        nil,
		"absent":      {"/nonexistent/calin/podman"},
		"failing":     {engine(t, filepath.Join(dir, "failing"), "echo 'cannot connect to the daemon' >&2; exit 1")},
		"no labels":   {engine(t, filepath.Join(dir, "empty"), "exit 0")},
		"not its own": {engine(t, filepath.Join(dir, "garbage"), "echo garbage")},
	} {
		if found := New(programs...).List(t.Context()); len(found) != 0 {
			t.Errorf("%s: %+v", name, found)
		}
	}
}

func TestAHungEngineIsStoppedAndHoldsNothingUp(t *testing.T) {
	dir := t.TempDir()
	hung := engine(t, filepath.Join(dir, "docker"), "echo $$ > '"+dir+"/pid'\nsleep 30 &\nwait")
	engines := New(engine(t, filepath.Join(dir, "podman"), listing), hung)
	engines.listLimit = time.Second
	began := time.Now()
	want(t, len(engines.List(t.Context())), 2)
	if took := time.Since(began); took > 10*time.Second {
		t.Fatalf("the list took %s", took)
	}
	said, err := os.ReadFile(filepath.Join(dir, "pid"))
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(said)))
	if err != nil || testkit.Alive(pid) {
		t.Fatalf("the hung engine %q still runs (%v)", said, err)
	}
	_, err = engines.Get(t.Context(), "docker", dbID)
	wantError(t, err, "docker did not answer in time")
}

func TestGetReadsOneContainerByItsFullID(t *testing.T) {
	dir := t.TempDir()
	one := engine(t, filepath.Join(dir, "podman"), `echo '[{"Id":"DB","Config":{"Labels":null}}]'`)
	gone := engine(t, filepath.Join(dir, "docker"), "echo '[]'; echo 'Error: no such container' >&2; exit 1")
	engines := New(one, gone)
	got, err := engines.Get(t.Context(), "podman", dbID)
	want(t, err, nil)
	want(t, got, Container{ID: dbID, Engine: "podman"})
	_, err = engines.Get(t.Context(), "podman", cacheID)
	wantError(t, err, "podman does not know this container")
	_, err = engines.Get(t.Context(), "docker", dbID)
	wantError(t, err, "docker: Error: no such container")
}

func TestRemoveNamesOneContainerAndNeverItsVolumes(t *testing.T) {
	path := engine(t, filepath.Join(t.TempDir(), "podman"), "exit 0")
	want(t, New(path).Remove(t.Context(), "podman", dbID), nil)
	want(t, calls(t, path), []string{"container rm --force " + dbID})
	for _, arg := range strings.Fields(calls(t, path)[0]) {
		if strings.HasPrefix(arg, "-v") || strings.HasPrefix(arg, "--volume") {
			t.Fatalf("%s deletes volumes", arg)
		}
	}
	failing := engine(t, filepath.Join(t.TempDir(), "podman"), "echo 'it has dependent containers' >&2; exit 2")
	wantError(t, New(failing).Remove(t.Context(), "podman", dbID), "podman: it has dependent containers")
}

func TestNothingButAFullIDOfAKnownEngineIsRun(t *testing.T) {
	path := engine(t, filepath.Join(t.TempDir(), "podman"), "exit 0")
	engines := New(path)
	for _, id := range []string{"", "--all", "-v", "shop-db-1", dbID[:12], dbID + " " + cacheID, strings.ToUpper(dbID), dbID + "\n"} {
		wantError(t, engines.Remove(t.Context(), "podman", id), "not the full id")
		_, err := engines.Get(t.Context(), "podman", id)
		wantError(t, err, "not the full id")
	}
	for _, other := range []string{"docker", path, ""} {
		wantError(t, engines.Remove(t.Context(), other, dbID), "no container engine named")
	}
	if _, err := os.Stat(path + ".log"); !os.IsNotExist(err) {
		t.Fatalf("the engine ran: %q", calls(t, path))
	}
}
