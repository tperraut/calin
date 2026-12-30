package manager

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strings"

	"calin/internal/core"
	"calin/internal/core/store"
	"calin/internal/git"
	"calin/internal/proto"
)

func (m *Manager) ProjectView(ctx context.Context) (proto.ProjectView, error) {
	project, err := m.projectRef()
	if project == nil {
		return proto.ProjectView{}, err
	}
	view := proto.ProjectView{Configured: true, Project: new(fmt.Sprintf("%s/%d", project.Owner, project.Number))}
	board, err := m.readBoard(ctx, *project)
	if core.IsKind(err, core.Conflict) {
		problem := projectProblem(*project, err.Error())
		view.Problem, view.Command = &problem.Message, problem.Command
		return view, nil
	}
	view.Board = &board
	return view, err
}

func (m *Manager) configuredProject() (git.ProjectRef, error) {
	project, err := m.projectRef()
	if err != nil {
		return git.ProjectRef{}, err
	}
	if project == nil {
		return git.ProjectRef{}, conflict("no GitHub project is set in the settings")
	}
	return *project, nil
}

func (m *Manager) readBoard(ctx context.Context, project git.ProjectRef) (proto.ProjectBoard, error) {
	var board proto.ProjectBoard
	if m.registry.DryRun() {
		board = m.sampleBoard()
	} else {
		read, err := m.github.Project(ctx, project)
		if err != nil {
			return board, fromGitHub(err)
		}
		board = proto.ProjectBoard{Title: read.Title, URL: read.URL, Statuses: read.Statuses, Items: read.Items}
	}
	slugs := m.catalogSlugs()
	sessions := map[string]map[workItem][]proto.LinkedSession{}
	for i := range board.Items {
		item := &board.Items[i]
		if item.RepoID == nil {
			if id, ok := slugs[core.LowerASCII(orEmpty(item.Repository))]; ok {
				item.RepoID = &id
			}
		}
		if item.RepoID == nil || item.Kind == nil || item.Number == nil {
			continue
		}
		id := *item.RepoID
		if _, ok := sessions[id]; !ok {
			byItem, err := m.sessionsByItem(ctx, id)
			if err != nil {
				return board, err
			}
			sessions[id] = byItem
		}
		item.Sessions = sessions[id][workItem{*item.Kind, *item.Number}]
	}
	return board, nil
}

func (m *Manager) MoveProjectItem(ctx context.Context, item, status string) error {
	project, err := m.configuredProject()
	if err != nil {
		return err
	}
	board, err := m.readBoard(ctx, project)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(board.Items, func(v proto.ProjectItem) bool { return v.ID == item }) {
		return missing("the project has no item %s", item)
	}
	if !slices.ContainsFunc(board.Statuses, func(v proto.ProjectStatus) bool { return v.ID == status }) {
		return missing("the project has no status %s", status)
	}
	if m.registry.DryRun() {
		m.overlay.move(item, status)
		return nil
	}
	ids, err := m.github.Project(ctx, project)
	if err != nil {
		return fromGitHub(err)
	}
	if ids.StatusField == nil {
		return conflict("the project has no Status field")
	}
	return fromGitHub(m.github.MoveItem(context.WithoutCancel(ctx), ids.ID, *ids.StatusField, item, status))
}

func (m *Manager) AddToProject(ctx context.Context, item proto.WorkRef) error {
	project, err := m.configuredProject()
	if err != nil {
		return err
	}
	url, err := m.itemURL(ctx, item)
	if err != nil {
		return err
	}
	if m.registry.DryRun() {
		m.overlay.add(item, url)
		return nil
	}
	return fromGitHub(m.github.AddItem(context.WithoutCancel(ctx), project, url))
}

func (m *Manager) projectAutoMove(ctx context.Context) {
	enabled := m.Settings().ProjectAutoMove
	if enabled == nil || !*enabled || m.registry.DryRun() {
		return
	}
	project, err := m.configuredProject()
	if err != nil {
		return
	}
	board, err := m.readBoard(ctx, project)
	if err != nil {
		slog.Debug("could not read the project to move its items", "err", err)
		return
	}
	for _, item := range board.Items {
		if item.Kind == nil || *item.Kind != proto.WorkKindPullRequest || item.RepoID == nil || item.Number == nil {
			continue
		}
		state, opened, err := m.openedPullState(ctx, *item.RepoID, *item.Number)
		if err != nil || !opened {
			continue
		}
		if target := autoStatus(board.Statuses, item.StatusID, state); target != nil {
			if err := m.MoveProjectItem(ctx, item.ID, *target); err != nil {
				slog.Warn("could not move the project item", "item", item.ID, "err", err)
			}
		}
	}
}

// openedPullState is the state GitHub last told of a pull request that a session of this machine
// opened; false for any other, and until it was read.
func (m *Manager) openedPullState(ctx context.Context, repoID string, number uint32) (proto.PullRequestState, bool, error) {
	links, err := m.Links(ctx, store.LinkFilter{RepoID: &repoID, Kind: new(proto.WorkKindPullRequest), Number: &number})
	if err != nil || !slices.ContainsFunc(links, func(link proto.WorkLink) bool {
		return link.Origin == proto.LinkOriginOpened && m.refuseImported(link.SessionID) == nil
	}) {
		return "", false, err
	}
	pulls, _ := m.board.repo(repoID).latestPulls()
	at := slices.IndexFunc(pulls, func(p proto.WorkPullRequest) bool { return p.Number == number })
	if at < 0 {
		return "", false, nil
	}
	return pulls[at].State, true, nil
}

func autoStatus(statuses []proto.ProjectStatus, current *string, state proto.PullRequestState) *string {
	var words []string
	switch state {
	case proto.PullRequestStateOpen, proto.PullRequestStateDraft:
		words = []string{"review", "progress"}
	case proto.PullRequestStateMerged:
		words = []string{"done", "merged", "shipped"}
	case proto.PullRequestStateClosed:
		return nil
	}
	for _, word := range words {
		for _, status := range statuses {
			if strings.Contains(strings.ToLower(status.Name), word) {
				if current != nil && *current == status.ID {
					return nil
				}
				return &status.ID
			}
		}
	}
	return nil
}
