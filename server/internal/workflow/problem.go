package workflow

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"strings"
)

type Subject struct {
	Kind  string  `json:"kind"`
	ID    *string `json:"id,omitzero"`
	Index *int    `json:"index,omitzero"`
}

var document = Subject{Kind: "workflow"}

type Problem struct {
	Line    *int    `json:"line"`
	Subject Subject `json:"subject"`
	Message string  `json:"message"`
}

func (p Problem) String() string {
	if p.Line == nil {
		return p.Message
	}
	return fmt.Sprintf("line %d: %s", *p.Line, p.Message)
}

type Problems []Problem

func (p Problems) Error() string {
	lines := make([]string, len(p))
	for i, problem := range p {
		lines[i] = problem.String()
	}
	return strings.Join(lines, "\n")
}

func (p *Problems) add(line int, subject Subject, format string, args ...any) {
	problem := Problem{Subject: subject, Message: fmt.Sprintf(format, args...)}
	if line > 0 {
		problem.Line = &line
	}
	*p = append(*p, problem)
}

func (p Problems) sorted() Problems {
	rank := func(a Problem) int {
		if a.Line != nil {
			return *a.Line
		}
		return math.MaxInt
	}
	slices.SortStableFunc(p, func(a, b Problem) int { return cmp.Compare(rank(a), rank(b)) })
	return p
}
