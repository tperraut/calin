package manager

import (
	"context"
	"slices"

	"calin/internal/core/store"
	"calin/internal/git"
	"calin/internal/proto"
)

func (m *Manager) SessionPullRequests(ctx context.Context, id string) ([]proto.WorkPullRequest, error) {
	root, err := m.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	children, err := m.descendants(ctx, id)
	if err != nil {
		return nil, err
	}
	tree := append([]proto.Session{root.Session}, children...)
	lists := map[string][]proto.WorkPullRequest{}
	listed := func(repoID string) []proto.WorkPullRequest {
		if _, ok := lists[repoID]; !ok {
			lists[repoID] = m.seenPulls(repoID)
		}
		return lists[repoID]
	}
	var cards []proto.WorkPullRequest
	for _, s := range tree {
		detail := root
		if s.ID != id {
			detail, err = m.Get(ctx, s.ID)
			if err != nil {
				return nil, err
			}
		}
		for _, p := range detail.PullRequests {
			for _, repo := range detail.Repos {
				if repo.ID == p.SessionRepoID {
					entry := recordedEntry(repo.RepoID, p, listed(repo.RepoID))
					addCard(&cards, entry, linkedSession(&s, proto.LinkOriginOpened))
					break
				}
			}
		}
	}
	for _, s := range tree {
		links, err := m.Links(ctx, store.LinkFilter{SessionID: &s.ID, Kind: new(proto.WorkKindPullRequest)})
		if err != nil {
			return nil, err
		}
		for _, link := range links {
			addCard(&cards, linkedEntry(link, listed(link.RepoID)), linkedSession(&s, link.Origin))
		}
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

func recordedEntry(id string, p proto.PullRequest, listed []proto.WorkPullRequest) proto.WorkPullRequest {
	var entry proto.WorkPullRequest
	for _, seen := range listed {
		if seen.Number != p.Number || seen.URL != p.URL {
			continue
		}
		if supersedes(seen, p.State, p.UpdatedAt) {
			return listedEntry(id, seen)
		}
		entry = seen
		entry.Unread = nil
		break
	}
	entry.Title, entry.State, entry.URL, entry.Number = p.Title, p.State, p.URL, p.Number
	entry.Checks, entry.Review, entry.UpdatedAt = p.Checks, p.Review, p.UpdatedAt
	return listedEntry(id, entry)
}

func linkedEntry(link proto.WorkLink, listed []proto.WorkPullRequest) proto.WorkPullRequest {
	for _, seen := range listed {
		if seen.Number == link.Number {
			return listedEntry(link.RepoID, seen)
		}
	}
	return listedEntry(link.RepoID, proto.WorkPullRequest{Number: link.Number, Title: link.Title, State: proto.PullRequestStateOpen, UpdatedAt: link.LinkedAt, URL: link.URL, Branch: link.Branch, Checks: proto.CheckStateNone, Review: proto.ReviewStateNone, Unread: new(true)})
}
