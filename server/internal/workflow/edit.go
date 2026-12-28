package workflow

import (
	"cmp"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"go.yaml.in/yaml/v4"
)

func HasComments(source string) bool {
	var doc yaml.Node
	_ = yaml.Load([]byte(parserInput(source)), &doc)
	return comments(&doc)
}

func comments(n *yaml.Node) bool {
	if n.HeadComment != "" || n.FootComment != "" || n.LineComment != "" {
		return true
	}
	for _, child := range n.Content {
		if comments(child) {
			return true
		}
	}
	return false
}

func RenderDraft(draft jsontext.Value) (string, error) {
	if draft.Kind() != '{' {
		return "", errors.New("a workflow draft is a JSON object")
	}
	root, err := draftNode(draft, topKeys)
	if err != nil {
		return "", err
	}
	const marker = '\ue000'
	var replaced []rune
	var mask func(*yaml.Node)
	mask = func(n *yaml.Node) {
		n.Value = strings.Map(func(r rune) rune {
			if r > 0xffff || r == marker {
				replaced = append(replaced, r)
				return marker
			}
			return r
		}, n.Value)
		for _, child := range n.Content {
			mask(child)
		}
	}
	mask(root)
	out, err := yaml.Dump(root, yaml.WithLineWidth(-1))
	if err != nil {
		return "", fmt.Errorf("the draft cannot be written as YAML: %w", err)
	}
	return strings.Map(func(r rune) rune {
		if r == marker {
			r, replaced = replaced[0], replaced[1:]
		}
		return r
	}, string(out)), nil
}

func innerOrder(key string) []string {
	switch key {
	case "nodes":
		return []string{"id", "type"}
	case "edges":
		return edgeKeys
	case "branches":
		return branchKeys
	}
	return nil
}

func draftNode(data jsontext.Value, order []string) (*yaml.Node, error) {
	var n yaml.Node
	switch data.Kind() {
	case jsontext.KindBeginObject:
		var fields map[string]jsontext.Value
		if err := json.Unmarshal(data, &fields); err != nil {
			return nil, err
		}
		n.Kind = yaml.MappingNode
		rank := func(s string) int {
			if i := slices.Index(order, s); i >= 0 {
				return i
			}
			return len(order)
		}
		keys := slices.SortedFunc(maps.Keys(fields), func(a, b string) int { return cmp.Or(rank(a)-rank(b), strings.Compare(a, b)) })
		for _, key := range keys {
			item, err := draftNode(fields[key], innerOrder(key))
			if err != nil {
				return nil, err
			}
			n.Content = append(n.Content, draftString(key), item)
		}
	case jsontext.KindBeginArray:
		var items []jsontext.Value
		if err := json.Unmarshal(data, &items); err != nil {
			return nil, err
		}
		n.Kind = yaml.SequenceNode
		for _, item := range items {
			value, err := draftNode(item, order)
			if err != nil {
				return nil, err
			}
			n.Content = append(n.Content, value)
		}
	case jsontext.KindString:
		var value string
		if err := json.Unmarshal(data, &value); err != nil {
			return nil, err
		}
		return draftString(value), nil
	case jsontext.KindInvalid, jsontext.KindEndObject, jsontext.KindEndArray:
		return nil, errors.New("invalid draft value")
	case jsontext.KindNull, jsontext.KindTrue, jsontext.KindFalse, jsontext.KindNumber:
		n.Kind = yaml.ScalarNode
		n.Value = string(data)
	}
	return &n, nil
}

func draftString(value string) *yaml.Node {
	n := &yaml.Node{Kind: yaml.ScalarNode, Value: value}
	if strings.Contains(value, "\n") {
		n.Style = yaml.LiteralStyle
		if strings.Contains(value, " \n") || strings.HasSuffix(value, " ") {
			n.Style = yaml.DoubleQuotedStyle
		}
	} else if v := (raw{value: value, kind: "a string"}); v.resolve("") != "" || v.kind != "a string" {
		n.Style = yaml.SingleQuotedStyle
	}
	return n
}
