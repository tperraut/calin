package proto

import (
	"bytes"
	"encoding/json/jsontext"
	"slices"
	"strconv"
)

type member struct {
	name       []byte
	start, end int
}

// canonical reads any value and appends it to out the way serde_json writes one back: names
// sorted, the last of equal names kept, numbers and escapes in their shortest form.
func (d *decoder) canonical(out []byte) []byte {
	switch c := d.peek(); c {
	case 'n':
		d.literal("null")
		return append(out, "null"...)
	case 't':
		d.literal("true")
		return append(out, "true"...)
	case 'f':
		d.literal("false")
		return append(out, "false"...)
	case '"':
		start := d.pos
		return d.requote(out, start, d.quoted())
	case '[':
		if d.descend() {
			out = d.canonicalArray(out)
		}
		return out
	case '{':
		if d.descend() {
			out = d.canonicalObject(out)
		}
		return out
	default:
		if c != '-' && !isDigit(c) {
			d.failValue()
			return out
		}
		start := d.pos
		n := d.number()
		if n.kind == floatNumber && d.nearestFloats {
			n.float, _ = strconv.ParseFloat(string(d.buf[start:d.pos]), 64)
		}
		return n.appendTo(out)
	}
}

func (d *decoder) requote(out []byte, start int, s []byte) []byte {
	if d.err == nil && !d.escaped {
		return append(out, d.buf[start:d.pos]...)
	}
	return appendQuoted(out, s)
}

func (d *decoder) canonicalArray(out []byte) []byte {
	out = append(out, '[')
	for comma := false; d.nextElement(); comma = true {
		if comma {
			out = append(out, ',')
		}
		out = d.canonical(out)
	}
	d.depth--
	d.pos++
	return append(out, ']')
}

func (d *decoder) canonicalObject(out []byte) []byte {
	out = append(out, '{')
	base, first := len(out), len(d.members)
	sorted := true
	for d.nextKey() {
		name := d.key
		if d.escaped {
			name = bytes.Clone(name)
		}
		if n := len(d.members); n > first {
			out = append(out, ',')
			sorted = sorted && bytes.Compare(d.members[n-1].name, name) < 0
		}
		start := len(out)
		out = append(appendQuoted(out, name), ':')
		out = d.canonical(out)
		d.members = append(d.members, member{name, start, len(out)})
	}
	if !sorted {
		out = append(out[:base], sortMembers(out, d.members[first:])...)
	}
	d.members = d.members[:first]
	d.depth--
	d.pos++
	return append(out, '}')
}

func sortMembers(out []byte, members []member) []byte {
	slices.SortStableFunc(members, func(a, b member) int { return bytes.Compare(a.name, b.name) })
	var joined []byte
	for i, m := range members {
		if i+1 < len(members) && bytes.Equal(m.name, members[i+1].name) {
			continue
		}
		if len(joined) > 0 {
			joined = append(joined, ',')
		}
		joined = append(joined, out[m.start:m.end]...)
	}
	return joined
}

func canonicalValue(out []byte, v jsontext.Value) ([]byte, error) {
	d := decoder{buf: v, nearestFloats: true}
	out = d.canonical(out)
	d.end()
	if d.err != nil {
		return out, d.err
	}
	return out, nil
}
