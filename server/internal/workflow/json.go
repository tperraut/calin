package workflow

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"slices"
	"strconv"
)

type nodeJSON struct {
	ID     string         `json:"id"`
	Type   NodeType       `json:"type"`
	Fields jsontext.Value `json:",embed"`
}

func (n Node) MarshalJSON() ([]byte, error) {
	fields, err := json.Marshal(n.Kind)
	if err != nil {
		return nil, err
	}
	return json.Marshal(nodeJSON{n.ID, n.Type(), fields})
}

type object map[string]jsontext.Value

func (fields object) required(keys ...string) error {
	for _, key := range keys {
		if fields[key].Kind() == 0 || fields[key].Kind() == 'n' {
			return fmt.Errorf("missing required field %q", key)
		}
	}
	return nil
}

func decodeKind[T NodeKind](b []byte, fields object, keys ...string) (NodeKind, error) {
	var v T
	if err := fields.required(keys...); err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, &v); err != nil {
		return nil, err
	}
	return v, nil
}

func (n *Node) UnmarshalJSON(data []byte) error {
	var fields object
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	if err := fields.required("id", "type"); err != nil {
		return err
	}
	var h nodeJSON
	if err := json.Unmarshal(fields["id"], &h.ID); err != nil {
		return err
	}
	if err := json.Unmarshal(fields["type"], &h.Type); err != nil {
		return err
	}
	var k NodeKind
	var err error
	switch h.Type {
	case TypeStart:
		k = StartNode{}
	case TypeEnd:
		k, err = decodeKind[EndNode](data, fields, "status")
		if err == nil && k.(EndNode).Status != Success && k.(EndNode).Status != Failed {
			return fmt.Errorf("invalid end status")
		}
	case TypeAgent:
		for _, key := range []string{"fresh", "verdicts"} {
			if fields[key].Kind() == jsontext.KindNull {
				return fmt.Errorf("invalid null for %q", key)
			}
		}
		k, err = decodeKind[AgentNode](data, fields, "prompt")
	case TypeCheck:
		k, err = decodeKind[CheckNode](data, fields, "timeout_seconds")
	case TypeLoop:
		k, err = decodeKind[LoopNode](data, fields, "max")
	case TypeGate:
		k, err = decodeKind[GateNode](data, fields, "message")
	case TypeAsk:
		k, err = decodeKind[AskNode](data, fields, "question")
	case TypeParallel:
		k, err = decodeKind[ParallelNode](data, fields, "branches")
	case TypeCommit:
		k, err = decodeKind[CommitNode](data, fields, "message")
	case TypeShip:
		k, err = decodeKind[ShipNode](data, fields, "draft")
	default:
		return fmt.Errorf("unknown node type %q", h.Type)
	}
	if err == nil {
		*n = Node{h.ID, k}
	}
	return err
}

func (w *Workflow) UnmarshalJSON(data []byte) error {
	var fields object
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	if err := fields.required("id", "version", "name", "nodes", "edges"); err != nil {
		return err
	}
	for k := range fields {
		if k != "id" && !slices.Contains(topKeys, k) {
			return fmt.Errorf("unknown workflow field %q", k)
		}
	}
	type repr Workflow
	var v repr
	if err := json.Unmarshal(data, &v); err != nil {
		return err
	}
	d := draft{Workflow: Workflow(v), version: strconv.Itoa(int(v.Version))}
	for _, n := range v.Nodes {
		l := nodeLocation(n.ID)
		if k, ok := n.Kind.(ParallelNode); ok {
			for _, b := range k.Branches {
				l.branches = append(l.branches, location{what: l.what + ": branch " + quoteID(b.ID), subject: l.subject})
			}
		}
		d.nodes = append(d.nodes, l)
	}
	for i, e := range v.Edges {
		from := e.From + "." + e.Port
		d.Edges[i].From = from
		d.edges = append(d.edges, location{what: "edge " + quoteID(from+" -> "+e.To), subject: Subject{Kind: "edge", Index: &i}})
	}
	d.validate()
	if len(d.p) > 0 {
		return d.p
	}
	*w = d.Workflow
	return nil
}

func quoteID(s string) string { return "`" + s + "`" }

func (c CheckCommand) MarshalJSON() ([]byte, error) {
	if c.Kind == "repo_defaults" {
		return []byte(`{"kind":"repo_defaults"}`), nil
	}
	type command CheckCommand
	return json.Marshal(command(c))
}

func (b ParallelBranch) MarshalJSON() ([]byte, error) {
	type branch ParallelBranch
	return json.Marshal(branch(b), json.FormatNilSliceAsNull(true))
}

func (s NodeState) MarshalJSON() ([]byte, error) {
	if s.State != "finished" {
		return json.Marshal(map[string]string{"state": s.State})
	}
	type state NodeState
	return json.Marshal(state(s))
}
