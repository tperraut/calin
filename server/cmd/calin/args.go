package main

import (
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"calin/internal/text"
)

type kind int

const (
	words kind = iota
	path
	port
	flag
)

type option struct {
	name, value, about             string
	kind                           kind
	required, repeated, positional bool
}

type spec struct {
	name, about string
	options     []option
	subs        []*spec
	action      action
}

type invocation struct {
	command *spec
	values  map[string][]string
}

func (i invocation) lookup(name string) (string, bool) {
	values, ok := i.values[name]
	if !ok {
		return "", false
	}
	return strings.Join(values, ""), true
}

func (i invocation) one(name string) string {
	value, _ := i.lookup(name)
	return value
}

// stop is what the command line answers without running a command.
type stop struct {
	code           int
	stdout, stderr string
}

type parser struct {
	args    []string
	command *spec
	path    []string
	values  map[string][]string
	// after "--" nothing is a flag or a subcommand
	escaped bool
}

// parse accepts and refuses what the Rust binary's clap does.
func parse(args []string) (invocation, *stop) {
	p := &parser{args: args, command: root, path: []string{"calin"}, values: map[string][]string{}}
	for len(p.args) > 0 {
		arg := p.next()
		var stopped *stop
		switch {
		case p.escaped || arg == "-" || !strings.HasPrefix(arg, "-"):
			stopped = p.word(arg)
		case arg == "--":
			p.escaped = true
		case strings.HasPrefix(arg, "--"):
			stopped = p.long(arg[2:])
		default:
			stopped = p.short(arg[1:])
		}
		if stopped != nil {
			return invocation{}, stopped
		}
	}
	return p.end()
}

func (p *parser) next() string {
	arg := p.args[0]
	p.args = p.args[1:]
	return arg
}

func (p *parser) find(name string) (option, bool) {
	i := slices.IndexFunc(p.command.options, func(o option) bool { return !o.positional && o.name == name })
	if i < 0 {
		return option{}, false
	}
	return p.command.options[i], true
}

func (p *parser) positional() (option, bool) {
	i := slices.IndexFunc(p.command.options, func(o option) bool { return o.positional })
	if i < 0 {
		return option{}, false
	}
	return p.command.options[i], true
}

func (p *parser) sub(name string) *spec {
	if name == helpCommand.name && len(p.command.subs) > 0 {
		return helpCommand
	}
	for _, sub := range p.command.subs {
		if sub.name == name {
			return sub
		}
	}
	return nil
}

func (p *parser) long(arg string) *stop {
	name, value, attached := strings.Cut(arg, "=")
	builtin := name == "help" || name == "version" && p.command == root
	o, known := p.find(name)
	if !known && !builtin {
		return p.unknown("--" + name)
	}
	if attached && (builtin || o.kind == flag) {
		return p.fail("unexpected value '"+value+"' for '--"+name+"' found; no more were expected", "", p.usageWith(name))
	}
	switch {
	case name == "help":
		return p.showHelp()
	case builtin:
		return showVersion()
	case o.kind == flag:
		return p.set(o, "")
	case attached:
		return p.set(o, value)
	}
	return p.following(o)
}

// following takes the argument after a flag as its value.
func (p *parser) following(o option) *stop {
	missing := "a value is required for '" + o.label() + "' but none was supplied"
	if len(p.args) == 0 {
		return p.fail(missing, "", "")
	}
	value := p.args[0]
	if value == "-" || !strings.HasPrefix(value, "-") {
		return p.set(o, p.next())
	}
	name, _, _ := strings.Cut(strings.TrimPrefix(value, "--"), "=")
	_, known := p.find(name)
	if value == "--" || value == "-h" || strings.HasPrefix(value, "--") && (known || name == "help") {
		return p.fail(missing, "", "")
	}
	p.next()
	if long, ok := strings.CutPrefix(value, "--"); ok {
		name, _, _ := strings.Cut(long, "=")
		return p.unknown("--" + name)
	}
	return p.short(value[1:])
}

// short reads the first letter of a cluster: each one answers or is refused.
func (p *parser) short(cluster string) *stop {
	switch c, _ := utf8.DecodeRuneInString(cluster); {
	case c == 'h':
		return p.showHelp()
	case c == 'V' && p.command == root:
		return showVersion()
	default:
		return p.unknown("-" + string(c))
	}
}

func (p *parser) word(arg string) *stop {
	if len(p.command.subs) > 0 {
		sub := p.sub(arg)
		switch {
		case sub != nil && p.escaped:
			return p.fail("unexpected argument '"+arg+"' found",
				"subcommand '"+arg+"' exists; to use it, remove the '--' before it", p.command.usage(p.path, nil))
		case sub == helpCommand:
			return p.helpFor()
		case sub != nil:
			p.command, p.path = sub, append(p.path, sub.name)
			return nil
		}
		return p.unrecognized(arg)
	}
	o, ok := p.positional()
	if _, taken := p.values[o.name]; !ok || taken {
		return p.unexpected(arg)
	}
	return p.set(o, arg)
}

func (p *parser) set(o option, value string) *stop {
	if _, twice := p.values[o.name]; twice && !o.repeated {
		return p.fail("the argument '"+o.label()+"' cannot be used multiple times", "", p.command.usage(p.path, nil))
	}
	switch {
	case o.kind == path && value == "":
		return p.fail("a value is required for '"+o.label()+"' but none was supplied", "", "")
	case o.kind == words && !utf8.ValidString(value):
		return p.fail("invalid UTF-8 was detected in one or more arguments", "", p.command.usage(p.path, nil))
	case o.kind == port:
		if _, err := text.Uint16(value); err != nil {
			reason := err.Error()
			if strings.HasPrefix(reason, "number too large") {
				reason = value + " is not in 0..=65535"
			}
			return p.fail("invalid value '"+value+"' for '"+o.label()+"': "+reason, "", "")
		}
	}
	p.values[o.name] = append(p.values[o.name], value)
	return nil
}

func (p *parser) end() (invocation, *stop) {
	switch {
	case p.command == root:
		p.command = serveCommand
	case len(p.command.subs) > 0:
		return invocation{}, &stop{code: 2, stderr: p.command.help(p.path)}
	}
	var missing []string
	for _, o := range p.command.options {
		if _, ok := p.values[o.name]; o.required && !ok {
			missing = append(missing, "  "+o.label())
		}
	}
	if len(missing) > 0 {
		// clap names what was needed and what was given, without [OPTIONS].
		used := map[string][]string{"": nil}
		for name, values := range p.values {
			used[name] = values
		}
		return invocation{}, p.fail("the following required arguments were not provided:\n"+strings.Join(missing, "\n"),
			"", p.command.usage(p.path, used))
	}
	return invocation{p.command, p.values}, nil
}

// helpFor answers "help", followed by the names of a command.
func (p *parser) helpFor() *stop {
	for len(p.args) > 0 {
		name := p.next()
		sub := p.sub(name)
		switch {
		case sub == nil && strings.HasPrefix(name, "-"):
			// clap suggests nothing for a flag given to "help".
			return p.fail("unrecognized subcommand '"+name+"'", "", p.command.usage(p.path, nil))
		case sub == nil:
			return p.unrecognized(name)
		}
		p.command, p.path = sub, append(p.path, name)
	}
	return p.showHelp()
}

func (p *parser) showHelp() *stop { return &stop{stdout: p.command.help(p.path)} }

func showVersion() *stop { return &stop{stdout: "calin " + version + "\n"} }

func (p *parser) fail(message, tip, usage string) *stop {
	var out strings.Builder
	fmt.Fprintf(&out, "error: %s\n\n", message)
	if tip != "" {
		fmt.Fprintf(&out, "  tip: %s\n\n", tip)
	}
	if usage != "" {
		fmt.Fprintf(&out, "Usage: %s\n\n", usage)
	}
	out.WriteString("For more information, try '--help'.\n")
	return &stop{code: 2, stderr: out.String()}
}

// usageWith is the usage line that shows what was used, and name too.
func (p *parser) usageWith(name string) string {
	if name == "help" || name == "version" {
		line := strings.Join(p.path, " ") + " --" + name
		if len(p.command.subs) > 0 && len(p.path) > 1 {
			line += " <COMMAND>"
		}
		return line
	}
	used := map[string][]string{name: nil}
	for given, values := range p.values {
		used[given] = values
	}
	return p.command.usage(p.path, used)
}

func (p *parser) unexpected(arg string) *stop {
	return p.fail("unexpected argument '"+arg+"' found", "", p.command.usage(p.path, nil))
}

func (p *parser) unknown(arg string) *stop {
	message := "unexpected argument '" + arg + "' found"
	if name, long := strings.CutPrefix(arg, "--"); long {
		candidates := []string{"help"}
		if p.command == root {
			candidates = append(candidates, "version")
		}
		for _, o := range p.command.options {
			if !o.positional {
				candidates = append(candidates, o.name)
			}
		}
		if close := similar(name, candidates); len(close) > 0 {
			best := close[len(close)-1]
			return p.fail(message, "a similar argument exists: '--"+best+"'", p.usageWith(best))
		}
	}
	tip := ""
	if _, ok := p.positional(); ok {
		tip = "to pass '" + arg + "' as a value, use '-- " + arg + "'"
	}
	usage := p.command.usage(p.path, nil)
	if strings.HasPrefix(arg, "--") && len(p.values) > 0 {
		usage = p.command.usage(p.path, p.values)
	}
	return p.fail(message, tip, usage)
}

func (p *parser) unrecognized(name string) *stop {
	var candidates []string
	for _, sub := range p.command.subs {
		candidates = append(candidates, sub.name)
	}
	if len(candidates) > 0 {
		candidates = append(candidates, helpCommand.name)
	}
	tip := ""
	switch close := similar(name, candidates); {
	case len(close) == 1:
		tip = "a similar subcommand exists: '" + close[0] + "'"
	case len(close) > 1:
		tip = "some similar subcommands exist: '" + strings.Join(close, "', '") + "'"
	}
	return p.fail("unrecognized subcommand '"+name+"'", tip, p.command.usage(p.path, nil))
}

// similar lists the candidates clap would suggest, the closest last.
func similar(name string, candidates []string) []string {
	var close []string
	for _, candidate := range candidates {
		if jaro(name, candidate) > 0.7 {
			close = append(close, candidate)
		}
	}
	slices.SortStableFunc(close, func(a, b string) int {
		switch x, y := jaro(name, a), jaro(name, b); {
		case x < y:
			return -1
		case x > y:
			return 1
		}
		return 0
	})
	return close
}

// jaro is the similarity of https://en.wikipedia.org/wiki/Jaro%E2%80%93Winkler_distance.
func jaro(first, second string) float64 {
	a, b := []rune(first), []rune(second)
	if len(a) == 0 || len(b) == 0 {
		return 0
	}
	window := max(max(len(a), len(b))/2-1, 0)
	taken := make([]bool, len(b))
	var matched []rune
	for i, r := range a {
		for j := max(i-window, 0); j < min(i+window+1, len(b)); j++ {
			if !taken[j] && b[j] == r {
				taken[j] = true
				matched = append(matched, r)
				break
			}
		}
	}
	if len(matched) == 0 {
		return 0
	}
	moved, k := 0, 0
	for j, r := range b {
		if taken[j] {
			if matched[k] != r {
				moved++
			}
			k++
		}
	}
	m := float64(len(matched))
	return (m/float64(len(a)) + m/float64(len(b)) + (m-float64(moved/2))/m) / 3
}
