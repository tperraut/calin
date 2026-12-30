package git

import (
	"context"
	"slices"

	"calin/internal/proto"
)

const (
	priorityField = "Priority"
	searchPage    = 100
)

const (
	// projectItemsQuery is what an issue says of the project fields. It also asks for the issue's
	// own single-select fields (GitHub's organisation "issue fields"): a project's `Priority` field
	// can mirror one, with no options and no value of its own.
	projectItemsQuery = "issueFieldValues(first:10){nodes{... on IssueFieldSingleSelectValue{name color optionId " +
		"field{... on IssueFieldSingleSelect{name options{id name color}}}}}} " +
		"projectItems(first:10){nodes{project{number owner{... on Organization{login} ... on User{login}} " +
		`priorityField:field(name:"Priority"){... on ProjectV2SingleSelectField{options{id name color}}} ` +
		`statusField:field(name:"Status"){... on ProjectV2SingleSelectField{options{id name color}}}} ` +
		`sprint:fieldValueByName(name:"Sprint"){... on ProjectV2ItemFieldIterationValue{title startDate}} ` +
		`priority:fieldValueByName(name:"Priority"){... on ProjectV2ItemFieldSingleSelectValue{name optionId color}} ` +
		`status:fieldValueByName(name:"Status"){... on ProjectV2ItemFieldSingleSelectValue{name optionId color}}}}`

	// projectFieldsQuery asks for the project fields of a repository's issues. On the real project
	// it took 1.6 s where `gh project item-list` takes 17 s and stops at 200 items.
	projectFieldsQuery = "query($q:String!,$after:String){search(query:$q,type:ISSUE,first:100,after:$after){" +
		"pageInfo{hasNextPage endCursor} nodes{... on Issue{number " +
		projectItemsQuery + "}}}}"
)

// ProjectFields is what a project says of one issue. Each is absent for an issue the project does
// not hold and for a field that is not set.
type ProjectFields struct {
	Sprint   *proto.IssueSprint
	Priority *proto.IssueChoice
	Status   *proto.IssueChoice
}

// ProjectFields are the fields of the issues query lists in repository (`owner/name`), by issue
// number, for the issues that sit in project. One call per 100 issues, whatever the project's size.
func (g GitHub) ProjectFields(ctx context.Context, project ProjectRef, repository string, query IssueQuery) (map[uint32]ProjectFields, error) {
	search := "q=repo:" + repository + " is:issue " + searchedState(query.State) + " sort:created-desc"
	if query.AssigneeMe {
		search += " assignee:@me"
	}
	found := map[uint32]ProjectFields{}
	page := []string{search}
	for read := uint32(searchPage); ; read += searchPage {
		out, err := g.searchIssues(ctx, projectFieldsQuery, page...)
		if err != nil {
			return nil, err
		}
		answer, err := parseAnswer[rawFieldsAnswer]("api graphql", out)
		if err != nil {
			return nil, err
		}
		for _, node := range withoutNulls(answer.Data.Search.Nodes) {
			if fields := node.fieldsIn(project); node.Number != nil && fields != nil {
				found[*node.Number] = *fields
			}
		}
		next := answer.Data.Search.PageInfo
		if !next.HasNextPage || read >= query.Limit {
			return found, nil
		}
		page = []string{search, "after=" + next.EndCursor}
	}
}

type rawFieldsAnswer struct {
	Data struct {
		Search struct {
			PageInfo struct {
				HasNextPage bool   `json:"hasNextPage" absent:"ok"`
				EndCursor   string `json:"endCursor" absent:"ok"`
			} `json:"pageInfo" absent:"ok"`
			rawNodes[rawIssueFields]
		} `json:"search"`
	} `json:"data"`
}

// rawIssueFields is what a node of a search says of an issue's fields. A node that is not an issue
// is `{}`, a field that is not set is `null` or `{}`: every field is optional.
type rawIssueFields struct {
	Number           *uint32                       `json:"number"`
	ProjectItems     *rawNodes[rawProjectItem]     `json:"projectItems"`
	IssueFieldValues *rawNodes[rawIssueFieldValue] `json:"issueFieldValues"`
}

// rawIssueFieldValue is a single-select field an issue has itself. A value of another kind of
// field is `{}`.
type rawIssueFieldValue struct {
	rawChoice
	Field *struct {
		Name *string `json:"name"`
		rawFieldOptions
	} `json:"field"`
}

type rawProjectItem struct {
	Project  rawItemProject `json:"project"`
	Sprint   *rawSprint     `json:"sprint"`
	Priority *rawChoice     `json:"priority"`
	Status   *rawChoice     `json:"status"`
}

type rawItemProject struct {
	Number uint32 `json:"number"`
	Owner  *struct {
		Login *string `json:"login"`
	} `json:"owner"`

	PriorityField *rawFieldOptions `json:"priorityField"`
	StatusField   *rawFieldOptions `json:"statusField"`
}

type rawFieldOptions struct {
	Options []rawOption `json:"options" absent:"ok"`
}

type rawOption struct {
	ID    string  `json:"id"`
	Name  string  `json:"name"`
	Color *string `json:"color"`
}

type rawSprint struct {
	Title     *string `json:"title"`
	StartDate *string `json:"startDate"`
}

type rawChoice struct {
	Name     *string `json:"name"`
	OptionID *string `json:"optionId"`

	// Color is GitHub's colour name of the value (`BLUE`); null when it has none.
	Color *string `json:"color"`
}

// is ignores case: GitHub logins are not case sensitive.
func (p rawItemProject) is(project ProjectRef) bool {
	return p.Number == project.Number && p.Owner != nil && p.Owner.Login != nil &&
		sameName(*p.Owner.Login, project.Owner)
}

func (raw rawIssueFields) fieldsIn(project ProjectRef) *ProjectFields {
	items := withoutNulls(orZero(raw.ProjectItems).Nodes)
	at := slices.IndexFunc(items, func(item rawProjectItem) bool { return item.Project.is(project) })
	if at < 0 {
		return nil
	}
	item := items[at]
	fields := &ProjectFields{
		Status:   choice(item.Status, item.Project.StatusField),
		Priority: raw.ownPriority(),
	}
	if fields.Priority == nil {
		fields.Priority = choice(item.Priority, item.Project.PriorityField)
	}
	if sprint := item.Sprint; sprint != nil && sprint.Title != nil && sprint.StartDate != nil {
		fields.Sprint = &proto.IssueSprint{Title: *sprint.Title, StartDate: *sprint.StartDate}
	}
	return fields
}

func (raw rawIssueFields) ownPriority() *proto.IssueChoice {
	for _, value := range withoutNulls(orZero(raw.IssueFieldValues).Nodes) {
		if value.Field != nil && orZero(value.Field.Name) == priorityField {
			return choice(&value.rawChoice, &value.Field.rawFieldOptions)
		}
	}
	return nil
}

func choice(value *rawChoice, field *rawFieldOptions) *proto.IssueChoice {
	if value == nil || value.Name == nil {
		return nil
	}
	chosen := &proto.IssueChoice{Name: *value.Name}
	colors := []*string{value.Color}
	for rank, option := range orZero(field).Options {
		if value.OptionID != nil && option.ID == *value.OptionID {
			chosen.Rank = new(uint32(rank))
			colors = append(colors, option.Color)
			break
		}
	}
	for _, name := range colors {
		if color, known := proto.ChoiceColorFromGithub(orZero(name)); known {
			chosen.Color = &color
			break
		}
	}
	return chosen
}
