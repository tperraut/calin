package repos

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"unicode/utf8"

	"calin/internal/core/settings"
	"calin/internal/text"
	"go.yaml.in/yaml/v4"
)

const HomeFilePath = ".calin/repos.yaml"

type Declared struct {
	Name       string
	URL, Setup *string
	Checks     []string
	Clean      *string
	Branches
}
type Set struct {
	Name    string
	Members []string
}
type HomeFile struct {
	Repos   []Declared
	Sets    []Set
	Skipped []string
}

func nameProblem(name string) string {
	switch {
	case name == "":
		return "must not be empty"
	case name == "." || name == "..":
		return "must not be . or .."
	case strings.ContainsAny(name, "/\\\x00"):
		return "must not contain a path separator"
	}
	return ""
}

func ReadHomeFile(home string) (HomeFile, error) {
	data, err := os.ReadFile(home + "/" + HomeFilePath)
	if os.IsNotExist(err) {
		return HomeFile{}, fmt.Errorf("the home repo has no %s", HomeFilePath)
	}
	if err != nil {
		return HomeFile{}, fmt.Errorf("%s cannot be read: %s", HomeFilePath, text.OSError(err))
	}
	if !utf8.Valid(data) {
		return HomeFile{}, fmt.Errorf("%s cannot be read: stream did not contain valid UTF-8", HomeFilePath)
	}
	f, err := Parse(string(data))
	if err != nil {
		return HomeFile{}, fmt.Errorf("%s does not parse: %w", HomeFilePath, err)
	}
	return f, nil
}

func Parse(src string) (HomeFile, error) {
	var file HomeFile
	if rest, ok := strings.CutPrefix(src, "%YAML 1.2"); ok {
		src = "%YAML 1.1" + rest
	}
	for {
		loader, err := yaml.NewLoader(strings.NewReader(src))
		if err != nil {
			return HomeFile{}, yamlProblem(err)
		}
		var doc yaml.Node
		err = loader.Load(&doc)
		if err == io.EOF {
			return file, nil
		}
		if e, ok := errors.AsType[*yaml.LoadError](err); ok && e.Message == "found a comment without preceding whitespace" {
			runes := []rune(src)
			i := e.Mark.Index
			if i > 0 && i < len(runes) && runes[i-1] == '}' && runes[i] == '#' {
				src = string(runes[:i]) + " " + string(runes[i:])
				continue
			}
		}
		if err == nil {
			err = file.read(doc.Content[0])
		}
		if err != nil {
			return HomeFile{}, yamlProblem(err)
		}
		if loader.Load(&doc) != io.EOF {
			return HomeFile{}, fmt.Errorf("deserializing from YAML containing more than one document is not supported")
		}
		return file, nil
	}
}
func deref(n *yaml.Node) *yaml.Node {
	if n.Kind == yaml.AliasNode {
		return n.Alias
	}
	return n
}
func mapping(n *yaml.Node, path, kind string, visit func(string, *yaml.Node) error) error {
	n = deref(n)
	if n.Tag == "!!null" {
		return nil
	}
	if n.Kind != yaml.MappingNode {
		return expected(path, n, kind)
	}
	for i := 0; i < len(n.Content); i += 2 {
		k := deref(n.Content[i])
		if k.Kind != yaml.ScalarNode {
			return expected(path, k, "a string")
		}
		if err := visit(k.Value, deref(n.Content[i+1])); err != nil {
			return err
		}
	}
	return nil
}
func (f *HomeFile) read(root *yaml.Node) error {
	seen := map[string]bool{}
	return mapping(root, "", "struct RawFile", func(k string, n *yaml.Node) error {
		if k != "repos" && k != "sets" {
			return nil
		}
		if seen[k] {
			return at("", root, "duplicate field `"+k+"`")
		}
		seen[k] = true
		names := map[string]bool{}
		return mapping(n, k, "a mapping of names", func(name string, v *yaml.Node) error {
			if k == "sets" {
				members, e := sequence("sets."+name, v)
				if e != nil {
					return e
				}
				if !names[name] {
					f.Sets = append(f.Sets, Set{name, members})
				}
			} else {
				d := Declared{Name: name}
				if err := d.read(v); err != nil {
					return err
				}
				if why := nameProblem(name); why != "" {
					f.Skipped = append(f.Skipped, "repo "+text.Quote(name)+": "+why)
				} else if names[name] {
					f.Skipped = append(f.Skipped, "repo "+name+" is declared twice")
				} else {
					f.Repos = append(f.Repos, d)
				}
			}
			names[name] = true
			return nil
		})
	})
}
func sequence(path string, n *yaml.Node) ([]string, error) {
	if n.Tag == "!!null" {
		return nil, nil
	}
	if n.Kind != yaml.SequenceNode {
		return nil, expected(path, n, "a sequence")
	}
	var out []string
	for i, item := range n.Content {
		v := deref(item)
		if v.Kind != yaml.ScalarNode {
			return nil, expected(fmt.Sprintf("%s[%d]", path, i), v, "a string")
		}
		out = append(out, v.Value)
	}
	return out, nil
}
func (d *Declared) read(n *yaml.Node) error {
	seen := map[string]bool{}
	fields := map[string]**string{"url": &d.URL, "setup": &d.Setup, "clean": &d.Clean}
	for _, k := range d.Branches.keys() {
		fields[k.key] = k.branch
	}
	path := "repos." + d.Name
	return mapping(n, path, "struct RawRepo", func(key string, value *yaml.Node) error {
		dest := fields[key]
		if dest == nil && key != "checks" {
			return nil
		}
		if seen[key] {
			return at(path, n, "duplicate field `"+key+"`")
		}
		seen[key] = true
		if value.Tag == "!!null" {
			return nil
		}
		if dest != nil {
			if value.Kind != yaml.ScalarNode {
				return expected(path+"."+key, value, "a string")
			}
			*dest = settings.Filled(&value.Value)
			return nil
		}
		checks := []*yaml.Node{value}
		if value.Kind == yaml.SequenceNode {
			checks = value.Content
		}
		for _, check := range checks {
			check = deref(check)
			if !checkString(check) {
				return at(path, n, "data did not match any variant of untagged enum Checks")
			}
			if s := settings.Filled(&check.Value); s != nil {
				d.Checks = append(d.Checks, *s)
			}
		}
		return nil
	})
}

func checkString(n *yaml.Node) bool {
	if n.Kind != yaml.ScalarNode {
		return false
	}
	switch n.Tag {
	case "!!str", "!!timestamp", "!!merge":
		return true
	case "!!int":
		s := strings.TrimLeft(n.Value, "-+")
		return n.Style&yaml.TaggedStyle == 0 && (strings.Contains(s, "_") || len(s) > 1 && s[0] == '0' && s[1] >= '0' && s[1] <= '9')
	}
	return false
}
