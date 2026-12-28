package secret

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

type syncFailure struct{ bytes.Buffer }

func (*syncFailure) Sync() error { return os.ErrPermission }

func TestTemporaryFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "auth.json")
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte("other"), 0600); err != nil {
		t.Fatal(err)
	}
	f, err := createTemporary(tmp)
	if f != nil {
		f.Close()
	}
	if !errors.Is(err, os.ErrExist) {
		t.Fatalf("an existing temporary file was opened: %v", err)
	}
	if kept, _ := os.ReadFile(tmp); string(kept) != "other" {
		t.Fatalf("the existing file now holds %q", kept)
	}
	var file syncFailure
	if err := writeAndSync(&file, []byte("sync me")); !errors.Is(err, os.ErrPermission) {
		t.Fatalf("a failed sync was not reported: %v", err)
	}
	if file.String() != "sync me" {
		t.Fatalf("wrote %q", file.String())
	}
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	if WriteAtomically(path, []byte("new")) == nil {
		t.Fatal("a file replaced a folder")
	}
	if _, err := os.Stat(tmp); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the temporary file stayed: %v", err)
	}
}
