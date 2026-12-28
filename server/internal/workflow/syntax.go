package workflow

import (
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"go.yaml.in/yaml/v4"
)

func invalid(line, col int, msg string) *Problem {
	return &Problem{&line, document, fmt.Sprintf("invalid YAML: %s at line %d, column %d", msg, line, col)}
}

func parserInput(src string) string {
	if strings.HasPrefix(src, "\t") {
		src = " " + src[1:]
	}
	if len(src) >= 9 && strings.HasPrefix(src, "%YAML 1.") && src[8] >= '0' && src[8] <= '9' {
		return "%YAML 1.1" + src[9:]
	}
	return src
}

func (r *yamlReader) syntax(err error) *Problem {
	var e *yaml.LoadError
	if !errors.As(err, &e) {
		return invalid(1, 1, err.Error())
	}
	line := e.Mark.Line
	if line == 0 {
		for i, s := range r.lines {
			for j, c := range s {
				if c < ' ' && c != '\t' && c != '\r' {
					return invalid(i+1, utf8.RuneCountInString(s[:j])+1, fmt.Sprintf("unexpected character: `\\u{%x}'", c))
				}
			}
		}
		return invalid(1, 1, e.Message)
	}
	if msg, found := contextErrors[e.Message]; found {
		return invalid(e.ContextMark.Line, e.ContextMark.Column, msg)
	}
	if strings.HasPrefix(e.ContextMsg, "while parsing a flow") {
		return r.flowError(e)
	}
	return r.tokenError(e)
}

var contextErrors = map[string]string{
	"did not find expected version number":                  "while scanning a YAML directive, did not find expected version number",
	"did not find expected alphabetic or numeric character": "while scanning an anchor or alias, did not find expected alphabetic or numeric character",
	"could not find expected ':'":                           "simple key expected ':'",
	"found a tab character that violates indentation":       "while scanning a plain scalar, found a tab",
	"found unknown escape character":                        "while parsing a quoted scalar, found unknown escape character",
	"found unexpected end of stream":                        "unclosed quote",
}

func (r *yamlReader) at(mark yaml.Mark) (string, rune) {
	if mark.Line < 1 || mark.Line > len(r.lines) {
		return "", 0
	}
	s := r.lines[mark.Line-1]
	col := 1
	for i, c := range s {
		if col == mark.Column {
			return s[:i], c
		}
		col++
	}
	return s, 0
}

func (r *yamlReader) tokenError(e *yaml.LoadError) *Problem {
	line, col := e.Mark.Line, e.Mark.Column
	prefix, here := r.at(e.Mark)
	msg := e.Message
	switch {
	case msg == "found incompatible YAML document":
		msg = "unsupported YAML major version"
	case strings.HasPrefix(msg, "unknown anchor"):
		msg = "alias references unknown anchor"
	case msg == "found character that cannot start any token":
		if here == '\t' {
			msg = "tabs disallowed within this context (block indentation)"
			col++
		} else {
			msg = fmt.Sprintf("unexpected character: `%c'", here)
		}
	case strings.HasSuffix(strings.TrimSpace(prefix), "'"):
		msg = "invalid trailing content after single-quoted scalar"
	case strings.HasSuffix(strings.TrimSpace(prefix), "\""):
		msg = "invalid trailing content after double-quoted scalar"
	case strings.HasPrefix(e.ContextMsg, "while parsing"):
		msg = e.ContextMsg + ", " + msg
	}
	return invalid(line, col, msg)
}

func (r *yamlReader) flowError(e *yaml.LoadError) *Problem {
	_, here := r.at(e.Mark)
	line, col := e.Mark.Line, e.Mark.Column
	if here == ':' && e.ContextMsg == "while parsing a flow sequence" {
		return invalid(line, col, "illegal placement of ':' indicator")
	}
	if here == ',' {
		return invalid(line, col, "unexpected EOF while parsing an implicit flow mapping")
	}
	open := e.ContextMark
	_, bracket := r.at(open)
	if e.ContextMsg == "while parsing a flow node" {
		for i := min(len(r.lines), line) - 1; i >= 0; i-- {
			s := r.lines[i]
			if i == line-1 {
				s, _ = r.at(e.Mark)
			}
			if pos := strings.LastIndexAny(s, "[{"); pos >= 0 {
				open.Line, open.Column = i+1, utf8.RuneCountInString(s[:pos])+1
				bracket = rune(s[pos])
				break
			}
		}
	}
	if here == 0 {
		return invalid(open.Line, open.Column, fmt.Sprintf("unclosed bracket '%c'", bracket))
	}
	if here == ']' || here == '}' {
		return invalid(open.Line, open.Column, fmt.Sprintf("mismatched bracket '%c' closed by '%c'", bracket, here))
	}
	return invalid(line, col, e.ContextMsg+", "+e.Message)
}
