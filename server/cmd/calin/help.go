package main

import (
	"fmt"
	"strings"
)

var goHelp = strings.NewReplacer("127.0.0.1:4680]", "127.0.0.1:4690]", "~/.calin]", "~/.calin-go]")

var helpCommand = &spec{
	name: "help", about: "Print this message or the help of the given subcommand(s)",
}

func (o option) label() string {
	switch {
	case o.positional:
		return "[" + o.value + "]"
	case o.kind == flag:
		return "--" + o.name
	}
	return "--" + o.name + " <" + o.value + ">"
}

// usage is clap's usage line: of the whole command, or of what was used and what it needs.
func (s *spec) usage(path []string, used map[string][]string) string {
	line := strings.Join(path, " ")
	switch {
	case s == helpCommand:
		return line + " [COMMAND]..."
	case len(s.subs) > 0:
		if len(path) == 1 {
			return line + " [COMMAND]"
		}
		return line + " <COMMAND>"
	}
	if len(used) == 0 {
		line += " [OPTIONS]"
	}
	positional := ""
	for _, o := range s.options {
		_, was := used[o.name]
		switch {
		case o.positional && was:
			positional += " <" + o.value + ">"
		case o.positional:
			positional += " " + o.label()
		case was || o.required:
			line += " " + o.label()
		}
	}
	return line + positional
}

func (s *spec) help(path []string) string {
	var out strings.Builder
	fmt.Fprintf(&out, "%s\n\nUsage: %s\n", s.about, s.usage(path, nil))
	if s == helpCommand {
		table(&out, "Arguments", [][2]string{{"[COMMAND]...", "Print help for the subcommand(s)"}})
		return out.String()
	}
	var commands, arguments, options [][2]string
	for _, sub := range s.subs {
		commands = append(commands, [2]string{sub.name, sub.about})
	}
	if len(s.subs) > 0 {
		commands = append(commands, [2]string{helpCommand.name, helpCommand.about})
	}
	for _, o := range s.options {
		if o.positional {
			arguments = append(arguments, [2]string{o.label(), o.about})
		} else {
			options = append(options, [2]string{"    " + o.label(), o.about})
		}
	}
	options = append(options, [2]string{"-h, --help", "Print help"})
	if s == root {
		options = append(options, [2]string{"-V, --version", "Print version"})
	}
	table(&out, "Commands", commands)
	table(&out, "Arguments", arguments)
	table(&out, "Options", options)
	return shownDefaults(out.String())
}

func table(out *strings.Builder, title string, rows [][2]string) {
	if len(rows) == 0 {
		return
	}
	width := 0
	for _, row := range rows {
		width = max(width, len(row[0]))
	}
	fmt.Fprintf(out, "\n%s:\n", title)
	for _, row := range rows {
		fmt.Fprintf(out, "  %-*s  %s\n", width, row[0], row[1])
	}
}
