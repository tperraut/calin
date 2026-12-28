package proto

import (
	"encoding/json/jsontext"
	"fmt"
	"math"
	"math/bits"
	"strconv"
	"strings"
	"sync"
	"unicode/utf16"
	"unicode/utf8"
)

// maxDepth is serde_json's recursion limit: a value nested this deep is refused.
const maxDepth = 128

// DecodeError says why JSON was refused, in serde_json's words. Clients see this text.
type DecodeError struct {
	Message string
	// Line and Column are 1-based; Line is 0 when serde_json gives no position.
	Line, Column int
	// Union is the offset of the tagged union the error is in, 0 for none or the whole input.
	Union int
}

func (e *DecodeError) Error() string {
	if e.Line == 0 {
		return e.Message
	}
	return fmt.Sprintf("%s at line %d column %d", e.Message, e.Line, e.Column)
}

// serde reads a tagged union into a buffer before its variant, so an error in there has no
// position of its own and takes that of the nearest object read directly.
type decoder struct {
	buf           []byte
	pos           int
	key           []byte
	keyEnd        int
	scratch       []byte
	escaped       bool
	nearestFloats bool
	depth         int
	buffered      int
	tagEnd        int
	value         []byte
	members       []member
	err           *DecodeError
}

var decoders = sync.Pool{New: func() any { return new(decoder) }}

const maxKept = 1 << 20

func newDecoder(data []byte) *decoder {
	d := decoders.Get().(*decoder)
	*d = decoder{buf: data, scratch: d.scratch, value: d.value, members: d.members[:0]}
	return d
}

func (d *decoder) release() {
	d.buf, d.key = nil, nil
	if cap(d.scratch)+cap(d.value) <= maxKept {
		decoders.Put(d)
	}
}

func (d *decoder) failAt(message string, pos int) {
	if d.err == nil {
		d.err = &DecodeError{Message: message}
		d.place(pos)
	}
}

func (d *decoder) place(pos int) {
	before := string(d.buf[:min(pos, len(d.buf))])
	d.err.Line = 1 + strings.Count(before, "\n")
	d.err.Column = len(before) - (strings.LastIndexByte(before, '\n') + 1)
}

func (d *decoder) fail(message string) { d.failAt(message, d.pos+1) }

func (d *decoder) refuse(message string) {
	if d.buffered == 0 {
		d.failAt(message, d.pos)
	} else {
		d.refuseLater(message)
	}
}

func (d *decoder) refuseLater(message string) {
	if d.err == nil {
		d.err = &DecodeError{Message: message}
	}
}

func (d *decoder) placeAtObjectEnd() {
	if d.err.Line == 0 && d.buffered == 0 {
		if d.peek() == '}' {
			d.pos++
		}
		d.place(d.pos)
	}
}

func (d *decoder) peek() byte {
	for d.pos < len(d.buf) {
		switch c := d.buf[d.pos]; c {
		case ' ', '\n', '\t', '\r':
			d.pos++
		default:
			return c
		}
	}
	return 0
}

func (d *decoder) atEnd() bool { return d.pos >= len(d.buf) }

func (d *decoder) failValue() {
	if d.atEnd() {
		d.fail("EOF while parsing a value")
	} else {
		d.fail("expected value")
	}
}

func (d *decoder) end() {
	if d.err == nil && (d.peek() != 0 || !d.atEnd()) {
		d.fail("trailing characters")
	}
}

func (d *decoder) descend() bool {
	d.depth++
	if d.depth >= maxDepth {
		d.fail("recursion limit exceeded")
		return false
	}
	d.pos++
	return true
}

func (d *decoder) openObject(expected string) bool {
	if d.err != nil {
		return false
	}
	if d.peek() != '{' {
		d.mismatch(expected)
		return false
	}
	return d.descend()
}

func (d *decoder) closeObject() {
	d.depth--
	if d.err == nil {
		d.pos++
	} else {
		d.placeAtObjectEnd()
	}
}

func (d *decoder) nextKey() bool {
	if d.err != nil {
		return false
	}
	c := d.peek()
	if c == '}' {
		return false
	}
	if d.afterOpening('{') {
		if c != '"' {
			if d.atEnd() {
				d.fail("EOF while parsing an object")
			} else {
				d.fail("key must be a string")
			}
			return false
		}
	} else {
		if c != ',' {
			if d.atEnd() {
				d.fail("EOF while parsing an object")
			} else {
				d.fail("expected `,` or `}`")
			}
			return false
		}
		d.pos++
		if c = d.peek(); c != '"' {
			switch {
			case c == '}':
				d.fail("trailing comma")
			case d.atEnd():
				d.fail("EOF while parsing a value")
			default:
				d.fail("key must be a string")
			}
			return false
		}
	}
	d.key = d.quoted()
	d.keyEnd = d.pos
	if d.err != nil {
		return false
	}
	if d.peek() != ':' {
		if d.atEnd() {
			d.fail("EOF while parsing an object")
		} else {
			d.fail("expected `:`")
		}
		return false
	}
	d.pos++
	return true
}

func (d *decoder) afterOpening(bracket byte) bool {
	for i := d.pos - 1; i >= 0; i-- {
		switch d.buf[i] {
		case ' ', '\n', '\t', '\r':
		default:
			return d.buf[i] == bracket
		}
	}
	return false
}

func (d *decoder) nextElement() bool {
	if d.err != nil {
		return false
	}
	c := d.peek()
	if c == ']' {
		return false
	}
	if d.atEnd() {
		d.fail("EOF while parsing a list")
		return false
	}
	if d.afterOpening('[') {
		return true
	}
	if c != ',' {
		d.fail("expected `,` or `]`")
		return false
	}
	d.pos++
	switch c = d.peek(); {
	case c == ']':
		d.fail("trailing comma")
		return false
	case d.atEnd():
		d.fail("EOF while parsing a value")
		return false
	}
	return true
}

func (d *decoder) markSeen(seen *uint64, bit uint64, name string) bool {
	if *seen&bit != 0 {
		d.duplicate(name)
		return false
	}
	*seen |= bit
	return true
}

func (d *decoder) duplicate(name string) {
	d.pos = d.keyEnd
	d.refuseLater("duplicate field `" + name + "`")
}

const tagSeen = 1 << 63

func (d *decoder) tagOrUnknown(seen *uint64, tag string) {
	if tag != "" && string(d.key) == tag {
		if *seen&tagSeen != 0 {
			d.duplicate(tag)
			return
		}
		*seen |= tagSeen
	}
	d.skip()
}

func (d *decoder) tagOrDenied(seen *uint64, tag string, fields []string) {
	if string(d.key) == tag {
		d.tagOrUnknown(seen, tag)
		return
	}
	d.refuseLater("unknown field `" + string(d.key) + "`, " + expectedOneOf(fields))
}

func (d *decoder) require(seen, required uint64, fields []string) {
	if missing := required &^ seen; missing != 0 {
		d.missing(fields[bits.TrailingZeros64(missing)])
	}
}

func (d *decoder) missing(field string) {
	d.refuseLater("missing field `" + field + "`")
}

func expectedOneOf(names []string) string {
	switch len(names) {
	case 0:
		return "there are no fields"
	case 1:
		return "expected `" + names[0] + "`"
	case 2:
		return "expected `" + names[0] + "` or `" + names[1] + "`"
	default:
		return "expected one of `" + strings.Join(names, "`, `") + "`"
	}
}

func (d *decoder) unknownVariant(name []byte, variants []string) {
	d.refuse("unknown variant `" + string(name) + "`, " + expectedOneOf(variants))
}

func (d *decoder) openUnion(expected, tag string) (name []byte, seen uint64, ok bool) {
	if !d.openObject(expected) {
		return nil, 0, false
	}
	start := d.pos
	seen = tagSeen
	for d.nextKey() {
		if string(d.key) != tag {
			d.buffered++
			d.skip()
			d.buffered--
			seen = 0
			continue
		}
		if d.peek() != '"' {
			d.mismatch("variant identifier")
			break
		}
		name = d.quoted()
		if d.err != nil {
			break
		}
		d.tagEnd = d.pos
		if seen == 0 {
			d.pos = start
		}
		d.buffered++
		return name, seen, true
	}
	if d.err == nil {
		d.missing(tag)
	}
	d.closeObject()
	return nil, 0, false
}

func (d *decoder) unknownTag(name []byte, variants []string) {
	d.buffered--
	d.pos = d.tagEnd
	d.unknownVariant(name, variants)
	d.buffered++
}

// serde reads the whole object before it looks at the variant, so a syntax error or a second tag
// further on wins over a refused value.
func (d *decoder) closeUnion(start int, tag string) {
	d.depth--
	if d.err == nil {
		d.buffered--
		d.pos++
		return
	}
	refused := d.err
	if refused.Line == 0 {
		d.err = nil
		d.pos = start
		twice := d.hasTwice(tag)
		d.buffered--
		if twice {
			d.pos = d.keyEnd
			d.refuse("duplicate field `" + tag + "`")
		} else if d.err == nil {
			d.err = refused
			d.err.Union = start
		}
		return
	}
	d.buffered--
}

func (d *decoder) hasTwice(tag string) bool {
	if !d.openObject("") {
		return false
	}
	for found := false; d.nextKey(); d.skip() {
		if string(d.key) == tag {
			if found {
				d.depth--
				return true
			}
			found = true
		}
	}
	d.closeObject()
	return false
}

func (d *decoder) skipMembers(tag string, seen uint64) {
	for d.nextKey() {
		d.tagOrUnknown(&seen, tag)
	}
}

func (d *decoder) openVariant() (name []byte, object bool) {
	switch d.peek() {
	case '"':
		return d.quoted(), false
	case '{':
		if !d.descend() {
			return nil, false
		}
		if d.nextKey() {
			return d.key, true
		}
		if d.err == nil {
			d.failValue()
		}
		return nil, false
	default:
		if d.buffered == 0 {
			d.failValue()
		} else {
			d.mismatch("string or map")
		}
		return nil, false
	}
}

func (d *decoder) unknownOpened(name []byte, object bool, variants []string) {
	if object {
		d.pos = d.keyEnd
	}
	d.unknownVariant(name, variants)
}

func (d *decoder) closeVariant() {
	d.depth--
	if d.err != nil {
		return
	}
	if d.peek() != '}' {
		d.failAt("expected value", d.pos)
		return
	}
	d.pos++
}

// closeUnit ends a variant that holds nothing: `"name"`, or `{"name":null}`.
func (d *decoder) closeUnit(object bool) {
	if !object {
		return
	}
	if !d.null() && d.err == nil {
		d.mismatch("unit")
	}
	d.closeVariant()
}

func (d *decoder) refuseUnit() {
	d.refuseLater("invalid type: unit variant, expected newtype variant")
}

func (d *decoder) mismatch(expected string) {
	var found string
	switch c := d.peek(); c {
	case 'n':
		d.literal("null")
		found = "null"
	case 't':
		d.literal("true")
		found = "boolean `true`"
	case 'f':
		d.literal("false")
		found = "boolean `false`"
	case '"':
		found = "string " + rustDebug(d.quoted())
	case '[':
		found = "sequence"
	case '{':
		found = "map"
	default:
		if c != '-' && !isDigit(c) {
			d.failValue()
			return
		}
		found = d.number().describe()
	}
	d.refuse("invalid type: " + found + ", expected " + expected)
}

func rustDebug(s []byte) string {
	out := []byte{'"'}
	for _, r := range string(s) {
		switch {
		case r == '"' || r == '\\':
			out = append(out, '\\', byte(r))
		case r == '\n':
			out = append(out, `\n`...)
		case r == '\r':
			out = append(out, `\r`...)
		case r == '\t':
			out = append(out, `\t`...)
		case r == 0:
			out = append(out, `\0`...)
		case !strconv.IsPrint(r):
			out = fmt.Appendf(out, `\u{%x}`, r)
		default:
			out = utf8.AppendRune(out, r)
		}
	}
	return string(append(out, '"'))
}

func (d *decoder) literal(word string) {
	for i := range len(word) {
		if d.atEnd() {
			d.failAt("EOF while parsing a value", d.pos)
			return
		}
		d.pos++
		if d.buf[d.pos-1] != word[i] {
			d.failAt("expected ident", d.pos)
			return
		}
	}
}

func (d *decoder) null() bool {
	if d.peek() != 'n' {
		return false
	}
	d.literal("null")
	return d.err == nil
}

// skip passes over a value of no interest, with only the checks serde_json does then.
func (d *decoder) skip() {
	if d.err != nil {
		return
	}
	if d.buffered > 0 {
		d.value = d.canonical(d.value[:0])
		return
	}
	var open []byte
	for {
		switch c := d.peek(); c {
		case 'n':
			d.literal("null")
		case 't':
			d.literal("true")
		case 'f':
			d.literal("false")
		case '"':
			d.skipString()
		case '[', '{':
			d.pos++
			open = append(open, c)
			if d.tryClose(&open) {
				break
			}
			if c == '{' {
				d.skipKey()
			}
			if d.err != nil {
				return
			}
			continue
		default:
			if c != '-' && !isDigit(c) {
				d.failValue()
				return
			}
			d.skipNumber()
		}
		for d.err == nil && len(open) > 0 && d.tryClose(&open) {
			continue
		}
		if d.err != nil || len(open) == 0 {
			return
		}
		object := open[len(open)-1] == '{'
		if d.peek() != ',' {
			switch {
			case d.atEnd() && object:
				d.fail("EOF while parsing an object")
			case d.atEnd():
				d.fail("EOF while parsing a list")
			case object:
				d.fail("expected `,` or `}`")
			default:
				d.fail("expected `,` or `]`")
			}
			return
		}
		d.pos++
		if object {
			d.skipKey()
		}
		if d.err != nil {
			return
		}
	}
}

func (d *decoder) tryClose(open *[]byte) bool {
	last := len(*open) - 1
	if last < 0 || d.peek() != (*open)[last]+2 {
		return false
	}
	d.pos++
	*open = (*open)[:last]
	return true
}

func (d *decoder) skipKey() {
	if d.peek() != '"' {
		if d.atEnd() {
			d.fail("EOF while parsing an object")
		} else {
			d.fail("key must be a string")
		}
		return
	}
	d.skipString()
	if d.err != nil {
		return
	}
	if d.peek() != ':' {
		if d.atEnd() {
			d.fail("EOF while parsing an object")
		} else {
			d.fail("expected `:`")
		}
		return
	}
	d.pos++
}

const (
	eofInString     = "EOF while parsing a string"
	controlInString = "control character (\\u0000-\\u001F) found while parsing a string"
)

func (d *decoder) skipString() {
	d.pos++
	for {
		d.pos, _ = plainEnd(d.buf, d.pos)
		if d.atEnd() {
			d.failAt(eofInString, d.pos)
			return
		}
		switch d.buf[d.pos] {
		case '"':
			d.pos++
			return
		case '\\':
			d.pos++
			if d.atEnd() {
				d.failAt(eofInString, d.pos)
				return
			}
			d.pos++
			switch d.buf[d.pos-1] {
			case '"', '\\', '/', 'b', 'f', 'n', 'r', 't':
			case 'u':
				d.hex()
			default:
				d.failAt("invalid escape", d.pos)
			}
			if d.err != nil {
				return
			}
		default:
			d.failAt(controlInString, d.pos)
			return
		}
	}
}

const (
	eachByte = 0x0101010101010101
	highBits = 0x8080808080808080
)

func plainEnd[S []byte | string](s S, i int) (end int, notASCII bool) {
	var high uint64
	for ; i+8 <= len(s); i += 8 {
		w := s[i : i+8]
		x := uint64(w[0]) | uint64(w[1])<<8 | uint64(w[2])<<16 | uint64(w[3])<<24 |
			uint64(w[4])<<32 | uint64(w[5])<<40 | uint64(w[6])<<48 | uint64(w[7])<<56
		high |= x
		stop := ((x - eachByte*0x20) | ((x ^ eachByte*'"') - eachByte) | ((x ^ eachByte*'\\') - eachByte)) &^ x & highBits
		if stop != 0 {
			return i + bits.TrailingZeros64(stop)/8, high&highBits != 0
		}
	}
	for ; i < len(s); i++ {
		c := s[i]
		if c < 0x20 || c == '"' || c == '\\' {
			break
		}
		high |= uint64(c)
	}
	return i, high&highBits != 0
}

func (d *decoder) quoted() []byte {
	d.escaped = false
	start := d.pos + 1
	end, notASCII := plainEnd(d.buf, start)
	d.pos = end
	if end < len(d.buf) && d.buf[end] == '"' {
		d.pos++
		return d.checkUTF8(d.buf[start:end], notASCII)
	}
	d.escaped = true
	d.scratch = d.scratch[:0]
	for {
		d.scratch = append(d.scratch, d.buf[start:end]...)
		if d.atEnd() {
			d.failAt(eofInString, d.pos)
			return nil
		}
		d.pos++
		switch d.buf[end] {
		case '"':
			return d.checkUTF8(d.scratch, notASCII)
		case '\\':
			d.unescape()
		default:
			d.failAt(controlInString, d.pos)
		}
		if d.err != nil {
			return nil
		}
		start = d.pos
		var more bool
		end, more = plainEnd(d.buf, start)
		d.pos = end
		notASCII = notASCII || more
	}
}

func (d *decoder) checkUTF8(s []byte, notASCII bool) []byte {
	if notASCII && !utf8.Valid(s) {
		d.failAt("invalid unicode code point", d.pos)
		return nil
	}
	return s
}

func (d *decoder) unescape() {
	if d.atEnd() {
		d.failAt(eofInString, d.pos)
		return
	}
	c := d.buf[d.pos]
	d.pos++
	switch c {
	case '"', '\\', '/':
		d.scratch = append(d.scratch, c)
	case 'b':
		d.scratch = append(d.scratch, '\b')
	case 'f':
		d.scratch = append(d.scratch, '\f')
	case 'n':
		d.scratch = append(d.scratch, '\n')
	case 'r':
		d.scratch = append(d.scratch, '\r')
	case 't':
		d.scratch = append(d.scratch, '\t')
	case 'u':
		d.unescapeUnicode()
	default:
		d.failAt("invalid escape", d.pos)
	}
}

func (d *decoder) unescapeUnicode() {
	r := d.hex()
	if utf16.IsSurrogate(r) {
		if r >= 0xDC00 {
			d.failAt("lone leading surrogate in hex escape", d.pos)
			return
		}
		for _, want := range []byte(`\u`) {
			if d.atEnd() {
				d.failAt(eofInString, d.pos)
				return
			}
			d.pos++
			if d.buf[d.pos-1] != want {
				d.failAt("unexpected end of hex escape", d.pos)
				return
			}
		}
		if r = utf16.DecodeRune(r, d.hex()); r == utf8.RuneError {
			d.failAt("lone leading surrogate in hex escape", d.pos)
			return
		}
	}
	d.scratch = utf8.AppendRune(d.scratch, r)
}

func (d *decoder) hex() rune {
	if d.err != nil {
		return 0
	}
	if d.pos+4 > len(d.buf) {
		d.pos = len(d.buf)
		d.failAt(eofInString, d.pos)
		return 0
	}
	var r rune
	digits := d.buf[d.pos : d.pos+4]
	d.pos += 4
	for _, c := range digits {
		switch {
		case isDigit(c):
			r = r<<4 | rune(c-'0')
		case 'a' <= c|0x20 && c|0x20 <= 'f':
			r = r<<4 | rune(c|0x20-'a'+10)
		default:
			d.failAt("invalid escape", d.pos)
			return 0
		}
	}
	return r
}

func isDigit(c byte) bool { return '0' <= c && c <= '9' }

type numberKind int

const (
	unsignedNumber numberKind = iota
	negativeNumber
	floatNumber
)

type number struct {
	kind     numberKind
	unsigned uint64
	negative int64
	float    float64
}

func (n number) appendTo(b []byte) []byte {
	switch n.kind {
	case unsignedNumber:
		return strconv.AppendUint(b, n.unsigned, 10)
	case negativeNumber:
		return strconv.AppendInt(b, n.negative, 10)
	case floatNumber:
		return appendFloat(b, n.float)
	}
	return b
}

func (n number) describe() string {
	kind := "integer"
	if n.kind == floatNumber {
		kind = "floating point"
	}
	return kind + " `" + string(n.appendTo(nil)) + "`"
}

func (d *decoder) digit() (uint64, bool) {
	if d.pos < len(d.buf) && isDigit(d.buf[d.pos]) {
		return uint64(d.buf[d.pos] - '0'), true
	}
	return 0, false
}

func (d *decoder) skipDigits() (skipped int) {
	for {
		if _, ok := d.digit(); !ok {
			return skipped
		}
		d.pos++
		skipped++
	}
}

func (d *decoder) exponentHere() bool {
	return d.pos < len(d.buf) && d.buf[d.pos]|0x20 == 'e'
}

func (d *decoder) pointHere() bool { return d.pos < len(d.buf) && d.buf[d.pos] == '.' }

const invalidNumber = "invalid number"

// number parses the way serde_json does without its float_roundtrip feature: the result can be
// one unit in the last place off the nearest float64, and logs hold what it gave.
func (d *decoder) number() number {
	positive := d.buf[d.pos] != '-'
	if !positive {
		d.pos++
	}
	significand, ok := d.digit()
	if !ok {
		if d.atEnd() {
			d.failAt("EOF while parsing a value", d.pos)
		} else {
			d.failAt(invalidNumber, d.pos+1)
		}
		return number{}
	}
	d.pos++
	exponent := 0
	if significand == 0 {
		if _, more := d.digit(); more {
			d.fail(invalidNumber)
			return number{}
		}
	} else {
		for {
			digit, more := d.digit()
			if !more {
				break
			}
			if overflows(significand, digit) {
				exponent = d.skipDigits()
				if !d.pointHere() && !d.exponentHere() {
					return d.float(positive, significand, exponent)
				}
				break
			}
			d.pos++
			significand = significand*10 + digit
		}
	}
	switch {
	case d.pointHere():
		return d.decimal(positive, significand, exponent)
	case d.exponentHere():
		return d.exponent(positive, significand, exponent)
	case positive:
		return number{unsigned: significand}
	}
	if negative := -int64(significand); negative < 0 {
		return number{kind: negativeNumber, negative: negative}
	}
	return number{kind: floatNumber, float: -float64(significand)}
}

func overflows(significand, digit uint64) bool {
	const limit = math.MaxUint64 / 10
	return significand >= limit && (significand > limit || digit > math.MaxUint64%10)
}

func (d *decoder) decimal(positive bool, significand uint64, exponent int) number {
	d.pos++
	start := d.pos
	for {
		digit, more := d.digit()
		if !more {
			break
		}
		if overflows(significand, digit) {
			d.skipDigits()
			break
		}
		d.pos++
		significand = significand*10 + digit
		exponent--
	}
	if d.pos == start {
		if d.atEnd() {
			d.fail("EOF while parsing a value")
		} else {
			d.fail(invalidNumber)
		}
		return number{}
	}
	if d.exponentHere() {
		return d.exponent(positive, significand, exponent)
	}
	return d.float(positive, significand, exponent)
}

func (d *decoder) exponent(positive bool, significand uint64, starting int) number {
	d.pos++
	up := true
	if d.pos < len(d.buf) && (d.buf[d.pos] == '+' || d.buf[d.pos] == '-') {
		up = d.buf[d.pos] == '+'
		d.pos++
	}
	digit, ok := d.digit()
	if !ok {
		if d.atEnd() {
			d.failAt("EOF while parsing a value", d.pos)
		} else {
			d.failAt(invalidNumber, d.pos+1)
		}
		return number{}
	}
	exponent := 0
	for ok {
		d.pos++
		exponent = exponent*10 + int(digit)
		digit, ok = d.digit()
		if ok && exponent*10+int(digit) > math.MaxInt32 {
			if significand != 0 && up {
				d.failAt("number out of range", d.pos+1)
				return number{}
			}
			d.skipDigits()
			return d.float(positive, 0, 0)
		}
	}
	if !up {
		exponent = -exponent
	}
	return d.float(positive, significand, starting+exponent)
}

var powersOf10 = func() (powers [309]float64) {
	for i := range powers {
		powers[i], _ = strconv.ParseFloat("1e"+strconv.Itoa(i), 64)
	}
	return powers
}()

func (d *decoder) float(positive bool, significand uint64, exponent int) number {
	f := float64(significand)
	for exponent < -308 && f != 0 {
		f /= 1e308
		exponent += 308
	}
	switch {
	case f == 0:
	case exponent < 0:
		f /= powersOf10[-exponent]
	case exponent > 308:
		f = math.Inf(1)
	default:
		f *= powersOf10[exponent]
	}
	if math.IsInf(f, 0) {
		d.failAt("number out of range", d.pos)
		return number{}
	}
	if !positive {
		f = -f
	}
	return number{kind: floatNumber, float: f}
}

func (d *decoder) skipNumber() {
	if d.buf[d.pos] == '-' {
		d.pos++
	}
	first, ok := d.digit()
	if !ok {
		d.failAt(invalidNumber, d.pos+1)
		return
	}
	d.pos++
	if first != 0 {
		d.skipDigits()
	} else if _, more := d.digit(); more {
		d.fail(invalidNumber)
		return
	}
	if d.pointHere() {
		d.pos++
		if d.skipDigits() == 0 {
			d.fail(invalidNumber)
			return
		}
	}
	if d.exponentHere() {
		d.pos++
		if d.pos < len(d.buf) && (d.buf[d.pos] == '+' || d.buf[d.pos] == '-') {
			d.pos++
		}
		if d.skipDigits() == 0 {
			d.failAt(invalidNumber, d.pos+1)
		}
	}
}

func readString(v *string, d *decoder) {
	if d.peek() != '"' {
		d.mismatch("a string")
		return
	}
	*v = string(d.quoted())
}

func readBool(v *bool, d *decoder) {
	switch d.peek() {
	case 't':
		d.literal("true")
		*v = true
	case 'f':
		d.literal("false")
		*v = false
	default:
		d.mismatch("a boolean")
	}
}

func readUint8(v *uint8, d *decoder)   { *v = uint8(readUnsigned(d, math.MaxUint8, "u8")) }
func readUint16(v *uint16, d *decoder) { *v = uint16(readUnsigned(d, math.MaxUint16, "u16")) }
func readUint32(v *uint32, d *decoder) { *v = uint32(readUnsigned(d, math.MaxUint32, "u32")) }
func readUint64(v *uint64, d *decoder) { *v = readUnsigned(d, math.MaxUint64, "u64") }

func readUnsigned(d *decoder, limit uint64, expected string) uint64 {
	n, ok := d.integer(expected)
	if ok && (n.kind == negativeNumber || n.unsigned > limit) {
		d.refuse("invalid value: " + n.describe() + ", expected " + expected)
	}
	return n.unsigned
}

func readInt32(v *int32, d *decoder) {
	*v = int32(readSigned(d, math.MinInt32, math.MaxInt32, "i32"))
}

func readInt64(v *int64, d *decoder) { *v = readSigned(d, math.MinInt64, math.MaxInt64, "i64") }

func readSigned(d *decoder, least, most int64, expected string) int64 {
	n, ok := d.integer(expected)
	if !ok {
		return 0
	}
	if n.unsigned > uint64(most) || n.negative < least {
		d.refuse("invalid value: " + n.describe() + ", expected " + expected)
		return 0
	}
	if n.kind == negativeNumber {
		return n.negative
	}
	return int64(n.unsigned)
}

func (d *decoder) integer(expected string) (number, bool) {
	if c := d.peek(); c != '-' && !isDigit(c) {
		d.mismatch(expected)
		return number{}, false
	}
	n := d.number()
	if d.err == nil && n.kind == floatNumber {
		d.refuse("invalid type: " + n.describe() + ", expected " + expected)
	}
	return n, d.err == nil
}

func readFloat64(v *float64, d *decoder) {
	if c := d.peek(); c != '-' && !isDigit(c) {
		d.mismatch("f64")
		return
	}
	switch n := d.number(); n.kind {
	case unsignedNumber:
		*v = float64(n.unsigned)
	case negativeNumber:
		*v = float64(n.negative)
	case floatNumber:
		*v = n.float
	}
}

func readOption[T any](v **T, d *decoder, read func(*T, *decoder)) {
	if d.null() {
		*v = nil
		return
	}
	if d.err != nil {
		return
	}
	*v = new(T)
	read(*v, d)
}

func readList[T any](v *[]T, d *decoder, read func(*T, *decoder)) {
	if d.peek() != '[' {
		d.mismatch("a sequence")
		return
	}
	if !d.descend() {
		return
	}
	var list []T
	for d.nextElement() {
		var item T
		list = append(list, item)
		read(&list[len(list)-1], d)
	}
	d.depth--
	if d.err == nil {
		d.pos++
	}
	*v = list
}

func readMap[T any](v *map[string]T, d *decoder, read func(*T, *decoder)) {
	if !d.openObject("a map") {
		return
	}
	var entries map[string]T
	for d.nextKey() {
		key := string(d.key)
		var item T
		read(&item, d)
		if entries == nil {
			entries = make(map[string]T)
		}
		entries[key] = item
	}
	d.closeObject()
	*v = entries
}

func readValue(v *jsontext.Value, d *decoder) {
	d.value = d.canonical(d.value[:0])
	if d.err == nil {
		*v = jsontext.Value(string(d.value))
	}
}

func readOptionalValue(v *jsontext.Value, d *decoder) {
	if d.null() {
		*v = nil
		return
	}
	readValue(v, d)
}
