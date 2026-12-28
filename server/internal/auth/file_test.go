package auth

import (
	"fmt"
	"strings"
	"testing"
)

func TestObject(t *testing.T) {
	var sample struct {
		Name  string  `json:"name"`
		Count *uint32 `json:"count"`
	}
	read := func(s string) error { return parseObject([]byte(s), &sample, "name") }
	noErr(t, read(`{"name":"a","count":2}`))
	equal(t, *sample.Count, uint32(2))
	noErr(t, read(" \t\r\n"+`{"name":"a","other":[1]}`))
	noErr(t, read(`{"name":"a","other":1,"other":2}`))
	for _, text := range []string{
		`{"name":"a","n\u0061me":"b"}`, `{"Name":"a"}`, `{"name":"a"}{}`,
		`{"name":false}`, `{"name":1.5}`, `{"name":[]}`, `{"name":{}}`, `{"name":2}`,
	} {
		check(t, read(text) != nil, text)
	}
	equal(t, fmt.Sprint(read(`{"name":"a","name":"b"}`)), "duplicate field `name` at line 1 column 18")
	equal(t, fmt.Sprint(read(`{"count":"bad"}`)), "invalid type: string \"bad\", expected u32 at line 1 column 14")
	for _, v := range []string{`["a",2]`, "", " ", "null", `"a"`, "7", "true", "\ufeff{}", "<html>"} {
		equal(t, fmt.Sprint(read(v)), "not a JSON object")
	}
	for v, msg := range map[string]string{`{"name":"a","name":"b"}`: "duplicate field `name`", "{}": "missing field `name`", "{\"name\":\"a\nb\"}": "invalid"} {
		err := read(v)
		check(
			t,
			err != nil && strings.Contains(err.Error(), msg) && logSafe(err.Error()) == err.Error(),
			err,
		)
	}
}
