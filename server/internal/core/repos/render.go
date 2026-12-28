package repos

import (
	"calin/internal/core"
	"calin/internal/text"
	"encoding/json/v2"
	"fmt"
	"regexp"
	"strings"
	"unicode"
)

func comment(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == '\u2028' || r == '\u2029' {
			return '?'
		}
		return r
	}, text.Lossy([]byte(s)))
}

var simple = regexp.MustCompile("^[A-Za-z][A-Za-z0-9._-]*$")

func Scalar(s string) string {
	switch core.LowerASCII(s) {
	case "true", "false", "null", "yes", "no", "on", "off", "y", "n":
	default:
		if simple.MatchString(s) {
			return s
		}
	}
	return quoted(s)
}
func quoted(s string) string {
	raw, err := json.Marshal(s)
	if err != nil {
		return text.Quote(s)
	}
	return string(raw)
}
func list(items []string, format func(string) string) string {
	parts := make([]string, len(items))
	for i, v := range items {
		parts[i] = format(v)
	}
	return strings.Join(parts, ", ")
}
func Render(found []Found, roots []string) string {
	var b strings.Builder
	b.WriteString(template("header.txt"))
	if len(found) == 0 {
		if len(roots) > 0 {
			fmt.Fprintf(&b, "#\n# No git clone was found directly under %s.\n", list(roots, comment))
		}
		b.WriteString("\nrepos:\n  # api:\n  #   url: \"git@github.com:you/api.git\"\n  #   setup: \"cargo fetch\"\n  #   checks: [\"cargo test\"]\n  # web: { url: \"git@github.com:you/web.git\", checks: [\"bun run check\"] }\n\n# Named sets attach several repos in one step:\n# sets:\n#   storefront: [api, web]\n")
		return b.String()
	}
	fmt.Fprintf(&b, "#\n# Written by `calin home init` from the clones under %s.\n# The setup and checks lines are guesses from the files at each repo's\n# root, left commented out: check them, then uncomment what you want.\n\nrepos:\n", list(roots, comment))
	b.WriteString(entries(found, "  "))
	var names []string
	for _, v := range found[:min(3, len(found))] {
		names = append(names, Scalar(v.Name))
	}
	fmt.Fprintf(&b, "\n# Named sets attach several repos in one step:\n# sets:\n#   main: [%s]\n", strings.Join(names, ", "))
	return b.String()
}
func entries(repos []Found, indent string) string {
	var b strings.Builder
	line := func(s string) { b.WriteString(indent + indent + s + "\n") }
	for _, v := range repos {
		b.WriteString(indent + Scalar(v.Name) + ":\n")
		if v.RenamedFrom != nil {
			line("# " + comment(v.Path) + ": renamed because an earlier repo is named " + comment(*v.RenamedFrom) + ".")
		}
		switch {
		case v.URL != nil:
			line("url: " + quoted(*v.URL))
		case v.RenamedFrom == nil:
			line("# No origin remote: found by its folder name under a scan root.")
			line("# Add `url:` to find it by its remote instead.")
		default:
			line("# It has no origin remote either, and a repo without `url:` is found")
			line("# by a folder of its own name: add a `url:` or rename the folder.")
		}
		g := v.Guess
		if len(g.From) == 0 {
			continue
		}
		line("# Guessed from " + strings.Join(g.From, ", ") + ":")
		if g.Setup != nil {
			line("# setup: " + quoted(*g.Setup))
		}
		if len(g.Checks) > 0 {
			line("# checks: [" + list(g.Checks, quoted) + "]")
		}
	}
	return b.String()
}
