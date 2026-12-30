package git

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"slices"
	"strings"

	"calin/internal/proto"
)

const maxTitleChars = 200

type CreatedItem struct {
	Kind proto.WorkKind

	// Repository is `owner/name`, as in the address.
	Repository string
	Number     uint32
	URL        string

	// Title is the `--title` of the command, when it is plain text.
	Title *string
}

// CreatedByCommand is the items a shell command created, given the output it printed
// (docs/specs/2026-11-29-github-work.md, section 1). Empty when the command does not create
// anything or printed no address for it (`--web`, a failure, a command that only views).
//
// Both strings are untrusted (an agent can print anything, and a file the agent reads can hold any
// URL), so a hit needs both: a command whose own words run `gh pr create`, `gh issue create` or a
// plain `gh api` creation call, and a line of the output that is exactly the address `gh` prints
// for what it made. The number always comes from that line.
func CreatedByCommand(command, output string) []CreatedItem {
	var creations []creation
	visitCommands(command, plainReading, 0, func(program string, args []string) {
		if program == "gh" {
			creations = append(creations, creationsOf(args)...)
		}
	})
	if len(creations) == 0 {
		return nil
	}
	addresses := addressesIn(output)
	var found []CreatedItem
	for _, kind := range []proto.WorkKind{proto.WorkKindPullRequest, proto.WorkKindIssue} {
		var wanted []creation
		var taken []int
		for _, one := range creations {
			if one.kind != kind {
				continue
			}
			wanted = append(wanted, one)
			for at, address := range slices.Backward(addresses) {
				if one.made(address) && !slices.Contains(taken, at) {
					taken = append(taken, at)
					break
				}
			}
		}
		slices.Sort(taken)
		for i, at := range taken {
			item := addresses[at].CreatedItem
			if len(taken) == len(wanted) {
				item.Title = filled(&wanted[i].title)
			}
			found = append(found, item)
		}
	}
	return found
}

type creation struct {
	kind  proto.WorkKind
	title string

	repository string
}

func (c creation) made(address printedAddress) bool {
	if address.Kind != c.kind {
		return false
	}
	if c.repository == "" {
		// `gh pr create` and `gh issue create` print the address, not JSON.
		return !address.json
	}
	return sameName(address.Repository, c.repository)
}

type printedAddress struct {
	CreatedItem
	json bool
}

func addressesIn(output string) []printedAddress {
	var found []printedAddress
	take := func(address string, json bool) {
		if kind, repository, number, ok := ParseWorkURL(address); ok {
			found = append(found, printedAddress{CreatedItem{kind, repository, number, address, nil}, json})
		}
	}
	for _, line := range lines(output) {
		take(strings.TrimSpace(line), false)
	}
	var object map[string]any
	if json.Unmarshal([]byte(output), &object, jsontext.AllowDuplicateNames(true)) == nil {
		address, _ := object["html_url"].(string)
		take(address, true)
	}
	return found
}

// ParseWorkURL reads `https://github.com/<owner>/<repo>/pull/<n>` or `…/issues/<n>`, and nothing
// else: no other host, scheme, path, query or text around it. repository is `<owner>/<repo>`.
func ParseWorkURL(address string) (kind proto.WorkKind, repository string, number uint32, ok bool) {
	path, onGitHub := strings.CutPrefix(address, "https://github.com/")
	parts := strings.Split(path, "/")
	if !onGitHub || len(parts) != 4 || !isRepositoryName(parts[0], parts[1]) {
		return "", "", 0, false
	}
	switch parts[2] {
	case "pull":
		kind = proto.WorkKindPullRequest
	case "issues":
		kind = proto.WorkKindIssue
	default:
		return "", "", 0, false
	}
	number, digits, ok := numberAt(parts[3])
	if !ok || digits != len(parts[3]) {
		return "", "", 0, false
	}
	return kind, parts[0] + "/" + parts[1], number, true
}

func isRepositoryName(owner, repo string) bool {
	return owner != "" && len(owner) <= 39 && nameLength(owner, "-") == len(owner) &&
		repo != "" && len(repo) <= 100 && nameLength(repo, "-_.") == len(repo) && repo != "." && repo != ".."
}

// PullRequestRef names a pull request: the lowercase `owner/name` and the number.
type PullRequestRef struct {
	Repository string
	Number     uint32
}

// PullRequestsIn is the pull requests whose address stands anywhere in text, each once. Untrusted,
// like the text: it says what may be asked about.
func PullRequestsIn(text string) []PullRequestRef {
	var found []PullRequestRef
	for {
		_, after, more := strings.Cut(text, "github.com/")
		if !more {
			return found
		}
		text = after
		parts := strings.SplitN(after, "/", 4)
		if len(parts) < 4 {
			continue
		}
		digits := len(parts[3]) - len(strings.TrimLeft(parts[3], "0123456789"))
		address := "https://github.com/" + strings.Join(parts[:3], "/") + "/" + parts[3][:digits]
		kind, repository, number, ok := ParseWorkURL(address)
		one := PullRequestRef{asciiLower(repository), number}
		if ok && kind == proto.WorkKindPullRequest && !slices.Contains(found, one) {
			found = append(found, one)
		}
	}
}

func creationsOf(args []string) []creation {
	if len(args) < 2 {
		return nil
	}
	group, verb, rest := args[0], args[1], args[2:]
	switch {
	case group == "pr" && verb == "create" && !isDryRun(rest):
		return []creation{{kind: proto.WorkKindPullRequest, title: titleOf(rest)}}
	case group == "issue" && verb == "create":
		return []creation{{kind: proto.WorkKindIssue, title: titleOf(rest)}}
	case group == "api":
		if made, ok := readAPICall(args[1:]).creation(); ok {
			return []creation{made}
		}
	}
	return nil
}

func isDryRun(args []string) bool { return slices.Contains(args, "--dry-run") }

func titleOf(args []string) string { return plainTitle(flagValue(args, "--title", "-t")) }

func flagValue(args []string, names ...string) string {
	for at, word := range args {
		if slices.Contains(names, word) {
			if at+1 < len(args) {
				return args[at+1]
			}
			continue
		}
		name, value, joined := strings.Cut(word, "=")
		if joined && strings.HasPrefix(name, "--") && slices.Contains(names, name) {
			return value
		}
	}
	return ""
}

func plainWord(word string) string {
	if strings.ContainsAny(word, "$`") {
		return ""
	}
	return word
}

func plainTitle(value string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(value), "\n")
	chars := []rune(plainWord(strings.TrimSpace(line)))
	return string(chars[:min(len(chars), maxTitleChars)])
}

type apiCall struct {
	endpoint string
	method   string
	posts    bool
	title    string

	head string
}

func readAPICall(args []string) apiCall {
	var call apiCall
	var method *string
	sendsFields, located := false, false
	for at := 0; at < len(args); at++ {
		word, following := args[at], args[at+1:]
		switch word {
		case "-X", "--method":
			method = nil
			if len(following) > 0 {
				method = &following[0]
			}
			at++
		case "-f", "-F", "--field", "--raw-field":
			sendsFields = true
			if len(following) > 0 {
				call.takeField(following[0])
			}
			at++
		case "--input":
			sendsFields = true
			at++
		case "-H", "--header", "--jq", "-q", "--template", "-t", "--hostname", "--cache", "-p", "--preview":
			at++
		default:
			if value, has := strings.CutPrefix(word, "--method="); has {
				method = &value
			} else if value, has := strings.CutPrefix(word, "-X"); has {
				value = strings.TrimPrefix(value, "=")
				method = &value
			} else if !strings.HasPrefix(word, "-") && !located {
				call.endpoint, located = word, true
			}
		}
	}
	call.method = "GET"
	if method != nil {
		call.method = strings.ToUpper(*method)
	} else if sendsFields {
		call.method = "POST"
	}
	call.posts = call.method == "POST"
	return call
}

func (c *apiCall) takeField(field string) {
	name, value, assigned := strings.Cut(field, "=")
	switch {
	case assigned && name == "title":
		c.title = plainTitle(value)
	case assigned && name == "head":
		c.head = plainWord(value)
	}
}

func (c apiCall) creation() (creation, bool) {
	parts := strings.Split(strings.TrimLeft(c.endpoint, "/"), "/")
	if !c.posts || len(parts) != 4 || parts[0] != "repos" {
		return creation{}, false
	}
	made := creation{title: c.title, repository: parts[1] + "/" + parts[2]}
	switch parts[3] {
	case "pulls":
		made.kind = proto.WorkKindPullRequest
	case "issues":
		made.kind = proto.WorkKindIssue
	default:
		return creation{}, false
	}
	return made, true
}
