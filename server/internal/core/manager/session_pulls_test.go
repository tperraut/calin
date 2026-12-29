package manager

import (
	"testing"

	"calin/internal/core"
	"calin/internal/proto"
)

func (f *fixture) cards(id string) []proto.WorkPullRequest {
	f.t.Helper()
	cards, err := f.m.SessionPullRequests(f.ctx, id)
	check(f.t, err)
	return cards
}

func TestDescendantPulls(t *testing.T) {
	f := newFixture(t).gitHubTree()
	child := f.dispatch("Child")
	f.recordPull(f.root.id, 1, proto.PullRequestStateOpen)
	f.recordPull(child.id, 2, proto.PullRequestStateOpen)
	root := f.cards(f.root.id)
	equal(t, len(root), 2)
	for i, id := range []string{f.root.id, child.id} {
		equal(t, root[i].Number, uint32(i+1))
		equal(t, len(root[i].Sessions), 1)
		equal(t, root[i].Sessions[0].SessionID, id)
	}
	equal(t, f.cards(child.id), root[1:])
	_, err := f.m.SessionPullRequests(f.ctx, "nobody")
	refused(t, err, core.NotFound, "")
}

func TestCardMerges(t *testing.T) {
	p := listedPull(12, proto.PullRequestStateMerged)
	p.UpdatedAt, p.Author, p.Additions, p.Deletions, p.Checks = 6, new("octocat"), new(uint32(40)), new(uint32(7)), proto.CheckStatePassing
	known := proto.PullRequest{URL: p.URL, Title: "known", Number: 12, State: proto.PullRequestStateOpen, UpdatedAt: 5}
	bare := recordedEntry("api", known, nil)
	equal(t, *bare.Repository, "acme/api")
	equal(t, bare.Additions == nil, true)
	got := recordedEntry("api", known, []proto.WorkPullRequest{p})
	p.RepoID = "api"
	equal(t, got, p)
	known.State = proto.PullRequestStateMerged
	p.State = proto.PullRequestStateOpen
	got = recordedEntry("api", known, []proto.WorkPullRequest{p})
	equal(t, got.State, proto.PullRequestStateMerged)
	equal(t, *got.Additions, uint32(40))
	p.URL += "2"
	equal(t, recordedEntry("api", known, []proto.WorkPullRequest{p}), recordedEntry("api", known, nil))
}

func TestCardSessions(t *testing.T) {
	var cards []proto.WorkPullRequest
	root := proto.LinkedSession{SessionID: "root", Status: proto.SessionStatusQueued, Origin: proto.LinkOriginOpened}
	child := proto.LinkedSession{SessionID: "child", Origin: proto.LinkOriginOpened}
	p := listedPull(12, proto.PullRequestStateOpen)
	p.RepoID = "api"
	addCard(&cards, p, root)
	addCard(&cards, p, child)
	p.RepoID = "web"
	addCard(&cards, p, child)
	p.Number = 3
	addCard(&cards, p, root)
	equal(t, len(cards), 3)
	equal(t, cards[0].Sessions, []proto.LinkedSession{root, child})
	link := proto.WorkLink{RepoID: "api", Number: 12, URL: p.URL, Title: "from link", Origin: proto.LinkOriginUser}
	other := proto.LinkedSession{SessionID: "other", Origin: link.Origin}
	unread := linkedEntry(link, nil)
	equal(t, unread.Unread, new(true))
	equal(t, unread.Title, link.Title)
	equal(t, unread.Checks, proto.CheckStateNone)
	equal(t, unread.Review, proto.ReviewStateNone)
	equal(t, unread.Additions == nil, true)
	equal(t, *unread.Repository, "acme/api")
	addCard(&cards, unread, other)
	equal(t, len(cards), 3)
	equal(t, cards[0].Sessions, []proto.LinkedSession{root, child, other})
	equal(t, cards[0].Unread == nil, true)
	p.Number, p.State, p.Title, p.Sessions = 12, proto.PullRequestStateMerged, "As listed", []proto.LinkedSession{root}
	p.Additions = new(uint32(3))
	cards = nil
	addCard(&cards, linkedEntry(link, []proto.WorkPullRequest{p}), other)
	equal(t, cards[0].RepoID, "api")
	equal(t, cards[0].State, proto.PullRequestStateMerged)
	equal(t, cards[0].Sessions, []proto.LinkedSession{other})
	equal(t, cards[0].Title, p.Title)
	equal(t, cards[0].Additions, p.Additions)
}
