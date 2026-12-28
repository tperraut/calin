package store

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"calin/internal/core"
	"calin/internal/proto"
)

func TestImportedSessionIsReadOnlyEvenWithAnOpenLog(t *testing.T) {
	s := open(t, t.TempDir())
	id := create(s, "private").ID
	add(s, id, "", status(proto.SessionStatusRunning))
	path := s.home.LogPath(id)
	before := must(os.ReadFile(path))
	mark := filepath.Join(s.home.SessionDir(id), "imported.json")
	check(t, os.WriteFile(mark, []byte(`{"version":1}`), 0600))
	for range 2 {
		_, err := s.Append(ctx, id, EventDraft{Body: status(proto.SessionStatusDone)})
		wantKind(t, err, core.Conflict)
		same(t, must(os.ReadFile(path)), before)
		s = rebuilt(t, s)
		if !strings.Contains(wire(must(s.Session(ctx, id)).Session), `"imported":true`) {
			t.Fatal("missing import flag after rebuild")
		}
	}
	local := create(s, "local")
	add(s, local.ID, "", status(proto.SessionStatusRunning))
	if strings.Contains(wire(must(s.Session(ctx, local.ID)).Session), "imported") {
		t.Fatal("ordinary session has an import flag")
	}
}

func TestStoreNeverRepairsAnImportedLog(t *testing.T) {
	s := open(t, t.TempDir())
	id := create(s, "private").ID
	check(t, s.Close())
	check(t, os.WriteFile(filepath.Join(s.home.SessionDir(id), "imported.json"), []byte("{}"), 0600))
	check(t, os.WriteFile(s.home.LogPath(id), []byte("torn"), 0600))
	open(t, s.home.Root())
	same(t, string(must(os.ReadFile(s.home.LogPath(id)))), "torn")
}

func TestRepoIDsFollowTheImportMarkAcrossRebuilds(t *testing.T) {
	s := open(t, t.TempDir())
	req := newSession("secret")
	req.Repos = []proto.AttachRepoRequest{{RepoID: "old"}}
	req.Branches = map[string]string{"old": "topic"}
	req.Issue = &proto.IssueRef{RepoID: "old", Number: 12}
	id := must(s.CreateSession(ctx, req)).ID
	add(s, id, "", &proto.EventRepoAttached{Repo: proto.SessionRepo{ID: "attachment", RepoID: "old", SessionID: id, Mode: proto.RepoModeWrite, Branch: new("topic")}})
	add(s, id, "", status(proto.SessionStatusRunning))
	add(s, id, "", &proto.EventWorkLinked{Link: proto.WorkLink{RepoID: "old", SessionID: id, Number: 5, Kind: proto.WorkKindIssue, Origin: proto.LinkOriginStartedFrom}})
	check(t, s.Close())
	check(t, os.WriteFile(filepath.Join(s.home.SessionDir(id), "imported.json"), []byte(`{"version":1,"repo_ids":{"old":"new"}}`), 0600))
	s = rebuilt(t, s)
	for range 2 {
		detail := must(s.Session(ctx, id))
		if detail.Repos[0].RepoID != "new" || detail.Repos[0].ID != "attachment" || detail.Session.Issue.RepoID != "new" || detail.Links[0].RepoID != "new" {
			t.Fatal("unmapped detail")
		}
		setup := must(s.Setup(ctx, id))
		if setup.Repos[0].RepoID != "new" || setup.Branches["new"] != "topic" {
			t.Fatal("unmapped setup")
		}
		list := must(s.Sessions(ctx))
		if list[0].AttachedRepos[0].RepoID != "new" || *list[0].Attention != proto.AttentionDone {
			t.Fatal("unmapped or active session")
		}
		if must(s.RepoInUse(ctx, "new")) {
			t.Fatal("imported task holds repo")
		}
		for _, full := range []bool{false, true} {
			got := wire(must(s.Conversation(ctx, id, full)))
			if !strings.Contains(got, `"repo_id":"new"`) || strings.Contains(got, `"repo_id":"old"`) {
				t.Fatal("unmapped conversation")
			}
		}
		check(t, s.FoldLog(id, 3, func(e *proto.Event) {
			if strings.Contains(wire(e), `"repo_id":"old"`) {
				t.Fatal("unmapped event")
			}
		}))
		s = reopen(t, s)
	}
}

func TestCopyLogDoesNotPublishIncompleteOrInvalidLines(t *testing.T) {
	s := open(t, t.TempDir())
	id := create(s, "private").ID
	if !ValidMeta(must(os.ReadFile(s.home.MetaPath(id))), id) {
		t.Fatal("bad metadata")
	}
	event := wire(add(s, id, "", status(proto.SessionStatusRunning)))
	var buf strings.Builder
	n, err := CopyLog(ctx, id, &buf, strings.NewReader(event+"\n"+event))
	check(t, err)
	if n != int64(len(event)+1) || buf.String() != event+"\n" {
		t.Fatal("torn event")
	}
	_, err = CopyLog(ctx, id, &buf, strings.NewReader("unknown\n"))
	wantKind(t, err, core.Corrupt)
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	_, err = CopyLog(canceled, id, &buf, strings.NewReader(event+"\n"))
	if !errors.Is(err, context.Canceled) {
		t.Fatal("ignored cancellation")
	}
}
