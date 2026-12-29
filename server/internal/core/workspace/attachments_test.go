package workspace

import (
	"bytes"
	"calin/internal/core"
	"calin/internal/proto"
	"calin/internal/testkit"
	"os"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestMain(m *testing.M) { testkit.Main(m) }

const png = "\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR"

func TestNames(t *testing.T) {
	for s, want := range map[string]string{"report.pdf": "report.pdf", "../../etc/passwd": "passwd", `C:\Users\me\shot 1.png`: "shot 1.png", ".bashrc": "bashrc", "..": "file", "": "file", "  .hidden ": "hidden", "a<b>c|d?.txt": "a_b_c_d_.txt", "naïve résumé.md": "naïve résumé.md", "line\nbreak\x00.txt": "line_break_.txt", "dir/": "file", strings.Repeat("x", 300) + ".tar.gz": strings.Repeat("x", 117) + ".gz", strings.Repeat("y", 300): strings.Repeat("y", 120), strings.Repeat("字", 200) + ".png": strings.Repeat("字", 38) + ".png"} {
		if got := SanitizeName(s); got != want {
			t.Error(s, got)
		}
	}
}
func TestClassify(t *testing.T) {
	for s, want := range map[string]string{png: "image/png", "\xff\xd8\xff\xe0rest": "image/jpeg", "GIF89a....": "image/gif", "GIF87a....": "image/gif", "RIFF\x00\x00\x00\x00WEBPVP8 ": "image/webp", "%PDF-1.7\n": "application/pdf", "fn main() {}\n": textType, "<svg onload=alert(1)>": textType, "<html><script>x</script>": textType} {
		if got, e := Classify([]byte(s)); e != nil || got != want {
			t.Error(s, got, e)
		}
	}
	for _, s := range []string{"", "\x7fELF\x02\x01\x01\x00", "text\x00with nul", "\xc3\x28", "RIFF\x00\x00\x00\x00WAVEfmt\xff"} {
		if _, e := Classify([]byte(s)); !core.IsKind(e, core.Invalid) {
			t.Error(s, e)
		}
	}
}
func TestAttachmentIDs(t *testing.T) {
	var ids core.IDs
	if !IsID(ids.Next()) {
		t.Fatal()
	}
	for _, id := range []string{"", "..", "../x", "01ARZ3NDEKTSV4RRFFQ69G5FA", "01arz3ndektsv4rrffq69g5fav", "01ARZ3NDEKTSV4RRFFQ69G5FA/", "81ARZ3NDEKTSV4RRFFQ69G5FAV"} {
		if IsID(id) {
			t.Error(id)
		}
	}
}
func stage(t *testing.T, s *AttachmentStore, name, data string) proto.Attachment {
	t.Helper()
	v, e := s.Stage(name, []byte(data), time.Now())
	if e != nil {
		t.Fatal(e)
	}
	return v
}
func TestGiveBack(t *testing.T) {
	s := NewAttachmentStore(core.NewHome(t.TempDir()))
	a, b := stage(t, s, "shot.png", png), stage(t, s, "notes.md", "# hi\n")
	sent := []proto.Attachment{a, b}
	if e := s.Take("s1", sent); e != nil {
		t.Fatal(e)
	}
	if e := s.Delete("s1", b.ID); e != nil {
		t.Fatal(e)
	}
	if !slices.Equal(s.GiveBack("s1", sent), sent[:1]) || len(s.List("s1")) != 0 {
		t.Fatal()
	}
	if got, e := s.Staged([]string{a.ID}); e != nil || !slices.Equal(got, sent[:1]) {
		t.Fatal(got, e)
	}
}
func TestStageSendDelete(t *testing.T) {
	s := NewAttachmentStore(core.NewHome(t.TempDir()))
	a, b := stage(t, s, "../shot.png", png), stage(t, s, "notes.md", "# hi\n")
	if a.Name != "shot.png" || a.ContentType != "image/png" || a.Size != uint64(len(png)) {
		t.Fatal(a)
	}
	ids := []string{a.ID, b.ID}
	found, e := s.Staged(ids)
	if e != nil || !slices.Equal(found, []proto.Attachment{a, b}) {
		t.Fatal(found, e)
	}
	if e = s.Take("s1", found); e != nil {
		t.Fatal(e)
	}
	if _, e = s.Staged(ids); e == nil {
		t.Fatal()
	}
	back, path, e := s.Find("s1", a.ID)
	if e != nil || back != a || path != s.Path("s1", a) {
		t.Fatal(back, path, e)
	}
	if raw, e := os.ReadFile(path); e != nil || string(raw) != png {
		t.Error(e)
	}
	if !slices.Equal(s.List("s1"), found) {
		t.Fatal()
	}
	if _, _, e = s.Find("s2", a.ID); !core.IsKind(e, core.Missing) {
		t.Error(e)
	}
	if e = s.Delete("s1", a.ID); e != nil {
		t.Fatal(e)
	}
	for _, id := range []string{a.ID, "../../calin.db"} {
		if _, _, e = s.Find("s1", id); !core.IsKind(e, core.Missing) {
			t.Error(e)
		}
	}
	if !core.IsKind(s.Delete("s1", a.ID), core.Missing) || !slices.Equal(s.List("s1"), found[1:]) {
		t.Fatal()
	}
}
func TestLimits(t *testing.T) {
	s := NewAttachmentStore(core.NewHome(t.TempDir()))
	big := bytes.Repeat([]byte("x"), (20<<20)+1)
	if _, e := s.Stage("big", big, time.Now()); !core.IsKind(e, core.Invalid) {
		t.Error(e)
	}
	var ids []string
	for range 11 {
		ids = append(ids, stage(t, s, "a", "x").ID)
	}
	if _, e := s.Staged(ids); !core.IsKind(e, core.Invalid) || !strings.Contains(e.Error(), "at most 10") {
		t.Error(e)
	}
	if _, e := s.Staged(ids[:2]); e != nil {
		t.Error(e)
	}
	for _, bad := range [][]string{{ids[0], ids[0]}, {"nope"}} {
		if _, e := s.Staged(bad); !core.IsKind(e, core.Invalid) {
			t.Error(e)
		}
	}
	var heavy []string
	for range 3 {
		v, e := s.Stage("b", big[:20<<20], time.Now())
		if e != nil {
			t.Fatal(e)
		}
		heavy = append(heavy, v.ID)
	}
	if _, e := s.Staged(heavy); !core.IsKind(e, core.Invalid) || !strings.Contains(e.Error(), "50 MB") {
		t.Error(e)
	}
}
func TestRoom(t *testing.T) {
	s := NewAttachmentStore(core.NewHome(t.TempDir()))
	s.room = Staged{3, 10}
	a := stage(t, s, "a", "aaaa")
	stage(t, s, "b", "bbbb")
	if s.StagedTotal() != (Staged{2, 8}) {
		t.Fatal()
	}
	if _, e := s.Stage("c", []byte("ccc"), time.Now()); !core.IsKind(e, core.Conflict) || !strings.Contains(e.Error(), "2 uploads wait") || !strings.Contains(e.Error(), "send them") {
		t.Error(e)
	}
	stage(t, s, "c", "c")
	if _, e := s.Stage("d", []byte("d"), time.Now()); !core.IsKind(e, core.Conflict) || s.StagedTotal().Files != 3 {
		t.Error(e)
	}
	if e := s.Unstage(a.ID); e != nil {
		t.Fatal(e)
	}
	stage(t, s, "d", "d")
	if _, e := s.Stage("e", []byte("eeeeeeeee"), time.Now().Add(24*time.Hour+time.Minute)); e != nil || s.StagedTotal() != (Staged{1, 9}) || megabytes(1) != "1 MB" {
		t.Fatal(e)
	}
}
func TestSweep(t *testing.T) {
	s := NewAttachmentStore(core.NewHome(t.TempDir()))
	old, a := stage(t, s, "old", "old"), stage(t, s, "a", "a")
	if s.Unstage(a.ID) != nil || !core.IsKind(s.Unstage(a.ID), core.Missing) || !core.IsKind(s.Unstage(".."), core.Missing) {
		t.Fatal()
	}
	if _, e := s.Stage("new", []byte("new"), time.Now().Add(24*time.Hour+time.Minute)); e != nil {
		t.Fatal(e)
	}
	if _, e := s.Staged([]string{old.ID}); e == nil {
		t.Fatal()
	}
}
func TestUploadRemovalRequiresDirectory(t *testing.T) {
	h := core.NewHome(t.TempDir())
	s := NewAttachmentStore(h)
	if err := os.Mkdir(h.UploadsDir(), 0700); err != nil {
		t.Fatal(err)
	}
	var ids core.IDs
	id := ids.Next()
	path := h.UploadsDir() + "/" + id
	if err := syscall.Mkfifo(path, 0600); err != nil {
		t.Fatal(err)
	}
	s.Sweep(time.Now().Add(25 * time.Hour))
	if err := s.Unstage(id); !core.IsKind(err, core.IO) {
		t.Errorf("unstage: %v", err)
	}
	if _, err := os.Lstat(path); err != nil {
		t.Fatal(err)
	}
}
func TestUploadCleanupRefusesLinks(t *testing.T) {
	h := core.NewHome(t.TempDir())
	s := NewAttachmentStore(h)
	if err := os.Mkdir(h.UploadsDir(), 0700); err != nil {
		t.Fatal(err)
	}
	var ids core.IDs
	id := ids.Next()
	path := h.UploadsDir() + "/" + id
	target := t.TempDir()
	if err := os.Symlink(target, path); err != nil {
		t.Fatal(err)
	}
	if err := s.Unstage(id); !core.IsKind(err, core.IO) {
		t.Errorf("unstage: %v", err)
	}
	s.Sweep(time.Now().Add(25 * time.Hour))
	if got, err := os.Readlink(path); err != nil || got != target {
		t.Fatal(got, err)
	}
}

func TestAttachmentLinks(t *testing.T) {
	h := core.NewHome(t.TempDir())
	s := NewAttachmentStore(h)
	other := t.TempDir()
	if e := os.Symlink(other, h.UploadsDir()); e != nil {
		t.Fatal(e)
	}
	if err := os.Symlink(t.TempDir(), h.SessionsDir()); err != nil {
		t.Fatal(err)
	}
	a, err := s.Stage("a", []byte("a"), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Take("s", []proto.Attachment{a}); err != nil {
		t.Fatal(err)
	}
	if got, _, err := s.Find("s", a.ID); err != nil || got != a {
		t.Fatal(got, err)
	}
	if len(s.GiveBack("s", []proto.Attachment{a})) != 1 || s.StagedTotal().Files != 1 {
		t.Fatal("missing upload")
	}
	if e := os.MkdirAll(h.AttachmentsDir("s"), 0700); e != nil {
		t.Fatal(e)
	}
	id := "01ARZ3NDEKTSV4RRFFQ69G5FAV"
	if e := os.Symlink(other, h.AttachmentsDir("s")+"/"+id); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(other+"/outside", []byte("a"), 0600); e != nil {
		t.Fatal(e)
	}
	if _, _, e := s.Find("s", id); !core.IsKind(e, core.Missing) {
		t.Error(e)
	}
}

func TestTakeRenameFailure(t *testing.T) {
	h := core.NewHome(t.TempDir())
	s := NewAttachmentStore(h)
	a := stage(t, s, "note", "hello")
	if err := os.MkdirAll(h.AttachmentsDir("s"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(h.AttachmentsDir("s")+"/"+a.ID, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.Take("s", []proto.Attachment{a}); !core.IsKind(err, core.Invalid) || s.StagedTotal().Files != 1 {
		t.Fatal(err)
	}
}

func TestConcurrentUploadsShareRoom(t *testing.T) {
	for _, limit := range []int{2, 1} {
		s := NewAttachmentStore(core.NewHome(t.TempDir()))
		s.room.Files = limit
		start := make(chan struct{})
		done := make(chan error, 2)
		for range 2 {
			go func() {
				<-start
				_, err := s.Stage("file", []byte("x"), time.Now())
				done <- err
			}()
		}
		close(start)
		successes := 0
		for range 2 {
			if err := <-done; err == nil {
				successes++
			} else if !core.IsKind(err, core.Conflict) {
				t.Fatal(err)
			}
		}
		if n := s.StagedTotal().Files; n != limit || successes != limit {
			t.Fatal(n, successes)
		}
	}
}
func TestAttachmentLinksBelowRoots(t *testing.T) {
	h := core.NewHome(t.TempDir())
	s := NewAttachmentStore(h)
	a := stage(t, s, "note", "hello")
	if err := os.MkdirAll(h.SessionDir("s"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(t.TempDir(), h.AttachmentsDir("s")); err != nil {
		t.Fatal(err)
	}
	if err := s.Take("s", []proto.Attachment{a}); err == nil {
		t.Fatal("followed attachments link")
	}
	dir := h.UploadsDir() + "/" + a.ID
	target := t.TempDir() + "/target"
	if err := os.Rename(dir, target); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, dir); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Staged([]string{a.ID}); err == nil {
		t.Fatal("followed upload link")
	}
}
