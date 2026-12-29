package repos

import (
	"calin/internal/core"
	"calin/internal/git"
	"errors"
	"reflect"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

func editable(home string) (string, *string, error) {
	file, err := git.ReadFile(home, HomeFilePath, 1<<20)
	if _, ok := errors.AsType[*git.NotFoundError](err); ok {
		return "", nil, nil
	}
	if err != nil {
		return "", nil, core.GitFailure(err)
	}
	if file.Text == nil {
		return "", nil, core.Errorf(core.Conflict, "%s is not a text file Calin can edit.", HomeFilePath)
	}
	return *file.Text, &file.Hash, nil
}
func parsed(src string) (HomeFile, error) {
	v, err := Parse(src)
	if err != nil {
		return HomeFile{}, core.Errorf(core.Conflict, "%s does not parse: %s. Fix it first.", HomeFilePath, err)
	}
	return v, nil
}
func AddToFile(home string, repos []Found, roots []string) ([]string, error) {
	src, hash, err := editable(home)
	if err != nil {
		return nil, err
	}
	before, err := parsed(src)
	if err != nil {
		return nil, err
	}
	taken := map[string]bool{}
	for _, d := range before.Repos {
		taken[d.Name] = true
	}
	named := slices.Clone(repos)
	var names []string
	for i := range named {
		named[i].unique(taken)
		names = append(names, named[i].Name)
	}
	var after string
	if hash == nil {
		after = Render(named, roots)
	} else {
		after, err = withEntries(src, named)
		if err != nil {
			return nil, err
		}
		if err = checkKept(before.Repos, after, names); err != nil {
			return nil, err
		}
	}
	if _, err = git.WriteFile(home, HomeFilePath, after, hash); err != nil {
		return nil, core.GitFailure(err)
	}
	return names, nil
}
func checkKept(before []Declared, src string, names []string) error {
	refuse := func(why string) error {
		return core.Errorf(core.Conflict, "Calin could not add to %s without changing it (%s); nothing was written. Add the repos by hand.", HomeFilePath, why)
	}
	after, err := Parse(src)
	if err != nil {
		return refuse(err.Error())
	}
	byName := map[string]Declared{}
	for _, v := range after.Repos {
		byName[v.Name] = v
	}
	for _, d := range before {
		if !reflect.DeepEqual(byName[d.Name], d) {
			return refuse("a repo it declares would change")
		}
	}
	for _, name := range names {
		if _, ok := byName[name]; !ok {
			return refuse("an added repo would not be read")
		}
	}
	return nil
}
func splitLines(s string) []string {
	var lines []string
	for line := range strings.Lines(s) {
		if rest, ok := strings.CutSuffix(line, "\n"); ok {
			line = strings.TrimSuffix(rest, "\r")
		}
		lines = append(lines, line)
	}
	return lines
}

type block struct {
	start, last   int
	indent, value string
}

func repoBlock(lines []string) block {
	for i, line := range lines {
		rest, ok := strings.CutPrefix(line, "repos:")
		if !ok || rest != "" && !strings.ContainsRune(" \t#", rune(rest[0])) {
			continue
		}
		b := block{start: i, last: i, value: strings.TrimSpace(rest)}
		for j := i + 1; j < len(lines); j++ {
			line = lines[j]
			first, _ := utf8.DecodeRuneInString(line)
			if line != "" && !unicode.IsSpace(first) && first != '#' {
				break
			}
			left := strings.TrimLeftFunc(line, unicode.IsSpace)
			if left == "" {
				continue
			}
			if strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t") {
				b.last = j
			}
			if b.indent == "" && !strings.HasPrefix(left, "#") {
				b.indent = line[:len(line)-len(left)]
			}
		}
		if b.indent == "" {
			b.indent = "  "
		}
		return b
	}
	return block{start: -1}
}
func (b block) inline() bool { return b.value != "" && !strings.HasPrefix(b.value, "#") }
func withEntries(src string, found []Found) (string, error) {
	lines := splitLines(src)
	b := repoBlock(lines)
	if b.start < 0 {
		if src != "" && !strings.HasSuffix(src, "\n") {
			src += "\n"
		}
		return src + "\nrepos:\n" + entries(found, "  "), nil
	}
	if b.inline() {
		return "", core.Errorf(core.Conflict, "%s lists its repos on the `repos:` line itself (%s); Calin adds one entry per line only. Rewrite it as one entry per line, then add again.", HomeFilePath, b.value)
	}
	out := strings.Join(lines[:b.last+1], "\n") + "\n" + entries(found, b.indent)
	if b.last+1 < len(lines) {
		out += strings.Join(lines[b.last+1:], "\n")
		if strings.HasSuffix(src, "\n") {
			out += "\n"
		}
	}
	return out, nil
}
