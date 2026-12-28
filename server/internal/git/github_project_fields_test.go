package git

import (
	"strings"
	"testing"

	"calin/internal/proto"
)

func ranked(name string, rank uint32, color proto.ChoiceColor) *proto.IssueChoice {
	return &proto.IssueChoice{Name: name, Rank: &rank, Color: &color}
}

func (f fakeGitHub) fields(query IssueQuery) (map[uint32]ProjectFields, error) {
	return f.ProjectFields(f.t.Context(), acmeProject, "acme/api", query)
}

func searchOf(found ...any) object {
	return object{"data": object{"search": with(nodes(found...), object{"issueCount": len(found)})}}
}

// What `gh api graphql` printed for a real project on 2026-12-07: a field that is not set is `null`
// or `{}`, and an issue can sit in several projects.
func TestTheSprintAndThePriorityOfEachIssueComeFromOneGraphQLCall(t *testing.T) {
	t.Parallel()
	options := object{"options": []any{
		object{"id": "p1", "name": "Urgent"}, object{"id": "p2", "name": "High", "color": "ORANGE"},
		object{"id": "p3", "name": "Low", "color": "GREEN"},
	}}
	statuses := object{"options": []any{
		object{"id": "s1", "name": "Backlog"}, object{"id": "s2", "name": "In progress", "color": "YELLOW"},
		object{"id": "s3", "name": "Done"},
	}}
	unset := object{}
	inProgress := object{"name": "In progress", "optionId": "s2"}
	item := func(number int, owner string, sprint, priority, status any) object {
		return object{
			"project": object{"number": number, "owner": object{"login": owner},
				"priorityField": options, "statusField": statuses},
			"sprint": sprint, "priority": priority, "status": status,
		}
	}
	sprint := func(title, start string) object { return object{"title": title, "startDate": start} }
	issue := func(number int, items ...any) object {
		return object{"number": number, "projectItems": nodes(items...)}
	}
	f := newFakeGitHub(t)
	f.answer("api-graphql", searchOf(
		issue(1, item(3, "acme", sprint("Sprint 25", "2026-12-07"),
			object{"name": "High", "optionId": "p2", "color": "RED"}, inProgress)),
		issue(2, item(3, "acme", unset, unset, unset)),
		issue(3, item(3, "acme", nil, nil, nil)),
		// In another project first, then ours (owner compared without regard to case).
		issue(4, item(9, "acme", sprint("Other", "2026-01-01"), unset, unset),
			item(3, "ACME", sprint("Sprint 26", "2026-12-21"), object{"name": "Low", "optionId": "p3"}, inProgress)),
		// Not in our project at all (same number, another owner), and in none.
		issue(5, item(3, "other", sprint("Nope", "2026-01-01"), unset, unset)),
		issue(6),
		object{},
	))
	mine := openIssues
	mine.AssigneeMe = true
	found := must(f.fields(mine))(t)
	equal(t, found, map[uint32]ProjectFields{
		1: {
			Sprint: &proto.IssueSprint{Title: "Sprint 25", StartDate: "2026-12-07"},
			// The value's own colour (red) wins over its option's (orange).
			Priority: ranked("High", 1, proto.ChoiceColorRed),
			// Ranked by its own field's options; the value has no colour, so its option's is used.
			Status: ranked("In progress", 1, proto.ChoiceColorYellow),
		},
		2: {},
		3: {},
		4: {
			Sprint:   &proto.IssueSprint{Title: "Sprint 26", StartDate: "2026-12-21"},
			Priority: ranked("Low", 2, proto.ChoiceColorGreen),
			Status:   ranked("In progress", 1, proto.ChoiceColorYellow),
		},
	})
	args := f.args("api-graphql")
	equal(t, args[:3], []string{"api", "graphql", "-f"})
	isTrue(t, strings.HasPrefix(args[3], "query=query($q:String!)"), args[3])
	equal(t, args[4:], []string{"-f", "q=repo:acme/api is:issue is:open sort:created-desc assignee:@me"})
	equal(t, f.log(), []string{"api-graphql"})

	// Everyone's issues, and the closed ones, are other words of the same search.
	f.forget("api-graphql")
	must(f.fields(IssueQuery{State: proto.IssueStateClosed}))(t)
	equal(t, f.args("api-graphql")[5], "q=repo:acme/api is:issue is:closed sort:created-desc")
}

func TestChoiceWhoseOptionsAreNotListedHasANameAndNoRank(t *testing.T) {
	t.Parallel()
	f := newFakeGitHub(t)
	project := object{"number": 3, "owner": object{"login": "acme"}}
	f.answer("api-graphql", searchOf(
		object{"number": 1, "projectItems": nodes(
			object{
				"project": with(project, object{"priorityField": nil,
					"statusField": object{"options": []any{object{"id": "s1", "name": "Todo"}}}}),
				"sprint": nil, "priority": object{"name": "High", "optionId": "p2"},
				// An option that the field no longer lists.
				"status": object{"name": "Gone", "optionId": "s9"},
			},
			object{"project": project, "status": object{}},
		)},
		// A value without a name is no choice.
		object{"number": 2, "projectItems": nodes(object{"project": project, "status": object{"optionId": "s1"}})},
	))
	equal(t, must(f.fields(openIssues))(t), map[uint32]ProjectFields{
		1: {Priority: &proto.IssueChoice{Name: "High"}, Status: &proto.IssueChoice{Name: "Gone"}},
		2: {},
	})
}

func TestTheSingleSelectHelperRanksByOptionIDAndNeedsAName(t *testing.T) {
	options := &rawFieldOptions{[]rawOption{{"a", "First", new("TEAL")}, {"b", "Second", new("PINK")}}}
	equal(t, choice(&rawChoice{Name: new("Second"), OptionID: new("b")}, options),
		ranked("Second", 1, proto.ChoiceColorPink))
	// A colour this enum does not know, on the value and on the option, is no colour.
	equal(t, choice(&rawChoice{new("First"), new("a"), new("MAUVE")}, options),
		&proto.IssueChoice{Name: "First", Rank: new(uint32(0))})
	equal(t, choice(&rawChoice{OptionID: new("a")}, options), nil)
	equal(t, choice(nil, options), nil)
	equal(t, choice(&rawChoice{Name: new("x")}, options), &proto.IssueChoice{Name: "x"})
}

// The GraphQL API words a missing scope its own way, once per field asked (2026-12-08).
func TestScopeRefusedByTheGraphQLAPINamesTheCommandToo(t *testing.T) {
	t.Parallel()
	f := newFakeGitHub(t)
	f.failWith("api-graphql", "gh: Your token has not been granted the required scopes to execute this query. The "+
		"'number' field requires one of the following scopes: ['read:project'], but your token "+
		"has only been granted the: ['gist', 'read:org', 'repo', 'workflow'] scopes. Please "+
		"modify your token's scopes at: https://github.com/settings/tokens.")
	reason := fails[*ConflictError](t, second(f.fields(openIssues))).Why
	contains(t, reason, readScopeCommand)
	// GitHub's own text, repeated per field, is not what the user reads.
	isTrue(t, !strings.Contains(reason, "has not been granted"), reason)
}

func TestProjectFieldsWithoutTheScopeAreAConflictThatNamesTheCommand(t *testing.T) {
	t.Parallel()
	f := newFakeGitHub(t)
	f.failWith("api-graphql", "error: your authentication token is missing required scopes [read:project]")
	contains(t, fails[*ConflictError](t, second(f.fields(openIssues))).Why, readScopeCommand)
}

// An organisation whose project `Priority` field mirrors GitHub's issue-level field: the project
// field has no options and no value, the issue holds the value (GitHub's answer, 2026-12-08).
func TestThePriorityIsTheIssuesOwnFieldWhenTheProjectFieldHasNoOptions(t *testing.T) {
	t.Parallel()
	none := object{"options": []any{}}
	items := nodes(object{
		"project": object{"number": 3, "owner": object{"login": "acme"}, "priorityField": none, "statusField": none},
		"sprint":  nil, "priority": nil, "status": nil,
	})
	f := newFakeGitHub(t)
	f.answer("api-graphql", searchOf(
		object{"number": 1, "projectItems": items, "issueFieldValues": nodes(
			object{"__typename": "IssueFieldTextValue"},
			object{"__typename": "IssueFieldSingleSelectValue", "name": "Urgent", "color": "PINK", "optionId": "i1",
				"field": object{"name": "Priority", "options": []any{
					object{"id": "i1", "name": "Urgent", "color": "PINK", "priority": 1},
					object{"id": "i2", "name": "High", "color": "RED", "priority": 2},
					object{"id": "i3", "name": "Low", "color": "GREEN", "priority": 3},
				}}},
		)},
		object{"number": 2, "projectItems": items, "issueFieldValues": nodes(
			object{"name": "Low", "optionId": "i3", "field": object{"name": "Severity", "options": []any{}}},
		)},
		object{"number": 3, "projectItems": items, "issueFieldValues": nodes()},
	))
	// A single-select issue field of another name is not the priority; none is no priority.
	equal(t, must(f.fields(openIssues))(t), map[uint32]ProjectFields{
		1: {Priority: ranked("Urgent", 0, proto.ChoiceColorPink)}, 2: {}, 3: {},
	})
	contains(t, f.queryText(), "issueFieldValues")
}
