package core

import (
	"bytes"
	"calin/internal/proto"
	"calin/internal/testkit"
	"encoding/json/v2"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"syscall"
	"testing"
)

func TestMain(m *testing.M) { testkit.Main(m) }
func TestJSONFilesKeepTheirForm(t *testing.T) {
	for file, data := range map[string]any{
		"title": []string{DefaultTitle("  Fix the bug  \nmore"), DefaultTitle(strings.Repeat("é", 90)), Excerpt(strings.Repeat("é", 90))},
		"repo_proposals": struct {
			Proposals []proto.RepoProposal `json:"proposals"`
		}{[]proto.RepoProposal{{ID: "a", RepoID: "r1", RepoName: "api", Key: proto.RepoCommandKeyChecks, Value: []string{"make test && make build"}, Reason: "é", SessionID: "s", ProposedAt: 123}}},
	} {
		path := filepath.Join(t.TempDir(), "sub", file+".json")
		if err := WriteJSON(path, data); err != nil {
			t.Fatal(err)
		}
		want, err := os.ReadFile("testdata/" + file + ".json")
		if err != nil {
			t.Fatal(err)
		}
		if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, want) {
			t.Errorf("%s: %v\n%s", file, err, got)
		}
		back := reflect.New(reflect.TypeOf(data))
		if err := json.Unmarshal(want, back.Interface()); err != nil || !reflect.DeepEqual(back.Elem().Interface(), data) {
			t.Errorf("%s: %v %v", file, err, back)
		}
	}
}
func TestFailedRenameCleansUpTemporaryFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	if err := WriteJSON(path, proto.Settings{}); !IsKind(err, IO) {
		t.Fatal(err)
	}
	if _, err := os.Stat(path + ".tmp"); !os.IsNotExist(err) {
		t.Fatal(err)
	}
}

// refuseSync makes path a file that takes writes and fails to sync. written is what it took.
func refuseSync(t *testing.T, path string) (written func() string) {
	t.Helper()
	var reader *os.File
	closeWriter := func() error { return nil }
	if runtime.GOOS == "darwin" {
		// macOS syncs a pipe without an error, and a socket not at all.
		ends, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM, 0)
		if err != nil {
			t.Fatal(err)
		}
		writer := os.NewFile(uintptr(ends[0]), "writer")
		t.Cleanup(func() { writer.Close() })
		closeWriter, reader = writer.Close, os.NewFile(uintptr(ends[1]), "reader")
		if err := os.Symlink(fmt.Sprintf("/dev/fd/%d", ends[0]), path); err != nil {
			t.Fatal(err)
		}
	} else {
		if err := syscall.Mkfifo(path, 0600); err != nil {
			t.Fatal(err)
		}
		var err error
		if reader, err = os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() { reader.Close() })
	return func() string {
		t.Helper()
		if err := closeWriter(); err != nil {
			t.Fatal(err)
		}
		got, err := io.ReadAll(reader)
		if err != nil {
			t.Fatal(err)
		}
		return string(got)
	}
}

func TestWriteJSONReplacesAfterSync(t *testing.T) {
	path := t.TempDir() + "/settings"
	if err := os.WriteFile(path, []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(path, path+".old"); err != nil {
		t.Fatal(err)
	}
	tmp := path + ".tmp"
	written := refuseSync(t, tmp)
	if err := WriteJSON(path, 42); !IsKind(err, IO) {
		t.Fatal(err)
	}
	if got := written(); got != "42\n" {
		t.Fatal(got)
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != "old" {
		t.Fatal(string(got), err)
	}
	if err := WriteJSON(path, 42); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(path + ".old"); err != nil || string(got) != "old" {
		t.Fatal(string(got), err)
	}
}
func TestCheckObjectRejectsNull(t *testing.T) {
	for _, src := range []string{`{"id":null}`, `{"id":1,"runs":null}`} {
		if CheckObject([]byte(src), []string{"id"}, "runs") == nil {
			t.Fatal(src)
		}
	}
}
