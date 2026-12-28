package workflow

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"strconv"
	"strings"
)

func ReadDraft(source string, replayLimit int) (jsontext.Value, error) {
	root, p := readLimited(source, replayLimit)
	if p != nil {
		return nil, errors.New(strings.TrimPrefix(p.Message, "invalid YAML: "))
	}
	value, err := root.draft()
	if err != nil {
		return nil, err
	}
	return json.Marshal(value, json.Deterministic(true))
}

func (v *raw) draft() (any, error) {
	switch v.kind {
	case "a mapping":
		obj := make(map[string]any, len(v.children)/2)
		for i := 0; i < len(v.children); i += 2 {
			k := v.children[i]
			if k.kind != "a string" {
				return nil, errors.New("key must be a string")
			}
			val, err := v.children[i+1].draft()
			if err != nil {
				return nil, err
			}
			obj[k.value] = val
		}
		return obj, nil
	case "a list":
		list := make([]any, len(v.children))
		for i, item := range v.children {
			val, err := item.draft()
			if err != nil {
				return nil, err
			}
			list[i] = val
		}
		return list, nil
	case "null":
		return nil, nil
	case "a boolean":
		return v.value == "true", nil
	case "an integer":
		return jsontext.Value(v.value), nil
	case "a number":
		return strconv.ParseFloat(v.value, 64)
	default:
		return v.value, nil
	}
}
