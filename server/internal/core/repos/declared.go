package repos

import (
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
	loader, err := yaml.NewLoader(strings.NewReader(src))
	if err == nil {
		var doc yaml.Node
		err = loader.Load(&doc)
		if err == io.EOF {
			return file, nil
		}
		if err == nil {
			err = file.read(doc.Content[0])
		}
		if err == nil {
			if e := loader.Load(&doc); e != io.EOF {
				err = fmt.Errorf("multiple YAML documents detected; use from_str_multiple or from_str_multiple_with_options")
			}
		}
	}
	if err != nil {
		return HomeFile{}, fmt.Errorf("%s", strings.Join(strings.Fields(err.Error()), " "))
	}
	return file, nil
}
func deref(n *yaml.Node) *yaml.Node {
	if n.Kind == yaml.AliasNode {
		return n.Alias
	}
	return n
}
func mapping(n *yaml.Node, visit func(string, *yaml.Node) error) error {
	n = deref(n)
	if n.Tag == "!!null" {
		return nil
	}
	if n.Kind != yaml.MappingNode {
		return fmt.Errorf("expected a mapping of names at line %d column %d", n.Line, n.Column)
	}
	for i := 0; i < len(n.Content); i += 2 {
		k := deref(n.Content[i])
		if k.Kind != yaml.ScalarNode {
			return fmt.Errorf("expected a name at line %d column %d", k.Line, k.Column)
		}
		if err := visit(k.Value, deref(n.Content[i+1])); err != nil {
			return err
		}
	}
	return nil
}
func (f *HomeFile) read(root *yaml.Node) error {
	seen := map[string]bool{}
	return mapping(root, func(k string, n *yaml.Node) error {
		if k != "repos" && k != "sets" {
			return nil
		}
		if seen[k] {
			return fmt.Errorf("duplicate field %s", text.Quote(k))
		}
		seen[k] = true
		names := map[string]bool{}
		return mapping(n, func(name string, v *yaml.Node) error {
			if k == "sets" {
				members, e := sequence(v)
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
func sequence(n *yaml.Node) ([]string, error) {
	if n.Tag == "!!null" {
		return nil, nil
	}
	if n.Kind != yaml.SequenceNode {
		return nil, fmt.Errorf("expected a sequence at line %d column %d", n.Line, n.Column)
	}
	var out []string
	for _, item := range n.Content {
		v := deref(item)
		if v.Kind != yaml.ScalarNode {
			return nil, fmt.Errorf("expected a string at line %d column %d", v.Line, v.Column)
		}
		out = append(out, v.Value)
	}
	return out, nil
}
func (d *Declared) read(n *yaml.Node) error {
	seen := map[string]bool{}
	fields := map[string]**string{"url": &d.URL, "setup": &d.Setup, "clean": &d.Clean}
	return mapping(n, func(key string, value *yaml.Node) error {
		dest := fields[key]
		if dest == nil && key != "checks" {
			return nil
		}
		if seen[key] {
			return fmt.Errorf("duplicate field %s", text.Quote(key))
		}
		seen[key] = true
		if value.Tag == "!!null" {
			return nil
		}
		if dest != nil {
			if value.Kind != yaml.ScalarNode {
				return fmt.Errorf("expected a string at line %d column %d", value.Line, value.Column)
			}
			*dest = settings.Filled(&value.Value)
			return nil
		}
		checks := []string{value.Value}
		if value.Kind != yaml.ScalarNode {
			var err error
			checks, err = sequence(value)
			if err != nil {
				return err
			}
		} else if value.Tag != "!!str" {
			return fmt.Errorf("expected a check or list of checks")
		}
		for _, check := range checks {
			if s := settings.Filled(&check); s != nil {
				d.Checks = append(d.Checks, *s)
			}
		}
		return nil
	})
}
