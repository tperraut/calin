package auth

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"reflect"
	"slices"
	"strings"
)

type objectReader struct {
	options json.Options
	data    []byte
	decoder *jsontext.Decoder
	fields  map[string]reflect.Value
	seen    map[string]bool
}

func parseObject(data []byte, dst any, required ...string) error {
	return ReadObject(data, dst, jsontext.AllowDuplicateNames(true), required...)
}

func ReadObject(data []byte, dst any, options json.Options, required ...string) error {
	if !bytes.HasPrefix(bytes.TrimLeft(data, " \t\r\n"), []byte("{")) {
		return errors.New("not a JSON object")
	}
	value := reflect.ValueOf(dst).Elem()
	reader := objectReader{
		data:    data,
		decoder: jsontext.NewDecoder(bytes.NewReader(data), options),
		options: options,
		fields:  make(map[string]reflect.Value),
		seen:    make(map[string]bool),
	}
	for i := range value.NumField() {
		name, _, _ := strings.Cut(value.Type().Field(i).Tag.Get("json"), ",")
		reader.fields[name] = value.Field(i)
	}
	return reader.read(required)
}

func (r *objectReader) read(required []string) error {
	if _, err := r.decoder.ReadToken(); err != nil {
		return syntaxError(err)
	}
	for r.decoder.PeekKind() != '}' {
		if err := r.member(required); err != nil {
			return err
		}
	}
	if _, err := r.decoder.ReadToken(); err != nil {
		return syntaxError(err)
	}
	for _, name := range required {
		if !r.seen[name] {
			return r.at("missing field `" + name + "`")
		}
	}
	if _, err := r.decoder.ReadToken(); err != io.EOF {
		return r.at("trailing characters")
	}
	return nil
}

func (r *objectReader) member(required []string) error {
	key, err := r.decoder.ReadToken()
	if err != nil {
		return syntaxError(err)
	}
	name := key.String()
	field, known := r.fields[name]
	if known && r.seen[name] {
		return r.at("duplicate field `" + name + "`")
	}
	raw, err := r.decoder.ReadValue()
	if err != nil {
		return syntaxError(err)
	}
	if !known {
		return nil
	}
	r.seen[name] = true
	if raw.Kind() == 'n' && slices.Contains(required, name) {
		return r.at(mismatch(raw, field.Type()))
	}
	return r.decode(raw, field)
}

func (r *objectReader) decode(raw jsontext.Value, field reflect.Value) error {
	if err := json.Unmarshal(raw, field.Addr().Interface(), r.options); err != nil {
		if s, ok := errors.AsType[*json.SemanticError](err); ok && s.Err != nil {
			return errors.New(logSafe(s.Err.Error()))
		}
		return r.at(mismatch(raw, field.Type()))
	}
	return nil
}

func (r *objectReader) at(message string) error {
	prefix := r.data[:r.decoder.InputOffset()]
	line := bytes.Count(prefix, []byte("\n")) + 1
	column := len(prefix) - bytes.LastIndexByte(prefix, '\n') - 1
	return errors.New(logSafe(fmt.Sprintf("%s at line %d column %d", message, line, column)))
}

func syntaxError(err error) error {
	if errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.EOF) {
		return errors.New("EOF while parsing JSON")
	}
	return errors.New("invalid JSON")
}

func mismatch(raw jsontext.Value, t reflect.Type) string {
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t == reflect.TypeFor[audience]() {
		return "data did not match any variant of untagged enum Audience"
	}
	expected := map[reflect.Kind]string{
		reflect.String:  "a string",
		reflect.Uint32:  "u32",
		reflect.Uint64:  "u64",
		reflect.Float64: "f64",
		reflect.Slice:   "a sequence",
	}[t.Kind()]
	if expected == "" {
		expected = t.Name()
	}
	return "invalid type: " + describe(raw) + ", expected " + expected
}

func describe(raw jsontext.Value) string {
	switch raw[0] {
	case '[':
		return "sequence"
	case '{':
		return "map"
	case '"':
		var s string
		_ = json.Unmarshal(raw, &s)
		return fmt.Sprintf("string %q", s)
	case 'n':
		return "null"
	case 't', 'f':
		return "boolean `" + string(raw) + "`"
	default:
		if bytes.ContainsAny(raw, ".eE") {
			return "floating point `" + string(raw) + "`"
		}
		return "integer `" + string(raw) + "`"
	}
}
