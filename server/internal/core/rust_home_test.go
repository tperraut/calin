package core

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func fakeUser(t *testing.T) (user, live string) {
	t.Helper()
	user = filepath.Join(t.TempDir(), "user")
	live = filepath.Join(user, ".calin")
	must(t, os.MkdirAll(filepath.Join(live, "sessions"), 0o700))
	t.Setenv("HOME", user)
	t.Chdir(user)
	return user, live
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func tree(t *testing.T, root string) []string {
	t.Helper()
	var out []string
	must(t, filepath.WalkDir(root, func(path string, _ fs.DirEntry, err error) error {
		out = append(out, path)
		return err
	}))
	return out
}

func TestTheRustDataDirectoryIsRefusedHoweverItIsSpelled(t *testing.T) {
	user, live := fakeUser(t)
	other := filepath.Join(filepath.Dir(user), "other")
	must(t, os.Mkdir(other, 0o700))
	links := map[string]string{
		"direct": live, "within": live + "/sessions", "above": user,
		"dangling": live + "/not-there", "relative": "../user/.calin",
	}
	for name, target := range links {
		must(t, os.Symlink(target, filepath.Join(other, name)))
	}
	before := tree(t, filepath.Dir(user))
	refused := []string{
		live, live + "/", live + "/.", live + "/sessions", live + "/new/deeper", user, user + "/", "/",
		filepath.Dir(user), ".calin", "./.calin/", ".", "..", live + "/sessions/..",
		live + "/missing/..", other + "/direct", other + "/direct/", other + "/within",
		other + "/within/..", other + "/above", other + "/above/.calin", other + "/dangling",
		other + "/relative/new", other + "/../user/.calin",
	}
	for _, path := range refused {
		if err := RefuseRustHome(path); err == nil {
			t.Errorf("%q was accepted", path)
		}
	}
	allowed := []string{
		user + "/.calin-go", user + "/.calinx", user + "/.cali", other, other + "/new",
		".calin-go", live + "/../.calin-go", other + "/direct/../.calin-go",
	}
	for _, path := range allowed {
		if err := RefuseRustHome(path); err != nil {
			t.Errorf("%q: %v", path, err)
		}
	}
	if after := tree(t, filepath.Dir(user)); !slices.Equal(before, after) {
		t.Errorf("something changed: %v", after)
	}
}

func TestARustDataDirectoryThatIsALinkIsRefusedOnBothSides(t *testing.T) {
	user, live := fakeUser(t)
	real := filepath.Join(filepath.Dir(user), "disk", "calin")
	must(t, os.MkdirAll(filepath.Dir(real), 0o700))
	must(t, os.Rename(live, real))
	must(t, os.Symlink(real, live))
	for _, path := range []string{live, real, real + "/sessions", filepath.Dir(real), user} {
		if err := RefuseRustHome(path); err == nil {
			t.Errorf("%q was accepted", path)
		}
	}
}

func TestAMissingRustDataDirectoryIsStillRefused(t *testing.T) {
	user, live := fakeUser(t)
	must(t, os.RemoveAll(live))
	for _, path := range []string{live, live + "/x", user} {
		if err := RefuseRustHome(path); err == nil {
			t.Errorf("%q was accepted", path)
		}
	}
	if _, err := os.Lstat(live); err == nil {
		t.Error("it was created")
	}
}

func TestAPathThatCannotBeFollowedIsRefused(t *testing.T) {
	user, _ := fakeUser(t)
	loop := filepath.Join(filepath.Dir(user), "loop")
	must(t, os.Symlink(loop, loop))
	for _, path := range []string{"", loop, loop + "/x"} {
		if err := RefuseRustHome(path); err == nil {
			t.Errorf("%q was accepted", path)
		}
	}
}

func TestTheRefusalSaysHowToUseAnotherFolder(t *testing.T) {
	_, live := fakeUser(t)
	err := RefuseRustHome(live)
	want := "the Go server does not use " + live + ", which belongs to the Rust server: " + live +
		" is that folder, is inside it or contains it. Pass --home DIR or set CALIN_HOME to another " +
		"folder, or set CALIN_INSTANCE=go to use ~/.calin-go"
	if err == nil || err.Error() != want {
		t.Fatalf("got %v", err)
	}
}

func TestDotDotIsReadAfterTheLinksBeforeIt(t *testing.T) {
	user, live := fakeUser(t)
	link := filepath.Join(filepath.Dir(user), "link")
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
