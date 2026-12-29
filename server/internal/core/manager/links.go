package manager

import (
	"context"
	"fmt"
	"log/slog"
	"strings"

	"calin/internal/core"
	"calin/internal/core/store"
	"calin/internal/git"
	"calin/internal/proto"
)

type ReviewTarget struct {
	URL    string `json:"url,omitempty"`
	Repo   string `json:"repo,omitempty"`
	Number uint32 `json:"number,omitempty"`
}

type seenPullRequest struct {
	repoID             string
	number             uint32
	url, title, branch string
}

func (m *Manager) Links(ctx context.Context, filter store.LinkFilter) ([]proto.WorkLink, error) {
	return m.store.Links(ctx, filter)
}

func (m *Manager) Link(ctx context.Context, id string, item proto.WorkRef) (proto.WorkLink, error) {
	if _, err := m.Get(ctx, id); err != nil {
		return proto.WorkLink{}, err
	}
	return m.linkItem(ctx, id, item, nil)
}

func (m *Manager) AgentLinkPullRequest(ctx context.Context, agent core.AgentRef, target ReviewTarget) (proto.WorkLink, error) {
	if _, err := m.rootSession(ctx, agent, "links pull requests for review"); err != nil {
		return proto.WorkLink{}, err
	}
	if err := m.refuseImported(agent.SessionID); err != nil {
		return proto.WorkLink{}, err
	}
	if !m.tokens.IsLive(agent) {
		return proto.WorkLink{}, conflict("the lead is no longer running")
	}
	name, number := target.Repo, target.Number
	if target.URL != "" || target == (ReviewTarget{}) {
		kind, slug, n, ok := git.ParseWorkURL(strings.TrimSpace(target.URL))
		if !ok || kind != proto.WorkKindPullRequest || name != "" || number != 0 {
			return proto.WorkLink{}, invalid("Use https://github.com/owner/repo/pull/number for the pull request URL.")
		}
		name, number = slug, n
	}
	name = strings.TrimSpace(name)
	if number == 0 || name == "" {
		return proto.WorkLink{}, invalid("expected a repo and a positive pull request number")
	}
	var repoID string
	if strings.Contains(name, "/") {
		repo, err := m.issueRepo(name)
		if err != nil {
			return proto.WorkLink{}, err
		}
		repoID = repo.ID
	} else {
		repo, err := m.repoNamed(name)
		if err != nil {
			return proto.WorkLink{}, err
		}
		repoID = repo.ID
	}
	return m.linkItem(ctx, agent.SessionID, proto.WorkRef{RepoID: repoID, Kind: proto.WorkKindPullRequest, Number: number}, &agent.AgentID)
}

func (m *Manager) linkItem(ctx context.Context, id string, item proto.WorkRef, agent *string) (proto.WorkLink, error) {
	if err := m.refuseImported(id); err != nil {
		return proto.WorkLink{}, err
	}
	existing := func(before *proto.WorkLink) (proto.WorkLink, error) {
		if agent != nil {
			return *before, nil
		}
		return proto.WorkLink{}, conflict("the session is already linked to %s", itemWords(item))
	}
	if before, err := m.linked(ctx, id, item); err != nil {
		return proto.WorkLink{}, err
	} else if before != nil {
		return existing(before)
	}
	url, title, err := m.describeItem(ctx, item)
	if core.IsKind(err, core.Missing) {
		return proto.WorkLink{}, invalid("%s", err)
	}
	if err != nil {
		return proto.WorkLink{}, err
	}
	link := proto.WorkLink{SessionID: id, RepoID: item.RepoID, Kind: item.Kind, Number: item.Number, URL: url, Title: title, Origin: proto.LinkOriginUser, LinkedAt: nowMS()}
	before, err := m.recordLink(ctx, link, agent, nil)
	if before != nil {
		return existing(before)
	}
	return link, err
}

func (m *Manager) linked(ctx context.Context, id string, item proto.WorkRef) (*proto.WorkLink, error) {
	links, err := m.Links(ctx, store.LinkFilter{SessionID: &id, RepoID: &item.RepoID, Kind: &item.Kind, Number: &item.Number})
	if err != nil || len(links) == 0 {
		return nil, err
	}
	return &links[0], nil
}

// recordLink never waits for the session's driver: a setup can hold that one for minutes.
func (m *Manager) recordLink(ctx context.Context, link proto.WorkLink, agent, cause *string) (*proto.WorkLink, error) {
	if err := m.refuseImported(link.SessionID); err != nil {
		return nil, err
	}
	return m.linkOnce(ctx, link, func(body proto.EventBody) error {
		_, err := m.store.Append(ctx, link.SessionID, byAgent(agent, body, cause))
		return err
	})
}

func (m *Manager) linkOnce(ctx context.Context, link proto.WorkLink, record func(proto.EventBody) error) (*proto.WorkLink, error) {
	m.links.Lock()
	defer m.links.Unlock()
	before, err := m.linked(ctx, link.SessionID, proto.WorkRef{RepoID: link.RepoID, Kind: link.Kind, Number: link.Number})
	if err == nil && before == nil {
		err = record(&proto.EventWorkLinked{Link: link})
	}
	return before, err
}

func (m *Manager) Unlink(ctx context.Context, id string, item proto.WorkRef) error {
	if _, err := m.Get(ctx, id); err != nil {
		return err
	}
	if err := m.refuseImported(id); err != nil {
		return err
	}
	m.links.Lock()
	defer m.links.Unlock()
	link, err := m.linked(ctx, id, item)
	if err != nil {
		return err
	}
	if link == nil {
		return missing("the session is not linked to %s", itemWords(item))
	}
	if link.Origin != proto.LinkOriginUser && link.Origin != proto.LinkOriginBranch {
		return conflict("%s is where the session comes from or what it delivered, and stays linked", itemWords(item))
	}
	_, err = m.store.Append(ctx, id, byCalin(&proto.EventWorkUnlinked{Item: item}, nil))
	return err
}

func (m *Manager) linkByBranch(ctx context.Context, seen seenPullRequest) (int, error) {
	ids, err := m.store.SessionsOnBranch(ctx, seen.repoID, seen.branch)
	if err != nil {
		return 0, err
	}
	made := 0
	for _, id := range ids {
		imported, err := m.isImported(id)
		if err != nil {
			return made, err
		}
		if imported {
			continue
		}
		link := proto.WorkLink{SessionID: id, RepoID: seen.repoID, Kind: proto.WorkKindPullRequest, Number: seen.number, URL: seen.url, Title: seen.title, Origin: proto.LinkOriginBranch, Branch: &seen.branch, LinkedAt: nowMS()}
		before, err := m.recordLink(ctx, link, nil, nil)
		if err != nil {
			return made, err
		}
		if before == nil {
			made++
		}
	}
	return made, nil
}

func (m *Manager) linkSeen(ctx context.Context, seen seenPullRequest) {
	if _, err := m.linkByBranch(ctx, seen); err != nil {
		slog.Warn("could not link the pull request to its sessions", "repo", seen.repoID, "number", seen.number, "err", err)
	}
}

func (d *driver) createdLinks(event *proto.Event, item *proto.Item) error {
	tool, ok := item.Content.(*proto.ContentTool)
	if !ok || tool.ToolKind != proto.ToolKindExecute || tool.Output == nil || item.Status != proto.ItemStatusCompleted {
		return nil
	}
	created := git.CreatedByCommand(orEmpty(toolText(tool, "command")), *tool.Output)
	if len(created) == 0 {
		return nil
	}
	slugs := d.m.catalogSlugs()
	for _, one := range created {
		repoID, ok := slugs[core.LowerASCII(one.Repository)]
		if !ok {
			continue
		}
		title := fmt.Sprintf("#%d", one.Number)
		if one.Title != nil {
			title = *one.Title
		}
		link := proto.WorkLink{SessionID: d.id, RepoID: repoID, Kind: one.Kind, Number: one.Number, URL: one.URL, Title: title, Origin: proto.LinkOriginOpened, LinkedAt: nowMS()}
		if _, err := d.m.linkOnce(d.ctx, link, func(body proto.EventBody) error {
			_, err := d.append(byAgent(event.AgentID, body, &event.ID))
			return err
		}); err != nil {
			return err
		}
	}
	return nil
}

func (m *Manager) catalogSlugs() map[string]string {
	slugs := map[string]string{}
	for _, repo := range m.repos.List() {
		if slug := repoSlug(repo); slug != "" {
			slugs[slug] = repo.ID
		}
	}
	return slugs
}

func (m *Manager) describeItem(ctx context.Context, item proto.WorkRef) (string, string, error) {
	switch item.Kind {
	case proto.WorkKindIssue:
		detail, err := m.issue(ctx, item.RepoID, item.Number)
		if err != nil {
			return "", "", err
		}
		return detail.Issue.URL, detail.Issue.Title, nil
	case proto.WorkKindPullRequest:
		detail, err := m.pullRequestItem(ctx, item.RepoID, item.Number)
		if err != nil {
			return "", "", err
		}
		return detail.URL, detail.Title, nil
	}
	return "", "", invalid("unknown kind of work")
}

func itemWords(item proto.WorkRef) string {
	word := "issue"
	if item.Kind == proto.WorkKindPullRequest {
		word = "pull request"
	}
	return fmt.Sprintf("%s #%d", word, item.Number)
}
