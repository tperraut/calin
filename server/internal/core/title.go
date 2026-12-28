package core

import (
	"strings"
	"unicode/utf8"
)

const (
	titleChars    = 80
	TaskNameChars = 60
	excerptChars  = 80
)

// DefaultTitle is the title of a session that was not given one: the first line of its prompt.
func DefaultTitle(prompt string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(prompt), "\n")
	return FirstChars(strings.TrimSpace(line), titleChars)
}

// Excerpt is the first line of text that says something, cut to 80 characters with an ellipsis
// when it is longer. Empty when the text is blank.
func Excerpt(text string) string {
	for line := range strings.Lines(text) {
		if line = strings.TrimSpace(line); line == "" {
			continue
		}
		if len(line) <= excerptChars || utf8.RuneCountInString(line) <= excerptChars {
			return line
		}
		return FirstChars(line, excerptChars-1) + "…"
	}
	return ""
}

// FirstChars is s cut after limit characters.
func FirstChars(s string, limit int) string {
	count := 0
	for i := range s {
		if count == limit {
			return s[:i]
		}
		count++
	}
	return s
}
