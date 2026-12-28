package workflow

import (
	"encoding/base64"
	"math"
	"strconv"
	"strings"
	"unicode/utf8"

	"go.yaml.in/yaml/v4"
)

func (r *yamlReader) scalar(n *yaml.Node, v *raw) (*raw, *Problem) {
	s := n.Value
	v.kind = "a string"
	fail := func(msg string) (*raw, *Problem) { return nil, invalid(n.Line, r.valueColumn(n), msg) }
	tag := ""
	if n.Style&yaml.TaggedStyle != 0 {
		tag = n.Tag
	}
	switch tag {
	case "!!str":
		return v, nil
	case "!!binary":
		b, err := base64.StdEncoding.DecodeString(strings.Join(strings.Fields(s), ""))
		if err != nil {
			return fail("invalid !!binary base64")
		}
		if !utf8.Valid(b) {
			return fail("!!binary scalar is not valid UTF-8 so cannot be stored into string. If you just use !!binary for documentation/annotation, set ignore_binary_tag_for_string in Options")
		}
		v.value = string(b)
		return v, nil
	case "!!timestamp":
		return fail("cannot deserialize tagged scalar into string")
	case "!!map", "!!seq":
		return fail("unsupported tag `" + tag + "`")
	case "!!null":
		v.kind = "null"
		return v, nil
	case "!!int", "!!float", "!!bool":
	default:
		if n.Style&^yaml.TaggedStyle != 0 {
			return v, nil
		}
	}
	if message := v.resolve(tag); message != "" {
		return fail(message)
	}
	return v, nil
}

func (v *raw) resolve(tag string) string {
	s := v.value
	if tag != "!!int" && tag != "!!float" {
		switch s {
		case "true", "false", "True", "False", "TRUE", "FALSE":
			v.kind = "a boolean"
			v.value = strings.ToLower(s)
			return ""
		}
		if tag == "!!bool" {
			return "invalid boolean (strict mode expects true/false)"
		}
		switch s {
		case "null", "Null", "NULL", "~", "":
			v.kind = "null"
			return ""
		}
	}
	if tag != "!!float" {
		if value, ok := integer(s, tag == "!!int"); ok {
			v.kind = "an integer"
			v.value = value
			return ""
		}
		if tag == "!!int" {
			if strings.HasPrefix(s, "-") {
				return "invalid i64"
			}
			return "invalid u64"
		}
	}
	return v.float(tag == "!!float")
}

func (v *raw) float(explicit bool) string {
	s := v.value
	if nonFinite(s) {
		return "non-finite float `" + s + "` rejected by the configured policy"
	}
	if f, err := strconv.ParseFloat(s, 64); err == nil && !math.IsNaN(f) && !math.IsInf(f, 0) && !strings.ContainsAny(s, "_xX") {
		v.kind = "a number"
	} else if explicit {
		return "invalid floating point"
	}
	return ""
}

func integer(s string, explicit bool) (string, bool) {
	digits := strings.TrimPrefix(strings.TrimPrefix(s, "-"), "+")
	if len(digits) > 1 && digits[0] == '0' {
		switch digits[1] {
		case 'X', 'B', 'O':
			if !explicit {
				return "", false
			}
		case 'x', 'b', 'o':
		default:
			return "", false
		}
		if len(digits) > 2 && digits[2] == '_' {
			return "", false
		}
	}
	if i, err := strconv.ParseInt(s, 0, 64); err == nil {
		return strconv.FormatInt(i, 10), true
	}
	if u, err := strconv.ParseUint(strings.TrimPrefix(s, "+"), 0, 64); err == nil {
		return strconv.FormatUint(u, 10), true
	}
	return "", false
}

func nonFinite(s string) bool {
	digits := strings.TrimPrefix(strings.TrimPrefix(s, "+"), "-")
	switch digits {
	case ".nan", ".NaN", ".NAN":
		return s == digits
	case ".inf", ".Inf", ".INF":
		return true
	}
	if digits != "" && digits[0] >= '0' && digits[0] <= '9' {
		f, _ := strconv.ParseFloat(s, 64)
		return math.IsInf(f, 0)
	}
	return false
}
