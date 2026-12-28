package workspace

import (
	"bytes"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"

	"calin/internal/core"
	"calin/internal/files"
	"calin/internal/git"
	"calin/internal/proto"
	"calin/internal/text"
	"golang.org/x/sys/unix"
)

const (
	MaxAttachmentBytes = 20 << 20
	MaxMessageBytes    = 50 << 20
	MaxMessageFiles    = 10
	MaxStagedBytes     = 4 * MaxMessageBytes
	MaxStagedFiles     = 4 * MaxMessageFiles
	textType           = "text/plain; charset=utf-8"
)

func megabytes(n uint64) string { return fmt.Sprintf("%d MB", (n+(1<<20)-1)>>20) }

func SanitizeName(raw string) string {
	name := strings.Map(func(c rune) rune {
		if unicode.IsLetter(c) || unicode.IsNumber(c) || unicode.Is(unicode.Other_Alphabetic, c) || strings.ContainsRune(" ._-+(),@", c) {
			return c
		}
		return '_'
	}, raw[strings.LastIndexAny(raw, "/\\")+1:])
	name = strings.TrimRight(strings.TrimLeft(name, ". "), " ")
	if name == "" {
		return "file"
	}
	if len(name) <= 120 {
		return name
	}
	ext := filepath.Ext(name)
	if len(ext) > 16 {
		ext = ""
	}
	i := 120 - len(ext)
	for !utf8.RuneStart(name[i]) {
		i--
	}
	return strings.TrimRight(name[:i], " ") + ext
}
func SignatureType(b []byte) string {
	for _, r := range [][2]string{{"\x89PNG\r\n\x1a\n", "image/png"}, {"\xff\xd8\xff", "image/jpeg"}, {"GIF87a", "image/gif"}, {"GIF89a", "image/gif"}, {"%PDF-", "application/pdf"}} {
		if bytes.HasPrefix(b, []byte(r[0])) {
			return r[1]
		}
	}
	if len(b) >= 12 && string(b[:4]) == "RIFF" && string(b[8:12]) == "WEBP" {
		return "image/webp"
	}
	return ""
}
func Classify(b []byte) (string, error) {
	if len(b) == 0 {
		return "", core.Errorf(core.Invalid, "the file is empty")
	}
	if t := SignatureType(b); t != "" {
		return t, nil
	}
	if utf8.Valid(b) && !bytes.Contains(b, []byte{0}) {
		return textType, nil
	}
	return "", core.Errorf(core.Invalid, "this file cannot be attached: only images (PNG, JPEG, GIF, WebP), PDF files and text files can be attached")
}
func IsID(id string) bool     { return core.IsULID(id) && id[0] <= '7' && id == strings.ToUpper(id) }
func missing(id string) error { return core.Errorf(core.Missing, "unknown attachment %s", id) }
func reupload(id string) error {
	return core.Errorf(core.Invalid, "unknown attachment %s: upload it again", id)
}

type Staged struct {
	Files int
	Bytes uint64
}
type AttachmentStore struct {
	home    core.Home
	staging sync.Mutex
	room    Staged
	ids     core.IDs
}

func NewAttachmentStore(home core.Home) *AttachmentStore {
	return &AttachmentStore{home: home, room: Staged{MaxStagedFiles, MaxStagedBytes}}
}
func (s *AttachmentStore) StagedTotal() Staged {
	var total Staged
	for _, a := range s.list(s.home.UploadsDir()) {
		total.Files++
		total.Bytes += a.Size
	}
	return total
}

func (s *AttachmentStore) open(dir string, create bool) (*os.Root, string, error) {
	base := s.home.SessionsDir()
	if dir == s.home.UploadsDir() || strings.HasPrefix(dir, s.home.UploadsDir()+"/") {
		base = s.home.UploadsDir()
	}
	rel, err := filepath.Rel(base, dir)
	if err != nil || !filepath.IsLocal(rel) {
		return nil, "", core.Errorf(core.Invalid, "invalid attachment directory")
	}
	if create {
		if err := os.MkdirAll(base, 0777); err != nil {
			return nil, "", core.Storage(err)
		}
	}
	base, err = files.Canonicalize(base)
	if err != nil {
		return nil, "", core.Storage(err)
	}
	path, err := git.ResolvePath(base, rel)
	if err != nil {
		return nil, "", core.GitFailure(err)
	}
	if path != filepath.Join(base, rel) {
		return nil, "", core.Errorf(core.Invalid, "invalid attachment directory")
	}
	root, err := os.OpenRoot(base)
	if err != nil {
		return nil, "", core.Storage(err)
	}
	if create {
		err = root.MkdirAll(rel, 0777)
	}
	if err != nil {
		root.Close()
		return nil, "", core.Storage(err)
	}
	return root, rel, nil
}
func (s *AttachmentStore) Stage(raw string, data []byte, now time.Time) (proto.Attachment, error) {
	if len(data) > MaxAttachmentBytes {
		return proto.Attachment{}, core.Errorf(core.Invalid, "a file can be at most 20 MB")
	}
	typ, err := Classify(data)
	if err != nil {
		return proto.Attachment{}, err
	}
	s.staging.Lock()
	defer s.staging.Unlock()
	s.Sweep(now)
	n := s.StagedTotal()
	size := uint64(len(data))
	if n.Files >= s.room.Files || n.Bytes > s.room.Bytes || size > s.room.Bytes-n.Bytes {
		return proto.Attachment{}, core.Errorf(core.Conflict, "%d uploads wait to be sent (%s), and at most %d files and %s wait at once: send them or remove some first", n.Files, megabytes(n.Bytes), s.room.Files, megabytes(s.room.Bytes))
	}
	a := proto.Attachment{ID: s.ids.Next(), Name: SanitizeName(raw), ContentType: typ, Size: size}
	root, dir, err := s.open(s.home.UploadsDir(), true)
	if err != nil {
		return proto.Attachment{}, err
	}
	defer root.Close()
	folder := filepath.Join(dir, a.ID)
	if err := root.Mkdir(folder, 0777); err != nil {
		return proto.Attachment{}, core.Storage(err)
	}
	file, err := root.OpenFile(filepath.Join(folder, a.Name), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0666)
	if err != nil {
		return proto.Attachment{}, core.Storage(err)
	}
	_, err = file.Write(data)
	file.Close()
	if err != nil {
		return proto.Attachment{}, core.Storage(err)
	}
	return a, nil
}
func (s *AttachmentStore) Sweep(now time.Time) {
	root, dir, err := s.open(s.home.UploadsDir(), false)
	if err != nil {
		return
	}
	defer root.Close()
	entries, _ := fs.ReadDir(root.FS(), dir)
	for _, entry := range entries {
		if meta, e := entry.Info(); e == nil && now.Sub(meta.ModTime()) > 24*time.Hour {
			_ = files.RemoveFolder(root, filepath.Join(dir, entry.Name()))
		}
	}
}
func (s *AttachmentStore) Unstage(id string) error {
	if !IsID(id) {
		return missing(id)
	}
	root, dir, err := s.open(s.home.UploadsDir(), false)
	if err != nil {
		return missing(id)
	}
	defer root.Close()
	err = files.RemoveFolder(root, filepath.Join(dir, id))
	if os.IsNotExist(err) {
		return missing(id)
	}
	return core.Storage(err)
}
func (s *AttachmentStore) Staged(ids []string) ([]proto.Attachment, error) {
	if len(ids) > MaxMessageFiles {
		return nil, core.Errorf(core.Invalid, "a message can carry at most 10 files")
	}
	var found []proto.Attachment
	var total uint64
	seen := map[string]bool{}
	for _, id := range ids {
		if seen[id] {
			return nil, core.Errorf(core.Invalid, "attachment %s is named twice", id)
		}
		seen[id] = true
		a, _, err := s.readOne(s.home.UploadsDir(), id)
		if err != nil {
			return nil, reupload(id)
		}
		found = append(found, a)
		total += a.Size
	}
	if total > MaxMessageBytes {
		return nil, core.Errorf(core.Invalid, "the files of one message can weigh at most 50 MB together")
	}
	return found, nil
}
func validSession(id string) bool {
	return filepath.IsLocal(id) && filepath.Base(id) == id && id != "." && !strings.EqualFold(id, ".git")
}
func (s *AttachmentStore) move(session, id string, back bool) error {
	if !IsID(id) || !validSession(session) {
		return reupload(id)
	}
	from, to := s.home.UploadsDir(), s.home.AttachmentsDir(session)
	if back {
		from, to = to, from
	}
	root, dest, e := s.open(to, true)
	if e != nil {
		return e
	}
	defer root.Close()
	source, rel, e := s.open(from, false)
	if e != nil {
		return reupload(id)
	}
	defer source.Close()
	dir := filepath.Join(rel, id)
	if info, err := source.Lstat(dir); err != nil || !info.IsDir() {
		return reupload(id)
	}
	src, e := source.Open(rel)
	if e != nil {
		return reupload(id)
	}
	defer src.Close()
	dst, e := root.Open(dest)
	if e != nil {
		return reupload(id)
	}
	defer dst.Close()
	if e := unix.Renameat(int(src.Fd()), id, int(dst.Fd()), id); e != nil {
		return reupload(id)
	}
	return nil
}
func (s *AttachmentStore) Take(session string, files []proto.Attachment) error {
	for _, f := range files {
		if e := s.move(session, f.ID, false); e != nil {
			return e
		}
	}
	return nil
}
func (s *AttachmentStore) GiveBack(session string, files []proto.Attachment) []proto.Attachment {
	var found []proto.Attachment
	for _, f := range files {
		if s.move(session, f.ID, true) == nil {
			found = append(found, f)
		}
	}
	return found
}
func (s *AttachmentStore) Path(session string, a proto.Attachment) string {
	if !validSession(session) || !IsID(a.ID) || !filepath.IsLocal(a.Name) || filepath.Base(a.Name) != a.Name || a.Name == "." {
		return ""
	}
	return filepath.Join(s.home.AttachmentsDir(session), a.ID, a.Name)
}
func (s *AttachmentStore) Find(session, id string) (proto.Attachment, string, error) {
	if !validSession(session) {
		return proto.Attachment{}, "", missing(id)
	}
	return s.readOne(s.home.AttachmentsDir(session), id)
}
func (s *AttachmentStore) Delete(session, id string) error {
	if _, _, e := s.Find(session, id); e != nil {
		return e
	}
	root, dir, e := s.open(s.home.AttachmentsDir(session), false)
	if e != nil {
		return e
	}
	defer root.Close()
	return core.Storage(files.RemoveFolder(root, filepath.Join(dir, id)))
}
func (s *AttachmentStore) List(session string) []proto.Attachment {
	if !validSession(session) {
		return nil
	}
	return s.list(s.home.AttachmentsDir(session))
}
func (s *AttachmentStore) list(path string) []proto.Attachment {
	root, dir, e := s.open(path, false)
	if e != nil {
		return nil
	}
	defer root.Close()
	entries, _ := fs.ReadDir(root.FS(), dir)
	var result []proto.Attachment
	for _, f := range entries {
		if a, _, e := s.readOne(path, f.Name()); e == nil {
			result = append(result, a)
		}
	}
	return result
}
func (s *AttachmentStore) readOne(base, id string) (proto.Attachment, string, error) {
	if !IsID(id) {
		return proto.Attachment{}, "", missing(id)
	}
	path := filepath.Join(base, id)
	root, dir, err := s.open(path, false)
	if err != nil {
		return proto.Attachment{}, "", missing(id)
	}
	defer root.Close()
	entries, _ := fs.ReadDir(root.FS(), dir)
	for _, entry := range entries {
		if !entry.Type().IsRegular() {
			continue
		}
		f, err := root.OpenFile(filepath.Join(dir, entry.Name()), os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
		if err != nil {
			return proto.Attachment{}, "", core.Storage(err)
		}
		defer f.Close()
		info, err := f.Stat()
		if err != nil {
			return proto.Attachment{}, "", core.Storage(err)
		}
		if !info.Mode().IsRegular() {
			continue
		}
		head, err := io.ReadAll(io.LimitReader(f, 16))
		if err != nil {
			return proto.Attachment{}, "", core.Storage(err)
		}
		typ := SignatureType(head)
		if typ == "" {
			typ = textType
		}
		return proto.Attachment{ID: id, Name: text.Lossy([]byte(entry.Name())), ContentType: typ, Size: uint64(info.Size())}, filepath.Join(path, entry.Name()), nil
	}
	return proto.Attachment{}, "", missing(id)
}
