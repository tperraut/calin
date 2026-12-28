package importer

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/json/v2"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"calin/internal/core"
	"calin/internal/core/automations"
	"calin/internal/core/settings"
	"calin/internal/core/store"
	"calin/internal/proto"
)

const id = "01ARZ3NDEKTSV4RRFFQ69G5FAV"
const private = "SHOULD_NEVER_PRINT"

func check(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
func write(t testing.TB, path, value string) {
	t.Helper()
	check(t, os.MkdirAll(filepath.Dir(path), 0700))
	check(t, os.WriteFile(path, []byte(value), 0600))
}
func read(t testing.TB, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	check(t, err)
	return string(b)
}
func missing(t testing.TB, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatalf("expected no %s", path)
	}
}
func homes(t testing.TB) (core.Home, core.Home) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	return core.NewHome(dir + "/.calin"), core.NewHome(dir + "/go")
}
func listing(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	check(t, filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		check(t, err)
		key := strings.TrimPrefix(path, root)
		out[key] = fmt.Sprint(info.Mode(), info.ModTime())
		if info.Mode().IsRegular() {
			out[key] += read(t, path)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			link, err := os.Readlink(path)
			check(t, err)
			out[key] += link
		}
		return nil
	}))
	return out
}
func unchanged(t *testing.T, root string, before map[string]string) {
	t.Helper()
	if !reflect.DeepEqual(before, listing(t, root)) {
		t.Fatal("directory changed", root)
	}
}
func rustSession(t testing.TB) string {
	t.Helper()
	f, err := os.Open("../../proto/testdata/serde.jsonl")
	check(t, err)
	defer f.Close()
	lines := bufio.NewScanner(f)
	for lines.Scan() {
		if !bytes.HasPrefix(lines.Bytes(), []byte(`["Session",`)) {
			continue
		}
		var row []any
		check(t, json.Unmarshal(lines.Bytes(), &row))
		if value, ok := row[2].(string); ok && strings.Contains(value, `"parent_session_id":null`) {
			return value
		}
	}
	check(t, lines.Err())
	t.Fatal("no Rust session fixture")
	return ""
}
func meta(template, key string) string {
	return strings.NewReplacer(`"id":"id"`, `"id":"`+key+`"`, `"root_session_id":"root_session_id"`, `"root_session_id":"`+key+`"`, `"prompt":"prompt"`, `"prompt":"`+private+`"`).Replace(template)
}
func event(key string, n int, body string) string {
	return fmt.Sprintf(`{"id":"%s-%d","session_id":"%s","seq":%d,"ts":45,"body":{%s}}`+"\n", key, n, key, n, body)
}
func running(key string) string { return event(key, 1, `"type":"session_status","status":"running"`) }
func task(t testing.TB, source core.Home) {
	t.Helper()
	write(t, source.MetaPath(id), meta(rustSession(t), id))
	write(t, source.LogPath(id), running(id))
}
func run(t testing.TB, source, target core.Home) Report {
	t.Helper()
	report, err := Run(t.Context(), source, target, Options{})
	check(t, err)
	return report
}
func open(t *testing.T, h core.Home) *store.Store {
	t.Helper()
	s, err := store.Open(h)
	check(t, err)
	t.Cleanup(func() { s.Close() })
	return s
}

func TestRustSessions(t *testing.T) {
	src, dst := homes(t)
	var logs bytes.Buffer
	old := slog.Default()
	t.Cleanup(func() { slog.SetDefault(old) })
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	template := rustSession(t)
	var ids core.IDs
	statuses := []string{"running", "waiting", "shipping", "done", "running"}
	var keys []string
	for i, status := range statuses {
		key := ids.Next()
		keys = append(keys, key)
		data := meta(template, key)
		log := event(key, 1, `"type":"session_status","status":"`+status+`","reason":"limit"`)
		if i == 3 {
			log += event(key, 2, `"type":"session_archived","archived":true`)
		}
		if i == 4 {
			data = strings.Replace(data, `"parent_session_id":null`, `"parent_session_id":"`+keys[0]+`"`, 1)
			data = strings.Replace(data, `"root_session_id":"`+key, `"root_session_id":"`+keys[0], 1)
		}
		write(t, src.MetaPath(key), data)
		write(t, src.LogPath(key), log)
	}
	bad := ids.Next()
	write(t, src.MetaPath(bad), private)
	write(t, src.LogPath(bad), running(bad))
	key := keys[0]
	full := running(key) + event(key, 2, `"type":"future_event"`) + event(key, 3, `"type":"user_message","text":"`+strings.Repeat("x", 3<<20)+`"`)
	write(t, src.LogPath(key), full+"partial")
	for _, file := range []string{"work/artifacts/result", "attachments/a/data", "work/clone/.git/config", "work/artifacts/nested/.git", "work/artifacts/nested/private", "work/briefs/input"} {
		write(t, src.SessionDir(key)+"/"+file, private)
	}
	for _, file := range []string{"calin.db", "calin.db-wal", "calin.db-shm", "calin.lock", "auth.json", "browsers.json", "push-vapid-key.json", "push-subscriptions.json", "uploads/pending", "worktrees/w"} {
		write(t, src.Root()+"/"+file, private)
	}
	check(t, os.Symlink(src.DBPath(), src.ArtifactsDir(key)+"/link"))
	check(t, os.Symlink(src.Root(), src.AttachmentsDir(key)+"/escape"))
	before := listing(t, src.Root())
	r := run(t, src, dst)
	unchanged(t, src.Root(), before)
	if !strings.Contains(r.String(), "2 links") || !strings.Contains(r.String(), "1 git checkout") {
		t.Fatal("missing skip reasons")
	}
	if r.Copied != 5 || r.Skipped != 1 || !strings.Contains(r.String(), "session.json") || strings.Contains(r.String()+logs.String(), private) {
		t.Fatal("missing or unsafe diagnostics")
	}
	missing(t, dst.SessionDir(bad))
	for _, path := range []string{"auth.json", "browsers.json", "push-vapid-key.json", "push-subscriptions.json", "uploads", "worktrees"} {
		missing(t, dst.Root()+"/"+path)
	}
	for _, file := range []string{"work/clone", "work/artifacts/nested", "work/artifacts/link", "attachments/escape", "work/briefs"} {
		missing(t, dst.SessionDir(key)+"/"+file)
	}
	if read(t, dst.ArtifactsDir(key)+"/result") != private || read(t, dst.AttachmentsDir(key)+"/a/data") != private || read(t, dst.LogPath(key)) != full || read(t, dst.MetaPath(key)) != read(t, src.MetaPath(key)) {
		t.Fatal("wrong session files")
	}
	var m store.ImportMark
	check(t, json.Unmarshal([]byte(read(t, dst.ImportedPath(key))), &m))
	if m.Version != 1 || m.Source != src.Root() || m.SourceID != key || m.ImportedAt == 0 || m.Bytes != int64(len(full)) || m.SHA256 != fmt.Sprintf("%x", sha256.Sum256([]byte(full))) {
		t.Fatal("wrong mark")
	}
	s := open(t, dst)
	for i, k := range keys {
		d, err := s.Session(t.Context(), k)
		check(t, err)
		if string(d.Session.Status) != statuses[i] || d.Session.Archived != (i == 3) || d.Session.Imported == nil || !*d.Session.Imported {
			t.Fatal("incorrect state", i)
		}
		if i == 4 && (d.Session.ParentSessionID == nil || *d.Session.ParentSessionID != key) {
			t.Fatal("lost child")
		}
		if i == 0 && d.Session.HeadSeq != 3 {
			t.Fatal("lost log tail")
		}
	}
}

func TestMergeAndRepeat(t *testing.T) {
	src, dst := homes(t)
	task(t, src)
	check(t, os.Symlink(src.Root(), filepath.Join(filepath.Dir(src.Root()), "alias")))
	write(t, src.SettingsPath(), fmt.Sprintf(`{"clone_root":%q,"scan_roots":[%q,%q,"/outside"],"home_pull":true,"project_auto_move":true,"max_parallel":9}`, src.Root()+"/repos", src.Root(), filepath.Dir(src.Root())+"/alias/missing"))
	write(t, src.ReposPath(), `{"version":1,"repos":[{"id":"old","name":"clone","path":"/clone"},{"id":"kept","name":"added","path":"/added"}],"declared":{"decl":"d"},"home":{"/clone":"old"}}`)
	write(t, dst.ReposPath(), `{"version":1,"repos":[{"id":"new","name":"clone","path":"/clone"}],"declared":{"decl":"g"}}`)
	write(t, src.AutomationsPath(), `{"version":1,"automations":[{"id":"a","name":"job","enabled":true,"trigger":{"kind":"issue","repo_id":"old"},"session":{"repos":[{"repo_id":"d"}],"prompt":"test","permission_mode":"autonomous"},"created_at":1}]}`)
	write(t, src.RepoProposalsPath(), `{"proposals":[{"id":"p","repo_id":"old","repo_name":"clone","key":"checks","value":["test"],"reason":"test","session_id":"s","proposed_at":1}]}`)
	before := listing(t, src.Root())
	if run(t, src, dst).Copied != 1 {
		t.Fatal("missing copy")
	}
	unchanged(t, src.Root(), before)
	settingsGo := settings.Load(dst).Get()
	if *settingsGo.CloneRoot != dst.DefaultCloneRoot() || !reflect.DeepEqual(settingsGo.ScanRoots, []string{"/outside"}) || *settingsGo.HomePull || *settingsGo.ProjectAutoMove || *settingsGo.MaxParallel != 9 {
		t.Fatal("unsafe settings")
	}
	a := automations.Load(dst).Get("a")
	if a == nil || a.Enabled || a.Trigger.(*proto.TriggerIssue).RepoID != "new" || a.Session.Repos[0].RepoID != "g" {
		t.Fatal("automation")
	}
	if !strings.Contains(read(t, dst.RepoProposalsPath()), `"repo_id": "new"`) || !strings.Contains(read(t, dst.ReposPath()), `"id": "kept"`) {
		t.Fatal("registry/proposals")
	}
	var m store.ImportMark
	check(t, json.Unmarshal([]byte(read(t, dst.ImportedPath(id))), &m))
	if m.RepoIDs["old"] != "new" || m.RepoIDs["d"] != "g" {
		t.Fatal("missing mappings")
	}
	snapshots := listing(t, dst.SessionDir(id))
	if again := run(t, src, dst); again.Unchanged != 1 || again.Skipped != 0 || strings.Contains(again.String(), id) {
		t.Fatal("expected unchanged", again)
	}
	unchanged(t, dst.SessionDir(id), snapshots)
	write(t, dst.SettingsPath(), `{"max_parallel":2}`)
	s := open(t, dst)
	local, err := s.CreateSession(t.Context(), &store.NewSession{Runner: "mock", PermissionMode: proto.PermissionModeAsk})
	check(t, err)
	check(t, s.Close())
	own := listing(t, dst.SessionDir(local.ID))
	write(t, src.MetaPath(local.ID), meta(rustSession(t), local.ID))
	write(t, src.LogPath(local.ID), running(local.ID))
	more := running(id) + event(id, 2, `"type":"session_status","status":"done"`)
	write(t, src.LogPath(id), more)
	write(t, src.AttachmentsDir(id)+"/new/file", "more")
	r := run(t, src, dst)
	unchanged(t, dst.SessionDir(local.ID), own)
	if r.Updated != 1 || r.Skipped != 1 || read(t, dst.LogPath(id)) != more || read(t, dst.AttachmentsDir(id)+"/new/file") != "more" || *settings.Load(dst).Get().MaxParallel != 2 {
		t.Fatal("incremental import", r)
	}
	write(t, src.LogPath(id), strings.Replace(more, "running", "waiting", 1))
	r, err = Run(t.Context(), src, dst, Options{OverwriteSettings: true})
	check(t, err)
	if !strings.Contains(r.String(), "prefix") || read(t, dst.LogPath(id)) != more || *settings.Load(dst).Get().MaxParallel != 9 {
		t.Fatal("divergence", r)
	}
	write(t, src.LogPath(id), running(id))
	if !strings.Contains(run(t, src, dst).String(), "prefix") {
		t.Fatal("shortened log")
	}
}
