package workflow

import (
	"fmt"
	"io"
	"slices"
	"strings"
	"unicode/utf8"

	"go.yaml.in/yaml/v4"
)

type raw struct {
	line, column int
	kind, value  string
	children     []*raw
}

type yamlReader struct {
	replayed, replayLimit                        int
	lines                                        []string
	nodes, aliases, anchors, scalarBytes, merges int
	active                                       map[*yaml.Node]bool
	use, definition                              *yaml.Node
}

func read(src string) (*raw, *Problem) {
	return readLimited(src, 0)
}

func readLimited(src string, limit int) (*raw, *Problem) {
	r := yamlReader{replayLimit: limit, lines: strings.Split(src, "\n"), active: map[*yaml.Node]bool{}}
	loader, err := yaml.NewLoader(strings.NewReader(parserInput(src)))
	if err != nil {
		return nil, r.syntax(err)
	}
	var doc yaml.Node
	if err = loader.Load(&doc); err == io.EOF {
		return &raw{kind: "null"}, nil
	} else if err != nil {
		return nil, r.syntax(err)
	}
	root, p := r.visit(doc.Content[0], 0)
	if p != nil {
		return nil, p
	}
	var more yaml.Node
	if err = loader.Load(&more); err == nil {
		n := more.Content[0]
		if n.Tag == "!!null" && n.Value == "" {
			n.Line = more.Line
			n.Column = more.Column + 3
		}
		return nil, invalid(n.Line, n.Column, "multiple YAML documents detected; use from_str_multiple or from_str_multiple_with_options")
	} else if err != io.EOF {
		return nil, r.syntax(err)
	}
	if r.aliases >= 100 && r.aliases > 10*r.anchors {
		return nil, invalid(len(r.lines), utf8.RuneCountInString(r.lines[len(r.lines)-1])+1, fmt.Sprintf("budget breached: AliasAnchorRatio { aliases: %d, anchors: %d }", r.aliases, r.anchors))
	}
	return root, nil
}

func (r *yamlReader) visit(n *yaml.Node, depth int) (*raw, *Problem) {
	if n.Kind == yaml.AliasNode {
		if r.active[n.Alias] {
			return nil, invalid(n.Line, n.Column, "recursive references require weak recursion types")
		}
		oldUse, oldDef := r.use, r.definition
		if oldUse == nil {
			r.aliases++
			if r.aliases > 50000 {
				return nil, invalid(n.Line, n.Column, "budget breached: Aliases { aliases: 50001 }")
			}
			r.use = n
			r.definition = n.Alias
		}
		v, p := r.visit(n.Alias, depth)
		r.use, r.definition = oldUse, oldDef
		if p == nil {
			v.line = n.Line
			v.column = n.Column
		}
		return v, p
	}
	if n.Anchor != "" && r.use == nil {
		r.anchors++
	}
	if p := r.budget(n, depth); p != nil {
		return nil, p
	}
	v := &raw{line: n.Line, column: n.Column, value: n.Value}
	if n.Kind == yaml.ScalarNode {
		return r.scalar(n, v)
	}
	if p := r.collectionTag(n); p != nil {
		return nil, p
	}
	r.active[n] = true
	defer delete(r.active, n)
	if n.Kind == yaml.MappingNode {
		return r.mapping(n, v, depth)
	}
	v.kind = "a list"
	for _, item := range n.Content {
		child, p := r.visit(item, depth+1)
		if p != nil {
			return nil, p
		}
		v.children = append(v.children, child)
	}
	return v, nil
}

func (r *yamlReader) budget(n *yaml.Node, depth int) *Problem {
	if r.use != nil && r.replayLimit > 0 {
		r.replayed++
		if n.Kind != yaml.ScalarNode {
			r.replayed++
		}
		if r.replayed > r.replayLimit {
			return invalid(r.use.Line, r.use.Column, fmt.Sprintf("alias replay limit exceeded: total_replayed_events=%d > %d", r.replayed, r.replayLimit))
		}
	}
	r.nodes++
	r.scalarBytes += len(n.Value)
	var reason string
	switch {
	case depth >= 64 && n.Kind != yaml.ScalarNode:
		reason = fmt.Sprintf("Depth { depth: %d }", depth+1)
	case r.nodes > 250000:
		reason = "Nodes { nodes: 250001 }"
	case r.scalarBytes > 64<<20:
		reason = fmt.Sprintf("ScalarBytes { total_scalar_bytes: %d }", r.scalarBytes)
	case r.anchors > 50000:
		reason = "Anchors { anchors: 50001 }"
	case r.merges > 10000:
		reason = "MergeKeys { merge_keys: 10001 }"
	default:
		return nil
	}
	p := invalid(n.Line, n.Column, "budget breached: "+reason)
	if r.use != nil {
		d := r.definition
		p.Message += fmt.Sprintf(" (defined at line %d, column %d) (used at line %d, column %d)", d.Line, r.valueColumn(d), r.use.Line, r.use.Column)
		p.Line = &r.use.Line
	}
	return p
}

func (r *yamlReader) mapping(n *yaml.Node, v *raw, depth int) (*raw, *Problem) {
	v.kind = "a mapping"
	type scalarKey struct{ kind, value string }
	seen := map[scalarKey]bool{}
	var merged []*raw
	for i := 0; i < len(n.Content); i += 2 {
		k := n.Content[i]
		if k.Kind == yaml.AliasNode && k.Line > 0 && k.Line <= len(r.lines) && strings.HasPrefix(strings.TrimSpace(r.lines[k.Line-1]), "*"+k.Value+":") {
			return nil, invalid(k.Line, k.Column, "simple key expected ':'")
		}
		key, p := r.visit(k, depth+1)
		if p != nil {
			return nil, p
		}
		merge := k.Tag == "!!merge"
		if !merge && k.Kind == yaml.ScalarNode {
			id := scalarKey{key.kind, k.Value}
			if key.kind == "an integer" {
				id.value = key.value
			}
			if seen[id] {
				return nil, invalid(k.Line, r.valueColumn(k), "duplicate mapping key: "+k.Value+", set DuplicateKeyPolicy in Options if acceptable")
			}
			seen[id] = true
		}
		val, p := r.visit(n.Content[i+1], depth+1)
		if p != nil {
			return nil, p
		}
		if !merge {
			v.children = append(v.children, key, val)
			continue
		}
		r.merges++
		items := []*raw{val}
		if val.kind == "a list" {
			items = val.children
		}
		for _, item := range items {
			if item.kind != "a mapping" {
				return nil, invalid(item.line, item.column, "YAML merge value must be mapping or sequence of mappings")
			}
			merged = append(merged, item.children...)
		}
	}
	for i := 0; i < len(merged); i += 2 {
		key := scalarKey{merged[i].kind, merged[i].value}
		if !seen[key] {
			seen[key] = true
			v.children = append(v.children, merged[i], merged[i+1])
		}
	}
	return v, nil
}

func (r *yamlReader) collectionTag(n *yaml.Node) *Problem {
	if n.Style&yaml.TaggedStyle == 0 {
		return nil
	}
	tag := n.ShortTag()
	switch {
	case tag == "!!map" && n.Kind == yaml.MappingNode, tag == "!!seq" && n.Kind == yaml.SequenceNode:
		return nil
	case !slices.Contains([]string{"!!str", "!!int", "!!float", "!!bool", "!!null", "!!binary", "!!timestamp", "!!map", "!!seq"}, tag):
		return nil
	}
	written := tag
	for _, word := range strings.Fields(strings.Join(r.lines[n.Line-1:], "\n")) {
		if strings.HasPrefix(word, "!") {
			written = word
			break
		}
	}
	line, column := n.Line, r.valueColumn(n)
	if n.Style&yaml.FlowStyle == 0 && len(n.Content) > 0 {
		line = n.Content[0].Line
		text := r.lines[line-1]
		column = len(text) - len(strings.TrimLeft(text, " ")) + 1
	}
	return invalid(line, column, "unsupported tag `"+written+"`")
}

func (r *yamlReader) valueColumn(n *yaml.Node) int {
	col := n.Column
	if n.Style&yaml.TaggedStyle == 0 && n.Anchor == "" {
		return col
	}
	line := []rune(r.lines[n.Line-1])
	for col <= len(line) && (line[col-1] == '!' || line[col-1] == '&') {
		for col <= len(line) && line[col-1] != ' ' && line[col-1] != '\t' {
			col++
		}
		for col <= len(line) && (line[col-1] == ' ' || line[col-1] == '\t') {
			col++
		}
	}
	return col
}
