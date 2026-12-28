package proto

import (
	"encoding/json/jsontext"
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

type encoder struct {
	buf []byte
	err error
}

func (e *encoder) fail(err error) {
	if e.err == nil {
		e.err = err
	}
}

func (e *encoder) raw(s string) { e.buf = append(e.buf, s...) }

func (e *encoder) name(quoted string) {
	if e.buf[len(e.buf)-1] != '{' {
		e.buf = append(e.buf, ',')
	}
	e.raw(quoted)
}

func (e *encoder) enum(typeName, value string, valid bool) {
	if !valid {
		e.fail(fmt.Errorf("proto: %q is not a %s", value, typeName))
	}
	e.buf = append(append(append(e.buf, '"'), value...), '"')
}

const hexDigits = "0123456789abcdef"

func appendQuoted[S []byte | string](b []byte, s S) []byte {
	b = append(b, '"')
	for start := 0; ; {
		end, notASCII := plainEnd(s, start)
		plain := s[start:end]
		if notASCII && !utf8.ValidString(string(plain)) {
			b = append(b, strings.ToValidUTF8(string(plain), string(utf8.RuneError))...)
		} else {
			b = append(b, plain...)
		}
		if end == len(s) {
			return append(b, '"')
		}
		start = end + 1
		switch c := s[end]; c {
		case '"', '\\':
			b = append(b, '\\', c)
		case '\b':
			b = append(b, '\\', 'b')
		case '\f':
			b = append(b, '\\', 'f')
		case '\n':
			b = append(b, '\\', 'n')
		case '\r':
			b = append(b, '\\', 'r')
		case '\t':
			b = append(b, '\\', 't')
		default:
			b = append(b, '\\', 'u', '0', '0', hexDigits[c>>4], hexDigits[c&15])
		}
	}
}

// appendFloat always writes a fraction or an exponent, which appears from 1e16 up and below 1e-5.
func appendFloat(b []byte, f float64) []byte {
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return append(b, "null"...)
	}
	start := len(b)
	if size := math.Abs(f); size != 0 && (size < 1e-5 || size >= 1e16) {
		b = strconv.AppendFloat(b, f, 'e', -1, 64)
		if digit := len(b) - 2; b[digit] == '0' && !isDigit(b[digit-1]) {
			b = append(b[:digit], b[digit+1])
		}
		return b
	}
	b = strconv.AppendFloat(b, f, 'f', -1, 64)
	if !slices.Contains(b[start:], '.') {
		b = append(b, ".0"...)
	}
	return b
}

func writeString(v *string, e *encoder)   { e.buf = appendQuoted(e.buf, *v) }
func writeBool(v *bool, e *encoder)       { e.buf = strconv.AppendBool(e.buf, *v) }
func writeUint8(v *uint8, e *encoder)     { e.buf = strconv.AppendUint(e.buf, uint64(*v), 10) }
func writeUint16(v *uint16, e *encoder)   { e.buf = strconv.AppendUint(e.buf, uint64(*v), 10) }
func writeUint32(v *uint32, e *encoder)   { e.buf = strconv.AppendUint(e.buf, uint64(*v), 10) }
func writeUint64(v *uint64, e *encoder)   { e.buf = strconv.AppendUint(e.buf, *v, 10) }
func writeInt32(v *int32, e *encoder)     { e.buf = strconv.AppendInt(e.buf, int64(*v), 10) }
func writeInt64(v *int64, e *encoder)     { e.buf = strconv.AppendInt(e.buf, *v, 10) }
func writeFloat64(v *float64, e *encoder) { e.buf = appendFloat(e.buf, *v) }

func writeOption[T any](v **T, e *encoder, write func(*T, *encoder)) {
	if *v == nil {
		e.raw("null")
		return
	}
	write(*v, e)
}

func writeList[T any](v *[]T, e *encoder, write func(*T, *encoder)) {
	e.raw("[")
	for i := range *v {
		if i > 0 {
			e.raw(",")
		}
		write(&(*v)[i], e)
	}
	e.raw("]")
}

func writeMap[T any](v *map[string]T, e *encoder, write func(*T, *encoder)) {
	e.raw("{")
	for i, key := range slices.Sorted(maps.Keys(*v)) {
		if i > 0 {
			e.raw(",")
		}
		writeString(&key, e)
		e.raw(":")
		value := (*v)[key]
		write(&value, e)
	}
	e.raw("}")
}

func writeValue(v *jsontext.Value, e *encoder) {
	if *v == nil {
		e.raw("null")
		return
	}
	buf, err := canonicalValue(e.buf, *v)
	e.buf = buf
	if err != nil {
		e.fail(fmt.Errorf("proto: invalid free-form value: %w", err))
	}
}

func writeUnion(v Message, e *encoder, union string) {
	if v == nil {
		e.fail(fmt.Errorf("proto: a %s without a variant", union))
		return
	}
	v.encode(e)
}
