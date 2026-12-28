package repos

import (
	"calin/internal/core"
	"calin/internal/proto"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestFolders(t *testing.T) {
	r := t.TempDir()
	for _, s := range []string{"b-clone/.git", "A-plain", ".hidden", "elsewhere"} {
		must(t, os.MkdirAll(r+"/"+s, 0700))
	}
	write(t, r+"/secret.txt", "never listed")
	must(t, os.Symlink(r+"/elsewhere", r+"/link"))
	must(t, os.Symlink(r+"/secret.txt", r+"/file-link"))
	v, e := ListFolders(&r, false)
	must(t, e)
	if v.Path != r || *v.Parent != filepath.Dir(r) || v.Git || v.Truncated || !slices.Equal(v.Folders, []proto.FolderEntry{{Name: "A-plain"}, {Name: "b-clone", Git: true}, {Name: "elsewhere"}, {Name: "link"}}) {
		t.Fatal(v)
	}
	v, e = ListFolders(&r, true)
	must(t, e)
	if v.Folders[0].Name != ".hidden" {
		t.Fatal(v)
	}
}
func TestResolved(t *testing.T) {
	r := t.TempDir()
	must(t, os.MkdirAll(r+"/a/b", 0700))
	must(t, os.Symlink(r+"/a/b", r+"/link"))
	v, e := ListFolders(new(r+"/link/.."), false)
	must(t, e)
	if v.Path != r+"/a" || !slices.Equal(v.Folders, []proto.FolderEntry{{Name: "b"}}) {
		t.Fatal(v)
	}
	write(t, r+"/f", "x")
	for p, want := range map[string]core.ErrorKind{"relative/x": core.Invalid, r + "/none": core.Missing, r + "/f": core.Invalid} {
		if _, e := ListFolders(&p, false); !core.IsKind(e, want) {
			t.Fatal(p, e)
		}
	}
}
func TestRootAndHome(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	v, e := ListFolders(new("/"), false)
	must(t, e)
	if v.Path != "/" || v.Parent != nil {
		t.Fatal(v)
	}
	v, e = ListFolders(nil, false)
	must(t, e)
	if v.Path != v.Home || v.Path != os.Getenv("HOME") {
		t.Fatal(v)
	}
}
func TestFolderLimit(t *testing.T) {
	dir := t.TempDir()
	for i := 1; i <= 1000; i++ {
		must(t, os.Mkdir(fmt.Sprintf("%s/%04d", dir, i), 0700))
	}
	v, err := ListFolders(&dir, false)
	must(t, err)
	if v.Truncated || len(v.Folders) != 1000 {
		t.Fatal(v.Truncated, len(v.Folders))
	}
	must(t, os.Mkdir(dir+"/0000", 0700))
	v, err = ListFolders(&dir, false)
	must(t, err)
	if !v.Truncated || len(v.Folders) != 1000 || v.Folders[999].Name != "0999" {
		t.Fatal(v.Truncated, len(v.Folders))
	}
}
