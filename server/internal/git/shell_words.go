package git

import (
	"slices"
	"strings"
	"unicode"
)

const maxShellNesting = 2

type shellReading int

const (
	plainReading shellReading = iota
	wideReading
)

// VisitShellCommands visits the program names and arguments of script, those of nested shell
// scripts included, without running them.
//
// The script is read like a shell reads it, but nothing is expanded. Quotes, `\`, comments,
// here-documents and `bash -c '…'` are understood; a function, an alias, `eval`, `xargs`, a
// variable that holds the command and a script file that holds it are not.
func VisitShellCommands(script string, visit func(program string, args []string)) {
	visitCommands(script, wideReading, 0, visit)
}

func visitCommands(script string, reading shellReading, depth int, visit func(string, []string)) {
	lexer := readShell(script, reading)
	for _, words := range lexer.commands {
		visitInvocation(words, reading, depth, visit)
	}
	if depth < maxShellNesting {
		for _, script := range lexer.substitutions {
			visitCommands(script, reading, depth+1, visit)
		}
	}
}

var shellPrefixes = []string{
	"env", "command", "exec", "time", "nohup", "!", "if", "then", "else", "elif", "do", "while", "until", "{",
}

func isAssignment(word string) bool {
	name, _, assigns := strings.Cut(word, "=")
	return assigns && name != "" && !('0' <= name[0] && name[0] <= '9') &&
		!strings.ContainsFunc(name, func(r rune) bool { return !isASCIIAlphanumeric(r) && r != '_' })
}

func baseName(program string) string { return program[strings.LastIndexByte(program, '/')+1:] }

func visitInvocation(words []string, reading shellReading, depth int, visit func(string, []string)) {
	named := func(word string) string {
		if reading == wideReading {
			return baseName(word)
		}
		return word
	}
	isPrefix := func(word string) bool {
		return isAssignment(word) || slices.Contains(shellPrefixes, word) ||
			isAssignment(named(word)) || slices.Contains(shellPrefixes, named(word))
	}
	at := 0
	for at < len(words) &&
		(isPrefix(words[at]) || at > 0 && named(words[at-1]) == "env" && strings.HasPrefix(words[at], "-")) {
		at++
	}
	// `rtk [proxy|test|bypass] <command>` runs the command and condenses what it prints.
	if reading == wideReading && at < len(words) && baseName(words[at]) == "rtk" {
		at++
		if at < len(words) && slices.Contains([]string{"proxy", "test", "bypass"}, words[at]) {
			at++
		}
	}
	if at >= len(words) {
		return
	}
	name, rest := baseName(words[at]), words[at+1:]
	if slices.Contains([]string{"bash", "sh", "zsh", "dash", "ksh"}, name) && depth < maxShellNesting {
		flag := slices.IndexFunc(rest, func(word string) bool {
			return strings.HasPrefix(word, "-") && !strings.HasPrefix(word, "--") && strings.Contains(word, "c")
		})
		if flag >= 0 && flag+1 < len(rest) {
			visitCommands(rest[flag+1], reading, depth+1, visit)
			return
		}
	}
	visit(name, rest)
}

type shellLexer struct {
	chars   []rune
	reading shellReading

	commands [][]string

	substitutions []string

	words []string
	word  []rune

	open bool

	redirected bool

	heredocs []string
}

func readShell(script string, reading shellReading) *shellLexer {
	l := &shellLexer{chars: []rune(script), reading: reading}
	for at := 0; at < len(l.chars); {
		at = l.step(at)
	}
	l.endCommand()
	return l
}

func (l *shellLexer) at(i int) rune {
	if i < len(l.chars) {
		return l.chars[i]
	}
	return 0
}

func (l *shellLexer) find(c rune, from int) int {
	if from >= len(l.chars) {
		return len(l.chars)
	}
	if at := slices.Index(l.chars[from:], c); at >= 0 {
		return from + at
	}
	return len(l.chars)
}

func (l *shellLexer) endWord() {
	if !l.open {
		return
	}
	if !l.redirected {
		l.words = append(l.words, string(l.word))
	}
	l.word, l.open, l.redirected = nil, false, false
}

func (l *shellLexer) endCommand() {
	l.endWord()
	l.redirected = false
	if len(l.words) > 0 {
		l.commands = append(l.commands, l.words)
		l.words = nil
	}
}

func (l *shellLexer) push(c rune) {
	l.word = append(l.word, c)
	l.open = true
}

func (l *shellLexer) step(at int) int {
	c, next, wide := l.chars[at], l.at(at+1), l.reading == wideReading
	switch {
	case c == '\'':
		end := l.find('\'', at+1)
		l.word = append(l.word, l.chars[at+1:end]...)
		l.open = true
		return end + 1
	case c == '"':
		return l.doubleQuoted(at + 1)
	case c == '\\':
		if at+1 < len(l.chars) && next != '\n' {
			l.push(next)
		}
		return at + 2
	case c == '#' && !l.open:
		return l.find('\n', at)
	case c == ' ', c == '\t', c == '\r':
		l.endWord()
	case c == '\n':
		l.endCommand()
		return l.skipHeredocs(at + 1)
	case c == '&' && wide && next == '>':
		return l.redirection(at + 1)
	case strings.ContainsRune(";|&()`", c):
		l.endCommand()
	case c == '<' && next == '<' && l.at(at+2) != '<':
		l.endWord()
		return l.heredocDelimiter(at + 2)
	case (c == '<' || c == '>') && wide && next != '(':
		return l.redirection(at)
	case c == '<', c == '>':
		l.endWord()
	default:
		l.push(c)
	}
	return at + 1
}

func (l *shellLexer) redirection(at int) int {
	if !slices.ContainsFunc(l.word, func(r rune) bool { return r < '0' || r > '9' }) {
		l.word, l.open = nil, false
	}
	l.endWord()
	l.redirected = true
	for l.at(at) == '<' || l.at(at) == '>' {
		at++
	}
	if l.at(at) == '&' || l.at(at) == '|' {
		at++
	}
	return at
}

func (l *shellLexer) doubleQuoted(at int) int {
	l.open = true
	for at < len(l.chars) && l.chars[at] != '"' {
		c, next := l.chars[at], l.at(at+1)
		switch {
		case c == '\\' && next != 0 && strings.ContainsRune("$`\"\\\n", next):
			if next != '\n' {
				l.word = append(l.word, next)
			}
			at += 2
		case l.reading == wideReading && c == '$' && next == '(' && l.at(at+2) != '(':
			end := l.substitutionEnd(at + 2)
			l.word = append(l.word, '$', '(')
			l.substitutions = append(l.substitutions, string(l.chars[at+2:end]))
			at = end
		default:
			l.word = append(l.word, c)
			at++
		}
	}
	return at + 1
}

func (l *shellLexer) substitutionEnd(at int) int {
	for open := 1; at < len(l.chars); at++ {
		switch l.chars[at] {
		case '(':
			open++
		case ')':
			if open--; open == 0 {
				return at
			}
		}
	}
	return at
}

func (l *shellLexer) heredocDelimiter(at int) int {
	if l.at(at) == '-' {
		at++
	}
	for l.at(at) == ' ' || l.at(at) == '\t' {
		at++
	}
	var delimiter []rune
	for ; at < len(l.chars); at++ {
		c := l.chars[at]
		if unicode.IsSpace(c) || strings.ContainsRune(";|&()<>", c) {
			break
		}
		if !strings.ContainsRune(`'"\`, c) {
			delimiter = append(delimiter, c)
		}
	}
	if len(delimiter) > 0 {
		l.heredocs = append(l.heredocs, string(delimiter))
	}
	return at
}

func (l *shellLexer) skipHeredocs(at int) int {
	for _, delimiter := range l.heredocs {
		for at < len(l.chars) {
			end := l.find('\n', at)
			line := string(l.chars[at:end])
			at = min(end+1, len(l.chars))
			if strings.TrimSpace(line) == delimiter {
				break
			}
		}
	}
	l.heredocs = nil
	return at
}
