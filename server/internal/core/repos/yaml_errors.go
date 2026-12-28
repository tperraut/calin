package repos

import (
	"errors"
	"fmt"
	"strings"

	"calin/internal/text"
	"go.yaml.in/yaml/v4"
)

func position(line, column int) string {
	if line <= 1 && column <= 1 {
		return ""
	}
	return fmt.Sprintf(" at line %d column %d", line, column)
}

func yamlProblem(err error) error {
	var syntax *yaml.LoadError
	message := err.Error()
	if errors.As(err, &syntax) {
		message = syntax.Message + position(syntax.Mark.Line, syntax.Mark.Column)
		if syntax.ContextMsg != "" {
			message += ", " + syntax.ContextMsg + position(syntax.ContextMark.Line, syntax.ContextMark.Column)
		}
	}
	return errors.New(strings.Join(strings.Fields(message), " "))
}

func at(path string, n *yaml.Node, message string) error {
	if path != "" {
		message = path + ": " + message
	}
	return errors.New(message + position(n.Line, n.Column))
}

func expected(path string, n *yaml.Node, kind string) error {
	return at(path, n, fmt.Sprintf("invalid type: %s, expected %s", yamlType(n), kind))
}

func yamlType(n *yaml.Node) string {
	if n.Kind == yaml.MappingNode {
		return "map"
	}
	if n.Kind == yaml.SequenceNode {
		return "sequence"
	}
	switch n.Tag {
	case "!!int":
		return "integer `" + n.Value + "`"
	case "!!bool":
		return "boolean `" + strings.ToLower(n.Value) + "`"
	case "!!float":
		return "floating point `" + n.Value + "`"
	}
	return "string " + text.Quote(n.Value)
}
