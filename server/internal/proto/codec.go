package proto

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"sync"
)

// Message is any wire type: a pointer to a struct, an enum or a variant of a union.
type Message interface {
	encode(*encoder)
}

type decodable interface {
	decode(*decoder)
}

// Marshal returns the JSON of m, byte for byte what serde_json writes for the Rust type.
func Marshal(m Message) ([]byte, error) {
	scratch := scratches.Get().(*[]byte)
	data, err := Append((*scratch)[:0], m)
	if cap(data) > maxKept {
		return data, err
	}
	*scratch = data
	defer scratches.Put(scratch)
	return bytes.Clone(data), err
}

var scratches = sync.Pool{New: func() any { return new([]byte) }}

// Append appends the JSON of m to b.
func Append(b []byte, m Message) ([]byte, error) {
	e := encoder{buf: b}
	m.encode(&e)
	return e.buf, e.err
}

// Unmarshal reads one JSON text as the wire type T, a union included. Its error is a
// [*DecodeError].
//
// encoding/json/v2 works on wire types too, except for a union that is not a field of one.
func Unmarshal[T any](data []byte) (T, error) {
	var v T
	d := newDecoder(data)
	defer d.release()
	readAny(&v, d)
	d.end()
	if d.err != nil {
		var zero T
		return zero, d.err
	}
	return v, nil
}

// MarshalList returns the JSON array of items.
func MarshalList[T Message](items []T) ([]byte, error) {
	e := encoder{}
	writeList(&items, &e, func(item *T, e *encoder) { (*item).encode(e) })
	return e.buf, e.err
}

// UnmarshalList reads a JSON array of the wire type T, a union included.
func UnmarshalList[T any](data []byte) ([]T, error) {
	var items []T
	d := newDecoder(data)
	defer d.release()
	readList(&items, d, readAny)
	d.end()
	if d.err != nil {
		return nil, d.err
	}
	return items, nil
}

func readAny[T any](v *T, d *decoder) {
	if number, ok := any(v).(*float64); ok {
		readFloat64(number, d)
	} else if into, ok := any(v).(decodable); ok {
		into.decode(d)
	} else if !decodeUnion(v, d) {
		panic(fmt.Sprintf("proto: %T is not a wire type", v))
	}
}

func marshalTo(enc *jsontext.Encoder, m Message) error {
	b, err := Append(enc.AvailableBuffer(), m)
	if err != nil {
		return err
	}
	return enc.WriteValue(b)
}

func unmarshalFrom(dec *jsontext.Decoder, v decodable) error {
	raw, err := dec.ReadValue()
	if err != nil {
		return err
	}
	d := newDecoder(raw)
	defer d.release()
	v.decode(d)
	if d.err != nil {
		return d.err
	}
	return nil
}

var (
	_ json.MarshalerTo     = Event{}
	_ json.UnmarshalerFrom = (*Event)(nil)
)

// Canonical reads any JSON value the way the Rust server reads one of no known type, and writes it
// back with sorted, unique names and its numbers in their shortest form.
func Canonical(data []byte) (jsontext.Value, error) {
	d := newDecoder(data)
	defer d.release()
	value := d.canonical(nil)
	d.end()
	if d.err != nil {
		return nil, d.err
	}
	return value, nil
}
