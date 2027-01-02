package manager

import (
	"context"
	"encoding/json/v2"
	"errors"
	"os"
	"slices"
	"strings"
	"unicode/utf8"

	"calin/internal/core"
	"calin/internal/core/repos"
	"calin/internal/proto"
)

// SetRepoSettings changes the wanted branches and commands of a declared repo in repos.yaml, with
// one write, then reads the repo list again, so they apply at once. Missing for an unknown repo or a new
// branch its clone does not have on origin, Conflict for a repo the home repo does not declare,
// Invalid for a value that is not one command or no branch name.
func (m *Manager) SetRepoSettings(ctx context.Context, id string, wanted proto.RepoSettings) (proto.RepoSettingsSaved, error) {
	var edits []repos.Edit
	if wanted.Setup != nil {
		edits = append(edits, repos.Edit{Key: proto.RepoCommandKeySetup, Values: []string{*wanted.Setup}})
	}
	if wanted.Checks != nil {
		edits = append(edits, repos.Edit{Key: proto.RepoCommandKeyChecks, Values: *wanted.Checks})
	}
	if wanted.Clean != nil {
		edits = append(edits, repos.Edit{Key: proto.RepoCommandKeyClean, Values: []string{*wanted.Clean}})
	}
	return m.writeEntry(context.WithoutCancel(ctx), id, edits, repos.Branches{Default: wanted.DefaultBranch, Dev: wanted.DevBranch, Prod: wanted.ProdBranch})
}

func declaredRepo(repo *proto.Repo) error {
	if !repo.Declared {
		return conflict("%s is not declared in the home repo's .calin/repos.yaml, so Calin has no entry to edit: add it there first", repo.Name)
	}
	return nil
}

func (m *Manager) writeEntry(ctx context.Context, id string, edits []repos.Edit, branches repos.Branches) (proto.RepoSettingsSaved, error) {
	var saved proto.RepoSettingsSaved
	repo := m.repos.Get(id)
	if repo == nil {
		return saved, missing("no repo %s", id)
	}
	if err := declaredRepo(repo); err != nil {
		return saved, err
	}
	home, err := m.writableHome(ctx)
	if err != nil {
		return saved, err
	}
	branches, err = repos.CheckBranches(ctx, home, *repo, branches)
	if err != nil {
		return saved, err
	}
	if err := repos.SetEntry(home, repo.Name, edits, branches); err != nil {
		return saved, err
	}
	saved.Repos, err = m.RefreshRepos(ctx)
	if err != nil {
		return saved, err
	}
	saved.Status, err = statusOf(ctx, home)
	return saved, err
}

type proposalFile struct {
	Proposals []proto.RepoProposal `json:"proposals"`
}

func (m *Manager) readProposals() (proposalFile, error) {
	var file proposalFile
	data, err := os.ReadFile(m.store.Home().RepoProposalsPath())
	if errors.Is(err, os.ErrNotExist) {
		return file, nil
	}
	if err != nil {
		return file, core.Storage(err)
	}
	if err := core.CheckObject(data, nil, "proposals"); err != nil {
		return file, core.EncodingFailure(err)
	}
	if err := json.Unmarshal(data, &file); err != nil {
		return file, core.EncodingFailure(err)
	}
	return file, nil
}

func (m *Manager) RepoProposals() ([]proto.RepoProposal, error) {
	m.proposals.Lock()
	defer m.proposals.Unlock()
	file, err := m.readProposals()
	return file.Proposals, err
}

func (m *Manager) AgentProposeRepoCommands(ctx context.Context, agent core.AgentRef, name string, edits []repos.Edit, reason string) error {
	reason = strings.TrimSpace(reason)
	if reason == "" || utf8.RuneCountInString(reason) > 2000 {
		return invalid("`reason` must say why, in at most 2000 characters")
	}
	if len(edits) == 0 {
		return invalid("propose at least one of `setup`, `checks` or `clean`")
	}
	var checked []repos.Edit
	var keys []proto.RepoCommandKey
	for _, edit := range edits {
		values, err := repos.CheckCommands(edit.Key, edit.Values)
		if err != nil {
			return err
		}
		checked = append(checked, repos.Edit{Key: edit.Key, Values: values})
		keys = append(keys, edit.Key)
	}
	return m.tell(ctx, agent.SessionID, func(d *driver) error {
		repo, err := m.repoNamed(name)
		if err != nil {
			return err
		}
		if err := declaredRepo(&repo); err != nil {
			return err
		}
		if err := m.keepProposals(repo, agent.SessionID, checked, reason); err != nil {
			return err
		}
		_, err = d.append(byAgent(&agent.AgentID, &proto.EventRepoCommandsProposed{RepoName: repo.Name, Keys: keys, Reason: reason}, nil))
		return err
	})
}

func (m *Manager) keepProposals(repo proto.Repo, sessionID string, edits []repos.Edit, reason string) error {
	now := m.config.Clock.NowMS()
	m.proposals.Lock()
	defer m.proposals.Unlock()
	file, err := m.readProposals()
	if err != nil {
		return err
	}
	for _, edit := range edits {
		file.Proposals = slices.DeleteFunc(file.Proposals, func(old proto.RepoProposal) bool { return old.RepoID == repo.ID && old.Key == edit.Key })
		file.Proposals = append(file.Proposals, proto.RepoProposal{ID: m.ids.Next(), RepoID: repo.ID, RepoName: repo.Name, Key: edit.Key, Value: edit.Values, Reason: reason, SessionID: sessionID, ProposedAt: now})
	}
	return core.WriteJSON(m.store.Home().RepoProposalsPath(), file)
}

func (m *Manager) AcceptRepoProposal(ctx context.Context, id string) (proto.RepoSettingsSaved, error) {
	return m.decideProposal(context.WithoutCancel(ctx), id, true)
}

func (m *Manager) RejectRepoProposal(id string) error {
	_, err := m.decideProposal(context.Background(), id, false)
	return err
}

func (m *Manager) decideProposal(ctx context.Context, id string, accept bool) (proto.RepoSettingsSaved, error) {
	m.proposals.Lock()
	defer m.proposals.Unlock()
	var saved proto.RepoSettingsSaved
	file, err := m.readProposals()
	if err != nil {
		return saved, err
	}
	at := slices.IndexFunc(file.Proposals, func(p proto.RepoProposal) bool { return p.ID == id })
	if at < 0 {
		return saved, missing("no proposal %s: it was decided or replaced already", id)
	}
	if accept {
		p := file.Proposals[at]
		saved, err = m.writeEntry(ctx, p.RepoID, []repos.Edit{{Key: p.Key, Values: p.Value}}, repos.Branches{})
		if err != nil {
			return saved, err
		}
	}
	file.Proposals = slices.Delete(file.Proposals, at, at+1)
	return saved, core.WriteJSON(m.store.Home().RepoProposalsPath(), file)
}
