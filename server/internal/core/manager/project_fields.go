package manager

import (
	"context"
	"fmt"
	"strings"
	"time"

	"calin/internal/git"
	"calin/internal/proto"
	"calin/internal/text"
)

type projectCheck struct {
	project git.ProjectRef
	title   string
	problem *proto.ProjectProblem
}

func projectProblem(project git.ProjectRef, reason string) *proto.ProjectProblem {
	name := fmt.Sprintf("`%s/%d`", project.Owner, project.Number)
	if cmd, ok := git.ScopeCommandIn(reason); ok {
		return &proto.ProjectProblem{Kind: proto.ProjectProblemKindScope, Message: "the GitHub token cannot read projects", Command: &cmd}
	}
	if strings.Contains(reason, git.NotFoundWords) {
		return &proto.ProjectProblem{Kind: proto.ProjectProblemKindNotFound, Message: "the project " + name + " was not found with this GitHub login"}
	}
	if words := []rune(reason); len(words) > 240 {
		reason = string(words[:240]) + "…"
	}
	return &proto.ProjectProblem{Kind: proto.ProjectProblemKindUnreadable, Message: "GitHub could not be asked about the project " + name + ": " + reason}
}

func (m *Manager) projectRef() (*git.ProjectRef, error) {
	name := m.Settings().GithubProject
	if name == nil {
		return nil, nil
	}
	p, ok := git.ParseProjectRef(*name)
	if !ok {
		return nil, invalid("%s names no GitHub project", text.Quote(*name))
	}
	return &p, nil
}

func (m *Manager) projectTitle(ctx context.Context, p git.ProjectRef) projectCheck {
	b := m.board
	b.titleMu.Lock()
	defer b.titleMu.Unlock()
	if b.title.young(5*time.Minute) && b.title.items.project == p {
		return b.title.items
	}
	title, err := m.github.ProjectTitle(ctx, p)
	check := projectCheck{project: p, title: title}
	if err != nil {
		check.problem = projectProblem(p, fromGitHub(err).Error())
	}
	b.title = nil
	if err == nil || check.problem.Kind == proto.ProjectProblemKindNotFound {
		b.title = &fetched[projectCheck]{time.Now(), check}
	}
	return check
}

func (m *Manager) issueFields(ctx context.Context, read *issueRead, query git.IssueQuery) error {
	if read.project == nil {
		return nil
	}
	if m.registry.DryRun() {
		read.fields = map[uint32]git.ProjectFields{}
		for _, issue := range read.issues {
			read.fields[issue.Number] = sampleFields(issue.Number)
		}
		return nil
	}
	if len(read.issues) == 0 {
		return nil
	}
	repository := git.RepositoryOf(read.issues[0].URL)
	if repository == "" {
		return nil
	}
	m.budget.reads.Add(1)
	fields, err := m.github.ProjectFields(ctx, *read.project, repository, query)
	if err == nil {
		read.fields = fields
		return nil
	}
	read.problem = projectProblem(*read.project, fromGitHub(err).Error())
	if isRateLimit(read.problem.Message) {
		return conflict("%s", read.problem.Message)
	}
	return nil
}
