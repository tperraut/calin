package manager

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"

	"calin/internal/git"
	"calin/internal/proto"
)

type issueKey struct {
	state proto.IssueState
	mine  bool
}

// most is how many issues of a repo a list holds.
func (k issueKey) most() uint32 {
	if k.state == proto.IssueStateClosed {
		return maxIssues
	}
	return maxOpenItems
}

type issueRead struct {
	project *git.ProjectRef
	issues  []proto.Issue
	fields  map[uint32]git.ProjectFields
	problem *proto.ProjectProblem
}

func (m *Manager) WorkIssues(ctx context.Context, id *string, state proto.IssueState, mine, fresh bool) (proto.WorkIssues, error) {
	asked, err := m.asked(ctx, id)
	if err != nil {
		return proto.WorkIssues{}, err
	}
	project, _ := m.projectRef()
	before := m.budget.reads.Load()
	key := issueKey{state, mine}
	if mine && id == nil && !m.registry.DryRun() {
		prefetched, err := m.prefetchMine(ctx, asked, key, project, fresh)
		if err != nil {
			refuse(asked, err.Error())
		}
		if prefetched {
			fresh = false
		}
	}
	answers, err := eachRepo(ctx, m, asked, func(ctx context.Context, a askedRepo) (fetched[issueRead], error) {
		return m.readIssues(ctx, a, key, project, fresh)
	})
	if err != nil {
		return proto.WorkIssues{}, err
	}
	var out proto.WorkIssues
	checked := false
	lists := make([]repoResult[fetched[[]proto.WorkIssue]], len(answers))
	for i, answer := range answers {
		if answer.err != nil {
			lists[i].err = answer.err
			if !answer.value.wasRead() {
				continue
			}
		}
		repoID := asked[i].repo.ID
		sessions, err := m.sessionsByItem(ctx, repoID)
		if err != nil {
			lists[i].err = err
			continue
		}
		read := answer.value.items
		if read.fields != nil {
			checked = true
		}
		if len(read.fields) > 0 {
			out.ProjectFields = new(true)
		}
		if out.ProjectProblem == nil {
			out.ProjectProblem = read.problem
		}
		list := &lists[i].value
		list.at = answer.value.at
		for _, issue := range read.issues {
			fields := read.fields[issue.Number]
			list.items = append(list.items, proto.WorkIssue{RepoID: repoID, Issue: issue, Sessions: sessions[workItem{proto.WorkKindIssue, issue.Number}], Sprint: fields.Sprint, Priority: fields.Priority, Status: fields.Status})
		}
	}
	if out.ProjectFields != nil {
		out.ProjectProblem = nil
	} else if checked && project != nil {
		if m.registry.DryRun() {
			out.ProjectFields = new(true)
		} else {
			out.ProjectProblem = m.projectTitle(ctx, *project).problem
			if out.ProjectProblem == nil {
				out.ProjectFields = new(true)
			}
		}
	}
	list := gather(asked, lists)
	slices.SortStableFunc(list.items, func(a, b proto.WorkIssue) int { return cmp.Compare(b.Issue.UpdatedAt, a.Issue.UpdatedAt) })
	out.Items, out.Problems, out.UpdatedAt = list.items, list.problems, list.at
	out.GithubLimit = m.workLimit(ctx, before, &out.Problems)
	out.NextReadAt = m.nextRead(out.UpdatedAt, out.GithubLimit, len(out.Problems) > 0)
	out.Viewer = m.githubViewer(ctx)
	return out, ctx.Err()
}

func (m *Manager) readIssues(ctx context.Context, a askedRepo, key issueKey, project *git.ProjectRef, fresh bool) (fetched[issueRead], error) {
	id := a.repo.ID
	r := m.board.repo(id)
	most := key.most()
	fetch := func() (issueRead, error) {
		query := git.IssueQuery{State: key.state, AssigneeMe: key.mine, Limit: most}
		details, err := m.findIssues(ctx, id, query)
		if err != nil {
			return issueRead{}, err
		}
		read := issueRead{project: project}
		for _, d := range details {
			read.issues = append(read.issues, d.Issue)
		}
		err = m.issueFields(ctx, &read, query)
		if err == nil && passing(read.problem) && r.keepsFields(key, project) {
			err = conflict("%s", read.problem.Message)
		}
		return read, err
	}
	if m.registry.DryRun() {
		read, err := fetch()
		return fetched[issueRead]{time.Now(), read}, err
	}
	return workRead(m, a, &r.issueRead, fresh, func(keep time.Duration) (fetched[issueRead], bool) { return r.issues(key, project, keep) }, func() (issueRead, error) {
		read, err := fetch()
		if err == nil {
			r.storeIssues(key, read)
		}
		return read, err
	})
}

// passing tells a failure that another read may not meet from one the user has to fix.
func passing(problem *proto.ProjectProblem) bool {
	return problem != nil && problem.Kind == proto.ProjectProblemKindUnreadable
}

func (m *Manager) prefetchMine(ctx context.Context, asked []askedRepo, key issueKey, project *git.ProjectRef, fresh bool) (bool, error) {
	b := m.board
	b.mineMu.Lock()
	defer b.mineMu.Unlock()
	if m.budget.paused() {
		return false, nil
	}
	wanted := map[string][]*repoWork{}
	for _, a := range asked {
		if a.refused != "" {
			continue
		}
		r := b.repo(a.repo.ID)
		if _, ok := r.issues(key, project, m.keepFor()); fresh || !ok {
			name := strings.ToLower(a.repository)
			wanted[name] = append(wanted[name], r)
		}
	}
	if len(wanted) == 0 {
		return false, nil
	}
	search := func(p *git.ProjectRef) (git.Mine, error) {
		m.budget.reads.Add(1)
		mine, err := m.github.MyIssues(ctx, key.state, p)
		return mine, fromGitHub(err)
	}
	var problem *proto.ProjectProblem
	mine, err := search(project)
	if err != nil && project != nil && !isRateLimit(err.Error()) {
		problem = projectProblem(*project, err.Error())
		if passing(problem) && slices.ContainsFunc(asked, func(a askedRepo) bool { return b.repo(a.repo.ID).keepsFields(key, project) }) {
			return false, err
		}
		mine, err = search(nil)
	}
	if err != nil {
		m.budget.failed(err.Error())
		if m.budget.paused() {
			return false, nil
		}
		return false, err
	}
	if !mine.Complete {
		return false, nil
	}
	byRepo := map[string][]git.MineIssue{}
	for _, found := range mine.Issues {
		name := strings.ToLower(found.Repository)
		byRepo[name] = append(byRepo[name], found)
	}
	for name, clones := range wanted {
		found := byRepo[name]
		slices.SortStableFunc(found, func(a, b git.MineIssue) int { return cmp.Compare(b.Issue.Number, a.Issue.Number) })
		read := issueRead{project: project}
		if len(found) > 0 && project != nil {
			read.problem = problem
			if problem == nil {
				read.fields = map[uint32]git.ProjectFields{}
			}
		}
		for _, v := range found[:min(len(found), int(key.most()))] {
			read.issues = append(read.issues, v.Issue)
			if v.Fields != nil && read.fields != nil {
				read.fields[v.Issue.Number] = *v.Fields
			}
		}
		for _, r := range clones {
			r.storeIssues(key, read)
		}
	}
	return true, nil
}
