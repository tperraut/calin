package manager

import (
	"context"
	"slices"

	"calin/internal/core/store"
	"calin/internal/git"
	"calin/internal/proto"
)

// pullLinks are every session and every link to a pull request, read once.
type pullLinks struct {
	// sessions are newest first.
	sessions  []proto.Session
	bySession map[string][]proto.WorkLink
}

type linkedPull struct {
	session *proto.Session
	link    proto.WorkLink
}

func (m *Manager) readPullLinks(ctx context.Context) (*pullLinks, error) {
	sessions, err := m.List(ctx)
	if err != nil {
		return nil, err
	}
	links, err := m.Links(ctx, store.LinkFilter{Kind: new(proto.WorkKindPullRequest)})
	if err != nil {
		return nil, err
	}
	read := &pullLinks{sessions: sessions, bySession: map[string][]proto.WorkLink{}}
	for _, link := range links {
		read.bySession[link.SessionID] = append(read.bySession[link.SessionID], link)
	}
	return read, nil
}

func (l *pullLinks) session(id string) *proto.Session {
	at := slices.IndexFunc(l.sessions, func(s proto.Session) bool { return s.ID == id })
	if at < 0 {
		return nil
	}
	return &l.sessions[at]
}

// team is the last event of each session of the task with that root.
func (l *pullLinks) team(rootID string) map[string]uint64 { return teamOf(l.sessions, rootID) }

func teamOf(sessions []proto.Session, rootID string) map[string]uint64 {
	heads := map[string]uint64{}
	for _, s := range sessions {
		if s.RootSessionID == rootID {
			heads[s.ID] = s.HeadSeq
		}
	}
	return heads
}

// of are the links of the session, then those of the sessions below it.
func (l *pullLinks) of(sessionID string) []linkedPull {
	root := l.session(sessionID)
	if root == nil {
		return nil
	}
	var linked []linkedPull
	for _, s := range append([]proto.Session{*root}, sessionsBelow(l.sessions, sessionID)...) {
		for _, link := range l.bySession[s.ID] {
			linked = append(linked, linkedPull{&s, link})
		}
	}
	return linked
}

// seenPullsByRepo is seenPulls that looks at each repo once.
func (m *Manager) seenPullsByRepo() func(repoID string) []proto.WorkPullRequest {
	lists := map[string][]proto.WorkPullRequest{}
	return func(repoID string) []proto.WorkPullRequest {
		if _, ok := lists[repoID]; !ok {
			lists[repoID] = m.seenPulls(repoID)
		}
		return lists[repoID]
	}
}

func (m *Manager) SessionPullRequests(ctx context.Context, id string) ([]proto.WorkPullRequest, error) {
	if _, err := m.Get(ctx, id); err != nil {
		return nil, err
	}
	links, err := m.readPullLinks(ctx)
	if err != nil {
		return nil, err
	}
	seen := m.seenPullsByRepo()
	var cards []proto.WorkPullRequest
	for _, one := range links.of(id) {
		addCard(&cards, linkedEntry(one.link, seen(one.link.RepoID)), linkedSession(one.session, one.link.Origin))
	}
	return cards, nil
}

func linkedSession(s *proto.Session, origin proto.LinkOrigin) proto.LinkedSession {
	return proto.LinkedSession{SessionID: s.ID, Title: s.Title, Status: s.Status, Origin: origin}
}

func addCard(cards *[]proto.WorkPullRequest, entry proto.WorkPullRequest, session proto.LinkedSession) {
	for i := range *cards {
		card := &(*cards)[i]
		if card.RepoID != entry.RepoID || card.Number != entry.Number {
			continue
		}
		if !slices.ContainsFunc(card.Sessions, func(s proto.LinkedSession) bool {
			return s.SessionID == session.SessionID && s.Origin == proto.LinkOriginOpened
		}) {
			card.Sessions = append(card.Sessions, session)
		}
		return
	}
	entry.Sessions = []proto.LinkedSession{session}
	*cards = append(*cards, entry)
}

func listedEntry(id string, p proto.WorkPullRequest) proto.WorkPullRequest {
	p.RepoID = id
	if p.Repository == nil {
		if name := git.RepositoryOf(p.URL); name != "" {
			p.Repository = &name
		}
	}
	return p
}

func linkedEntry(link proto.WorkLink, listed []proto.WorkPullRequest) proto.WorkPullRequest {
	for _, seen := range listed {
		if seen.Number == link.Number {
			return listedEntry(link.RepoID, seen)
		}
	}
	return listedEntry(link.RepoID, proto.WorkPullRequest{Number: link.Number, Title: link.Title, State: proto.PullRequestStateOpen, UpdatedAt: link.LinkedAt, URL: link.URL, Branch: link.Branch, Checks: proto.CheckStateNone, Review: proto.ReviewStateNone, Unread: new(true)})
}
