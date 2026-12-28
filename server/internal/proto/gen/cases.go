package main

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
)

type testCase struct{ typeName, input string }

func (s *schema) cases() []testCase {
	var all []testCase
	for _, t := range s.types {
		if t.union != nil {
			continue
		}
		add := func(inputs ...string) {
			for _, input := range inputs {
				all = append(all, testCase{t.name, input})
			}
		}
		switch t.kind {
		case structKind:
			s.memberCases(t.fields, nil, add)
			add("7", "null", `"x"`, "{", `{"x"}`)
		case enumKind:
			for _, value := range t.values {
				add(strconv.Quote(value.wire))
			}
			add(`"unheard_of"`, `{"unheard_of":null}`, fmt.Sprintf(`{%q:null}`, t.values[0].wire),
				fmt.Sprintf(`{%q:1}`, t.values[0].wire), "1", "null", "{}", "")
		case unionKind:
			s.unionCases(t, add)
		case basicKind, pointerKind, sliceKind, mapKind, valueKind:
			panic("no cases for " + t.name)
		}
	}
	for _, input := range freeFormCases {
		all = append(all, testCase{"WorkflowCheckRequest", `{"draft":` + input + `}`})
	}
	for _, input := range textCases {
		all = append(all, testCase{"ApiError", input}, testCase{"ItemContent", `{"kind":"text","text":` + input + `}`})
	}
	for _, input := range numberCases {
		all = append(all,
			testCase{"UsageTotals", `{"cost_usd":` + input + `,"tokens_in":1,"tokens_out":2,"sessions":3}`},
			testCase{"IdleOffer", `{"after_seq":` + input + `}`},
			testCase{"TermClientMsg", `{"op":"resize","rows":1,"cols":` + input + `}`},
			testCase{"TermServerMsg", `{"op":"exit","code":` + input + `}`},
			testCase{"EventBody", `{"type":"auto_resume_armed","at":` + input + `}`},
			testCase{"WorkflowCheckRequest", `{"draft":` + input + `}`})
	}
	for _, input := range slices.Concat(freeFormCases, textCases, numberCases) {
		all = append(all,
			testCase{"ApiError", `{"error":"e","unknown":` + input + `}`},
			testCase{"EventBody", `{"unknown":` + input + `,"type":"auto_resume_armed","at":1}`})
	}
	return all
}

var freeFormCases = []string{
	`{"b":1,"a":{"z":[],"y":{}},"b":2}`, `{"é":1,"z":2,"\u0065":3,"":4}`, `[1,"\u0041\/\u001F\n\ud83e\udda6",-0,1.50]`,
	`[1,]`, `{"a":1,}`, `[1 2]`, `{"a" 1}`, `{"a":1 "b":2}`, `[`, `[1`, `[1,`, `{"a"`, `{"a":`, `{"a":1`, `{"a":1,`,
	`tru`, `trua`, `nul`, `falsy`, `+1`, `'a'`, ` [ 1 , { "a" : null } ] `,
	strings.Repeat("[", 126) + strings.Repeat("]", 126), strings.Repeat("[", 127) + strings.Repeat("]", 127),
}

var textCases = []string{
	`"é\u00e9\ud83e\udda6🦦"`, `"\b\f\n\r\t\"\\\/\u0000\u007f\u2028<>&"`, `"\ud83e"`, `"\ud83ex"`, `"\ud83e\n"`,
	`"\ud83e\u0041"`, `"\udda6"`, `"\x"`, `"\u12g4"`, `"\u12`, `"\`, `"open`, "\"a\tb\"", `"a" "b"`,
	`{"error":"it's \"quoted\"\n"}`, `{"error":"a"} x`, `{"error":["it's \"quoted\"\n\u0007é"]}`,
	"{\n  \"error\": 5\n}", "{\n  \"error\":\n \"a\", \"error\": \"b\"}",
}

var numberCases = []string{
	"0", "-0", "0.0", "-0.0", "1", "-1", "01", "-", "-x", "1.", "1.x", ".5", "1e", "1e+", "1ex", "1e5", "1E-5", "1e-7",
	"65535", "65536", "-2147483648", "-2147483649", "2147483647", "2147483648", "4294967296",
	"9223372036854775807", "9223372036854775808", "-9223372036854775808", "-9223372036854775809",
	"18446744073709551615", "18446744073709551616", "-18446744073709551616",
	"0.1", "0.30000000000000004", "1234.5678", "0.00001", "0.000012345", "0.0000099", "123456789012345680.0",
	"1e15", "1e16", "1.5e16", "9999999999999998.0", "1e21", "5e-324", "2.2250738585072014e-308", "1.7976931348623157e308",
	"1e308", "1e309", "-1e309", "1e-400", "0e999", "1e99999999999", "0e99999999999", "1e-99999999999",
	"3.141592653589793238462643383279", "0.123456789012345678901234567890e-5", "123456789012345678901234567890",
	"123456789012345678901234567890.5e-10", "8.41e23", "9.5367431640625e-7",
}

type object []member

type member struct{ name, value string }

func (o object) String() string {
	members := make([]string, len(o))
	for i, m := range o {
		members[i] = strconv.Quote(m.name) + ":" + m.value
	}
	return "{" + strings.Join(members, ",") + "}"
}

func (o object) with(name, value string) object {
	changed := append(object(nil), o...)
	for i := range changed {
		if changed[i].name == name {
			changed[i].value = value
			return changed
		}
	}
	return append(changed, member{name, value})
}

func (o object) without(name string) object {
	var changed object
	for _, m := range o {
		if m.name != name {
			changed = append(changed, m)
		}
	}
	return changed
}

func (s *schema) memberCases(fields []field, tag object, add func(...string)) {
	least, all := append(object(nil), tag...), append(object(nil), tag...)
	for i, f := range fields {
		value := s.sample(f.typ, f.jsonName, i)
		all = append(all, member{f.jsonName, value})
		if f.required {
			least = append(least, member{f.jsonName, value})
		}
	}
	add(all.String(), least.String(), least.with("unheard_of", `{"a":[1,"x"]}`).String())
	for i, f := range fields {
		if f.required {
			add(least.without(f.jsonName).String())
		}
		add(least.with(f.jsonName, "null").String(), least.with(f.jsonName, wrongValue(f.typ)).String())
		if empty := emptyValue(f.typ); empty != "" {
			add(least.with(f.jsonName, empty).String())
		}
		if i == 0 {
			add(append(all.with(f.jsonName, "null"), all[len(tag)]).String(), append(least, member{f.jsonName, all[len(tag)].value}).String())
		}
	}
}

func (s *schema) unionCases(t *wireType, add func(...string)) {
	add("7", "null", `"unheard_of"`, "{}", `{"unheard_of":1}`)
	for _, v := range t.variants {
		if t.tag == "" {
			add(strconv.Quote(v.wire), fmt.Sprintf(`{%q:null}`, v.wire), fmt.Sprintf(`{%q:5}`, v.wire), fmt.Sprintf(`{%q:5,"x":1}`, v.wire))
			continue
		}
		tag := member{t.tag, strconv.Quote(v.wire)}
		s.memberCases(v.typ.fields, object{tag}, add)
		if v == t.variants[0] {
			var late object
			for i, f := range v.typ.fields {
				late = append(late, member{f.jsonName, s.sample(f.typ, f.jsonName, i)})
			}
			add(late.String(), append(late, tag).String(), append(late, tag, tag).String(),
				append(object{tag}, append(late, tag)...).String(), late.with(t.tag, `"unheard_of"`).String(),
				late.with(t.tag, "3").String(), object{tag, {"x", "[1,,]"}}.String())
		}
	}
}

func (s *schema) sample(t *typeRef, name string, i int) string {
	switch t.kind {
	case basicKind:
		switch t.name {
		case "string":
			return strconv.Quote(name)
		case "bool":
			return "true"
		case "float64":
			return strconv.Itoa(i) + ".5"
		default:
			return strconv.Itoa(i + 1)
		}
	case valueKind:
		return `{"b":[1,-2,1.50],"a":"\u0041"}`
	case pointerKind:
		return s.sample(t.elem, name, i)
	case sliceKind:
		return "[" + s.sample(t.elem, name, i) + "]"
	case mapKind:
		return `{"z":` + s.sample(t.elem, name, i) + `,"a":` + s.sample(t.elem, name, i+1) + "}"
	case enumKind:
		values := s.byName[t.name].values
		return strconv.Quote(values[i%len(values)].wire)
	case unionKind:
		union := s.byName[t.name]
		v := union.variants[0]
		if union.tag == "" {
			return strconv.Quote(v.wire)
		}
		return s.leastObject(object{{union.tag, strconv.Quote(v.wire)}}, v.typ)
	case structKind:
		return s.leastObject(nil, s.byName[t.name])
	}
	panic("no sample")
}

func (s *schema) leastObject(o object, t *wireType) string {
	for i, f := range t.fields {
		if f.required {
			o = append(o, member{f.jsonName, s.sample(f.typ, f.jsonName, i)})
		}
	}
	return o.String()
}

func wrongValue(t *typeRef) string {
	switch t.kind {
	case basicKind:
		if t.name == "string" {
			return "1"
		}
		return `"wrong"`
	case pointerKind:
		return wrongValue(t.elem)
	case mapKind:
		return "[]"
	case valueKind:
		return `"any"`
	case structKind, enumKind, unionKind, sliceKind:
	}
	return "true"
}

func emptyValue(t *typeRef) string {
	switch t.kind {
	case basicKind:
		if t.name == "string" {
			return `""`
		}
		return ""
	case pointerKind:
		return emptyValue(t.elem)
	case sliceKind:
		return "[]"
	case structKind, unionKind, mapKind, valueKind:
		return "{}"
	case enumKind:
	}
	return ""
}
