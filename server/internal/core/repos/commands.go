package repos

import (
	"calin/internal/core"
	"calin/internal/core/settings"
	"calin/internal/git"
	"calin/internal/proto"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

type Edit struct {
	Key    proto.RepoCommandKey
	Values []string
}

// SetEntry writes the edited commands and branches of one entry of repos.yaml. An absent branch stays
// as it is, a blank one is removed.
func SetEntry(home, name string, edits []Edit, branches Branches) error {
	src, hash, e := editable(home)
	if e != nil {
		return e
	}
	if hash == nil {
		return core.Errorf(core.Conflict, "the home repo has no %s", HomeFilePath)
	}
	after, e := WithEntry(src, name, edits, branches)
	if e != nil {
		return e
	}
	_, e = git.WriteFile(home, HomeFilePath, after, hash)
	return core.GitFailure(e)
}
func hidden(r rune) bool {
	return unicode.IsControl(r) || r >= 0x200b && r <= 0x200f || r >= 0x2028 && r <= 0x202e || r >= 0x2066 && r <= 0x2069 || r == 0xfeff
}
func CheckCommands(key proto.RepoCommandKey, values []string) ([]string, error) {
	var kept []string
	for _, v := range values {
		v = strings.TrimSpace(v)
		if v == "" {
			continue
		}
		if strings.ContainsFunc(v, hidden) {
			return nil, core.Errorf(core.Invalid, "a command is one line of visible text, without tabs or control characters")
		}
		if utf8.RuneCountInString(v) > 2000 {
			return nil, core.Errorf(core.Invalid, "a command is at most 2000 characters")
		}
		kept = append(kept, v)
	}
	most := 1
	if key == proto.RepoCommandKeyChecks {
		most = 50
	}
	if len(kept) > most {
		return nil, core.Errorf(core.Invalid, "%s holds at most %d command(s)", key, most)
	}
	return kept, nil
}
func WithEntry(src, name string, edits []Edit, branches Branches) (string, error) {
	edits = slices.Clone(edits)
	for i, e := range edits {
		values, err := CheckCommands(e.Key, e.Values)
		if err != nil {
			return "", err
		}
		edits[i].Values = values
	}
	expected, err := parsed(src)
	if err != nil {
		return "", err
	}
	i := slices.IndexFunc(expected.Repos, func(d Declared) bool { return d.Name == name })
	if i < 0 {
		return "", core.Errorf(core.Conflict, "%s does not declare %s.", HomeFilePath, name)
	}
	lines := splitLines(src)
	b := repoBlock(lines)
	entry, err := b.entry(lines, name)
	if err != nil {
		return "", err
	}
	d := &expected.Repos[i]
	declared := d.Branches.keys()
	for i, k := range branches.keys() {
		wanted := settings.Filled(*k.branch)
		if *k.branch == nil || reflect.DeepEqual(wanted, *declared[i].branch) {
			continue
		}
		value := ""
		if wanted != nil {
			value = Scalar(*wanted)
		}
		lines = setKey(lines, entry, len(b.indent), k.key, value)
		*declared[i].branch = wanted
	}
	for _, e := range edits {
		if slices.Equal(d.command(e.Key), e.Values) {
			continue
		}
		lines = setKey(lines, entry, len(b.indent), string(e.Key), e.yaml())
		d.setCommand(e)
	}
	after := strings.Join(lines, "\n")
	if strings.HasSuffix(src, "\n") || src == "" {
		after += "\n"
	}
	file, err := Parse(after)
	if err != nil || !reflect.DeepEqual(expected.Repos, file.Repos) || !reflect.DeepEqual(expected.Sets, file.Sets) {
		return "", core.Errorf(core.Conflict, "Calin could not edit %s in %s without changing something else; nothing was written. Edit it by hand.", name, HomeFilePath)
	}
	return after, nil
}

func (d *Declared) command(key proto.RepoCommandKey) []string {
	one := func(command *string) []string {
		if command == nil {
			return nil
		}
		return []string{*command}
	}
	switch key {
	case proto.RepoCommandKeySetup:
		return one(d.Setup)
	case proto.RepoCommandKeyClean:
		return one(d.Clean)
	case proto.RepoCommandKeyChecks:
		return d.Checks
	}
	return nil
}

func (d *Declared) setCommand(e Edit) {
	var first *string
	if len(e.Values) > 0 {
		first = &e.Values[0]
	}
	switch e.Key {
	case proto.RepoCommandKeySetup:
		d.Setup = first
	case proto.RepoCommandKeyClean:
		d.Clean = first
	case proto.RepoCommandKeyChecks:
		d.Checks = e.Values
	}
}

func indent(line string) int { return len(line) - len(strings.TrimLeft(line, " \t")) }
func keyAt(line, head string, depth int) bool {
	if indent(line) != depth {
		return false
	}
	rest, ok := strings.CutPrefix(line[depth:], head)
	return ok && (rest == "" || rest[0] == ' ' || rest[0] == '\t')
}
func (b block) entry(lines []string, name string) (int, error) {
	refuse := func(why string) error {
		return core.Errorf(core.Conflict, "%s %s; Calin edits an entry written one key per line only. Rewrite it that way, or edit it by hand.", HomeFilePath, why)
	}
	if b.start < 0 {
		return 0, refuse("has no `repos:` block on a line of its own")
	}
	if b.inline() {
		return 0, refuse(fmt.Sprintf("lists its repos on the `repos:` line (%s)", b.value))
	}
	head := name + ":"
	for i := b.start + 1; i <= b.last; i++ {
		if !keyAt(lines[i], head, len(b.indent)) {
			continue
		}
		end := len(b.indent) + len(head)
		rest := strings.TrimSpace(lines[i][end:])
		if rest == "" || rest[0] == '#' {
			return i, nil
		}
		comment, ok := strings.CutPrefix(rest, "{}")
		comment = strings.TrimLeftFunc(comment, unicode.IsSpace)
		if !ok || comment != "" && comment[0] != '#' {
			return 0, refuse("declares " + name + " on one line")
		}
		lines[i] = lines[i][:end]
		if comment != "" {
			lines[i] += "  " + comment
		}
		return i, nil
	}
	return 0, refuse("names " + name + " in a form Calin does not read line by line")
}
func (e Edit) yaml() string {
	switch {
	case len(e.Values) == 0:
		return ""
	case e.Key == proto.RepoCommandKeyChecks:
		return "[" + list(e.Values, Scalar) + "]"
	}
	return Scalar(e.Values[0])
}

func listItem(text string) bool {
	rest, ok := strings.CutPrefix(text, "-")
	return ok && (rest == "" || rest[0] == ' ' || rest[0] == '\t')
}

func blankOrComment(line string) bool {
	text := strings.TrimSpace(line)
	return text == "" || text[0] == '#'
}

// setKey writes key of the entry at line entry as value, or removes it when value is "".
func setKey(lines []string, entry, depth int, key, value string) []string {
	last, child := entry, 0
	for i := entry + 1; i < len(lines); i++ {
		trim := strings.TrimSpace(lines[i])
		if trim == "" {
			continue
		}
		width := indent(lines[i])
		if width <= depth {
			break
		}
		last = i
		if child == 0 && trim[0] != '#' {
			child = width
		}
	}
	if child == 0 {
		child = max(depth*2, depth+1)
	}
	head := key + ":"
	start := entry + 1
	for start <= last && !keyAt(lines[start], head, child) {
		start++
	}
	end := start
	if start <= last {
		end++
		for end <= last {
			line := lines[end]
			n := indent(line)
			if strings.TrimSpace(line) != "" && n <= child && !(n == child && listItem(line[n:])) {
				break
			}
			end++
		}
		for end > start+1 && blankOrComment(lines[end-1]) {
			end--
		}
	}
	if value == "" {
		return slices.Delete(lines, start, end)
	}
	return slices.Replace(lines, start, end, strings.Repeat(" ", child)+head+" "+value)
}
