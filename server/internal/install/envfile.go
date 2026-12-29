package install

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

var plainEnv = regexp.MustCompile("^[a-zA-Z0-9@%+=:,./_|-]+$")
var envKey = regexp.MustCompile("^[a-zA-Z_][a-zA-Z0-9_]*$")

const doubleEscapes = "\"\\`$"

func assignment(k, v string) string {
	if plainEnv.MatchString(v) {
		return k + "=" + v
	}
	var b strings.Builder
	b.WriteString(k + "=\"")
	for _, c := range v {
		if strings.ContainsRune(doubleEscapes, c) {
			b.WriteByte('\\')
		}
		b.WriteRune(c)
	}
	b.WriteByte('"')
	return b.String()
}

type Pair struct{ Key, Value string }

func (p Pair) Format(f fmt.State, _ rune) { fmt.Fprint(f, p.Key+"=REDACTED") }

type EnvParseError struct {
	Line    int
	Problem string
}

func (e *EnvParseError) Error() string { return fmt.Sprintf("line %d: %s", e.Line, e.Problem) }

type state uint8

const (
	preKey state = iota
	key
	preValue
	unquoted
	single
	double
	comment
)

type parser struct {
	pairs               []Pair
	state               state
	name, val           strings.Builder
	keep, line, keyLine int
	escaped             bool
}

func ParseEnvFile(text string) ([]Pair, error) {
	p := parser{line: 1}
	for _, c := range text {
		if p.endsLine(c) {
			if err := p.end(); err != nil {
				return nil, err
			}
		} else {
			p.step(c)
		}
		if c == '\n' {
			p.line++
		}
	}
	if p.state == single || p.state == double {
		return nil, &EnvParseError{p.keyLine, "an unterminated quote"}
	}
	if err := p.end(); err != nil {
		return nil, err
	}
	return p.pairs, nil
}

func (p *parser) endsLine(c rune) bool {
	return (c == '\n' || c == '\r') && !p.escaped && p.state != single && p.state != double
}

func (p *parser) step(c rune) {
	switch p.state {
	case preKey:
		p.startKey(c)
	case key:
		if c == '=' {
			p.state = preValue
		} else {
			p.name.WriteRune(c)
		}
	case preValue:
		p.startValue(c)
	case comment:
		p.escaped = !p.escaped && c == '\\'
	case single:
		if c == '\'' {
			p.state = preValue
		} else {
			p.append(c)
		}
	case double, unquoted:
		p.value(c)
	}
}

func (p *parser) startKey(c rune) {
	if c == '#' || c == ';' {
		p.state = comment
		return
	}
	if strings.ContainsRune(" \t\n\r\f", c) {
		return
	}
	p.keyLine = p.line
	p.name.WriteRune(c)
	p.state = key
}

func (p *parser) startValue(c rune) {
	switch c {
	case '\'':
		p.state = single
	case '"':
		p.state = double
	case ' ', '\t':
	default:
		p.state = unquoted
		p.value(c)
	}
}

func (p *parser) value(c rune) {
	switch {
	case p.escaped:
		p.escape(c)
	case c == '\\':
		p.escaped = true
	case p.state == double && c == '"':
		p.state = preValue
	case p.state == unquoted && (c == ' ' || c == '\t'):
		p.val.WriteRune(c)
	default:
		p.append(c)
	}
}

func (p *parser) escape(c rune) {
	p.escaped = false
	if c == '\n' {
		return
	}
	if p.state == double && !strings.ContainsRune(doubleEscapes, c) {
		p.val.WriteByte('\\')
	}
	p.append(c)
}

func (p *parser) append(c rune) { p.val.WriteRune(c); p.keep = p.val.Len() }

func (p *parser) end() error {
	switch p.state {
	case key:
		return &EnvParseError{p.line, "a line without `=`"}
	case preValue, unquoted:
		name := strings.TrimRightFunc(p.name.String(), unicode.IsSpace)
		if !envKey.MatchString(name) {
			return &EnvParseError{p.keyLine, "invalid variable name"}
		}
		p.pairs = slices.DeleteFunc(p.pairs, func(v Pair) bool { return v.Key == name })
		p.pairs = append(p.pairs, Pair{name, p.val.String()[:p.keep]})
		p.name.Reset()
		p.val.Reset()
		p.keep = 0
	case preKey, comment, single, double:
	}
	p.state = preKey
	return nil
}
