package git

import (
	"context"
	"errors"
	"slices"
	"strings"

	"calin/internal/proto"
)

const (
	// MissingScope is what a refusal for want of the scope says, in Calin's words.
	MissingScope = "the GitHub token lacks the scope for GitHub projects"

	// ScopeCommand adds the scope to change a project, for the user to run: Calin never does.
	ScopeCommand = "gh auth refresh -s project"

	// readScopeCommand adds the scope to read a project: all the issues list needs.
	readScopeCommand = "gh auth refresh -s read:project"

	// NotFoundWords are what GitHub answers when a project does not exist or the login cannot see
	// it (a GraphQL `NOT_FOUND`).
	NotFoundWords = "Could not resolve to"

	// itemLimit is the most items one board lists.
	itemLimit = "--limit=200"

	// statusField is the field whose single-select options are the board's columns.
	statusField = "Status"
)

// scopeWords are how a refusal for want of a scope is worded: by `gh` itself (`gh project …`), and
// by the GraphQL API (`gh api graphql`), which says it once per field asked.
var scopeWords = []string{"missing required scopes", "has not been granted the required scopes"}

// projectAccess is what a project call needs of the token.
type projectAccess int

const (
	readProjects projectAccess = iota
	writeProjects
)

// ScopeCommandIn is the command in reason, a refusal for want of the scope; false when it is
// another.
func ScopeCommandIn(reason string) (string, bool) {
	switch {
	case !strings.Contains(reason, MissingScope):
		return "", false
	case strings.Contains(reason, readScopeCommand):
		return readScopeCommand, true
	}
	return ScopeCommand, true
}

// ProjectRef names a GitHub project (Projects v2): its owner (a user or an organization) and
// number.
type ProjectRef struct {
	Owner  string
	Number uint32
}

// ParseProjectRef reads `owner/number`, or a project URL (`…/users/<owner>/projects/<n>` or
// `…/orgs/<owner>/projects/<n>`).
func ParseProjectRef(s string) (ProjectRef, bool) {
	parts := strings.Split(strings.TrimRight(strings.TrimSpace(s), "/"), "/")
	if n := len(parts); n >= 4 && (parts[n-4] == "users" || parts[n-4] == "orgs") && parts[n-2] == "projects" {
		parts = []string{parts[n-3], parts[n-1]}
	}
	if len(parts) != 2 {
		return ProjectRef{}, false
	}
	owner := parts[0]
	number, ok := parseUint32(parts[1])
	if !ok || number == 0 || owner == "" || owner[0] == '-' || nameLength(owner, "-") != len(owner) {
		return ProjectRef{}, false
	}
	return ProjectRef{owner, number}, true
}

func (p ProjectRef) ownerFlag() string { return "--owner=" + p.Owner }

// ProjectRead is a project as one read of it gives it.
type ProjectRead struct {
	ID          string
	Title       string
	URL         string
	StatusField *string
	Statuses    []proto.ProjectStatus

	// Items are without sessions and catalog repos: the caller adds them.
	Items []proto.ProjectItem
}

// Project is the project, its status field and its items.
func (g GitHub) Project(ctx context.Context, project ProjectRef) (ProjectRead, error) {
	viewed, err := askProject[rawProject](ctx, g, project, "view")
	if err != nil {
		return ProjectRead{}, err
	}
	fields, err := askProject[rawFields](ctx, g, project, "field-list")
	if err != nil {
		return ProjectRead{}, err
	}
	items, err := askProject[rawItems](ctx, g, project, "item-list", itemLimit)
	if err != nil {
		return ProjectRead{}, err
	}
	read := ProjectRead{ID: viewed.ID, Title: viewed.Title, URL: viewed.URL, Statuses: []proto.ProjectStatus{}}
	at := slices.IndexFunc(fields.Fields, func(field rawField) bool {
		return field.Name == statusField && len(field.Options) > 0
	})
	if at >= 0 {
		status := fields.Fields[at]
		read.StatusField = &status.ID
		read.Statuses = mapped(status.Options, func(option rawOption) proto.ProjectStatus {
			return proto.ProjectStatus{ID: option.ID, Name: option.Name}
		})
	}
	read.Items = mapped(items.Items, func(raw rawItem) proto.ProjectItem { return raw.item(read.Statuses) })
	return read, nil
}

// askProject reads what `gh project command` says of project.
func askProject[T any](ctx context.Context, g GitHub, project ProjectRef, command string, flags ...string) (T, error) {
	args := slices.Concat([]string{"project", command, decimal(project.Number), project.ownerFlag()}, flags, []string{"--format=json"})
	out, err := g.projectCall(ctx, readProjects, args...)
	if err != nil {
		var none T
		return none, err
	}
	return parseAnswer[T]("project "+command, out)
}

// MoveItem sets an item's status to option.
func (g GitHub) MoveItem(ctx context.Context, project, field, item, option string) error {
	_, err := g.projectCall(ctx, writeProjects, "project", "item-edit",
		"--id="+item, "--project-id="+project, "--field-id="+field, "--single-select-option-id="+option)
	return err
}

// AddItem adds the issue or pull request at url to the project.
func (g GitHub) AddItem(ctx context.Context, project ProjectRef, url string) error {
	_, err := g.projectCall(ctx, writeProjects, "project", "item-add",
		decimal(project.Number), project.ownerFlag(), "--url="+url, "--format=json")
	return err
}

// titleQuery asks for the project's title, by an owner that is an organization or a user. One
// query per kind, so that the kind that does not match cannot fail the other.
func titleQuery(ownerKind string) string {
	return "query($login:String!,$number:Int!){" + ownerKind + "(login:$login){projectV2(number:$number){title}}}"
}

// ProjectTitle is the title of project, which proves that it exists and that the token reads it;
// one cheap call, not the board. A [ConflictError] with [NotFoundWords] in its words when GitHub
// knows no such project for this login.
func (g GitHub) ProjectTitle(ctx context.Context, project ProjectRef) (string, error) {
	notFound := conflict("%s a project %s/%d", NotFoundWords, project.Owner, project.Number)
	for _, kind := range []string{"organization", "user"} {
		out, err := g.projectCall(ctx, readProjects, "api", "graphql", "-f", "query="+titleQuery(kind),
			"-f", "login="+project.Owner, "-F", "number="+decimal(project.Number))
		if refused, is := errors.AsType[*ConflictError](err); is && strings.Contains(refused.Why, NotFoundWords) {
			notFound = err
			continue
		}
		if err != nil {
			return "", err
		}
		answer, err := parseAnswer[rawTitleAnswer]("api graphql", out)
		if err != nil {
			return "", err
		}
		data := orZero(answer.Data)
		for _, owner := range []*rawTitleOwner{data.Organization, data.User} {
			if owner != nil && owner.Project != nil {
				return owner.Project.Title, nil
			}
		}
	}
	return "", notFound
}

// projectCall runs `gh args…` outside any repository. A refusal for want of the scope access needs
// is a [ConflictError] that says [MissingScope] and the command to run; a GraphQL `NOT_FOUND` is
// one that keeps gh's words, which carry [NotFoundWords].
func (g GitHub) projectCall(ctx context.Context, access projectAccess, args ...string) (string, error) {
	out, err := g.ghAnywhere(ctx, "project "+args[1], args...)
	failed, is := errors.AsType[*CommandError](err)
	if !is {
		return out, err
	}
	if slices.ContainsFunc(scopeWords, func(words string) bool { return strings.Contains(failed.Stderr, words) }) {
		command := readScopeCommand
		if access == writeProjects {
			command = ScopeCommand
		}
		return "", conflict("%s: run `%s` on the server's machine", MissingScope, command)
	}
	if strings.Contains(failed.Stderr, NotFoundWords) {
		return "", &ConflictError{failed.Stderr}
	}
	return "", err
}

type rawTitleAnswer struct {
	Data *rawTitleData `json:"data"`
}

type rawTitleData struct {
	Organization *rawTitleOwner `json:"organization"`
	User         *rawTitleOwner `json:"user"`
}

type rawTitleOwner struct {
	Project *struct {
		Title string `json:"title"`
	} `json:"projectV2"`
}

// The JSON shapes below are those of `gh project … --format json` in gh 2.x.

type rawProject struct {
	ID    string `json:"id"`
	Title string `json:"title" absent:"ok"`
	URL   string `json:"url" absent:"ok"`
}

type rawFields struct {
	Fields []rawField `json:"fields" absent:"ok"`
}

type rawField struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	rawFieldOptions
}

type rawItems struct {
	Items []rawItem `json:"items" absent:"ok"`
}

type rawItem struct {
	ID    string `json:"id"`
	Title string `json:"title" absent:"ok"`

	// Status is the status option's name, when the item has one.
	Status  *string     `json:"status"`
	Content *rawContent `json:"content"`
}

type rawContent struct {
	Type   string  `json:"type" absent:"ok"`
	Number *uint32 `json:"number"`

	// Repository is `owner/name`.
	Repository *string `json:"repository"`
	URL        *string `json:"url"`
}

func (raw rawItem) item(statuses []proto.ProjectStatus) proto.ProjectItem {
	content := orZero(raw.Content)
	item := proto.ProjectItem{
		ID:         raw.ID,
		Title:      raw.Title,
		Repository: content.Repository,
		Number:     content.Number,
		URL:        secureLink(content.URL),
		Sessions:   []proto.LinkedSession{},
	}
	for _, status := range statuses {
		if raw.Status != nil && status.Name == *raw.Status {
			item.StatusID = &status.ID
			break
		}
	}
	switch content.Type {
	case "Issue":
		item.Kind = new(proto.WorkKindIssue)
	case "PullRequest":
		item.Kind = new(proto.WorkKindPullRequest)
	}
	return item
}
