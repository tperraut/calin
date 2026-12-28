package files

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"testing"
)

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestCanonicalize(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	check(t, os.MkdirAll("elsewhere/inner", 0700))
	check(t, os.Symlink("elsewhere/inner", "link"))
	want, err := filepath.EvalSymlinks(dir + "/elsewhere")
	check(t, err)
	for _, path := range []string{"link/..", dir + "/link/.."} {
		if got, err := Canonicalize(path); err != nil || got != want {
			t.Errorf("%s gave %s, %v", path, got, err)
		}
	}
	for _, path := range []string{"", "missing", "missing/.."} {
		if _, err := Canonicalize(path); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%q gave %v", path, err)
		}
	}
}

func TestCanonicalizeRespectsSystemLinkLimit(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux follows 40 links")
	}
	dir := t.TempDir()
	want, err := filepath.EvalSymlinks(dir)
	check(t, err)
	target := dir
	for i := 1; i <= 41; i++ {
		link := fmt.Sprintf("%s/link%d", dir, i)
		check(t, os.Symlink(target, link))
		target = link
		if i == 40 {
			got, err := Canonicalize(link)
			check(t, err)
			if got != want {
				t.Fatal(got)
			}
		}
	}
	if _, err := Canonicalize(target); !errors.Is(err, syscall.ELOOP) {
		t.Fatal(err)
	}
}

func tree(t *testing.T) *os.Root {
	t.Helper()
	dir := t.TempDir()
	check(t, os.MkdirAll(dir+"/real/inner", 0700))
	check(t, os.WriteFile(dir+"/real/inner/file", []byte("keep"), 0600))
	check(t, os.Symlink("real", dir+"/link"))
	root, err := os.OpenRoot(dir)
	check(t, err)
	t.Cleanup(func() { check(t, root.Close()) })
	return root
}

func TestOnlyARealFolderIsDeleted(t *testing.T) {
	root := tree(t)
	for _, path := range []string{"real/inner/file", "link", "gone", ".", "", "..", "../real", "/real", "link/inner", "real/../real", "link/"} {
		if err := RemoveFolder(root, path); err == nil {
			t.Errorf("removed %q", path)
		}
	}
	if data, err := root.ReadFile("link/inner/file"); err != nil || string(data) != "keep" {
		t.Fatal(string(data), err)
	}
	check(t, RemoveFolder(root, "real/inner"))
	if _, err := root.Lstat("real/inner"); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	_, err := root.Lstat("real")
	check(t, err)
}

func TestRemoveFolderDoesNotFollowLinks(t *testing.T) {
	root := tree(t)
	outside := t.TempDir()
	check(t, os.Mkdir(outside+"/keep", 0700))
	check(t, root.Symlink(outside, "real/out"))
	if err := RemoveFolder(root, "real/out/keep"); err == nil {
		t.Fatal("followed a parent link")
	}
	check(t, RemoveFolder(root, "real"))
	_, err := os.Stat(outside + "/keep")
	check(t, err)
	if _, err := root.Lstat("real"); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
}

func TestRemoveFolderRefusesAParentReplacedWithALink(t *testing.T) {
	root := tree(t)
	check(t, root.Rename("real", "saved"))
	check(t, root.Symlink("saved", "real"))
	if err := RemoveFolder(root, "real/inner"); !errors.Is(err, ErrSwapped) {
		t.Fatal(err)
	}
	_, err := root.Lstat("saved/inner/file")
	check(t, err)
}

func TestEnterRequiresASingleRealChild(t *testing.T) {
	root := tree(t)
	for _, name := range []string{"", ".", "..", "link", "real/inner", "link/inner", "real/../real"} {
		if dir, err := Enter(root, name); err == nil {
			_ = dir.Close()
			t.Errorf("opened %q", name)
		}
	}
	dir, err := Enter(root, "real")
	check(t, err)
	check(t, dir.Close())
}

func TestWhatTookAnEmptiedFoldersPlaceIsNotDeleted(t *testing.T) {
	root := tree(t)
	check(t, root.Mkdir("empty", 0700))
	check(t, root.Symlink("empty", "replacement"))
	check(t, root.WriteFile("file", []byte("keep"), 0600))
	for _, path := range []string{"file", "replacement"} {
		if err := removeEmpty(root, path); err == nil {
			t.Errorf("removed %q", path)
		}
		_, err := root.Lstat(path)
		check(t, err)
	}
	if target, err := root.Readlink("replacement"); err != nil || target != "empty" {
		t.Fatal(target, err)
	}
	check(t, removeEmpty(root, "empty"))
	if _, err := root.Lstat("empty"); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
}
