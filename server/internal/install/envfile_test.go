package install

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

var hostile = []string{
	"plain",
	"",
	"with space",
	"  leading and trailing  ",
	"double \"quotes\"",
	"single 'quotes'",
	"both ' and \"",
	"# not a comment",
	"; not a comment either",
	"dollar $HOME and ${HOME}",
	"$",
	"back\\slash",
	"trailing backslash\\",
	"\\\\double",
	"\\n is not a newline",
	"back`tick`",
	"tab\tinside",
	"equals=in=value",
	"a@example.com,sub:auth0|123",
	"unicode é ✓",
	"p@ss w0rd \"$'\\#",
	"'",
}

func TestHostile(t *testing.T) {
	for _, v := range hostile {
		line := assignment("CALIN_TEST", v)
		for _, s := range []string{line, line + "\n", "# header\nA=1\n" + line + "\nB=\"2\"\n"} {
			pairs, err := ParseEnvFile(s)
			check(t, err)
			equal(t, slices.Contains(pairs, Pair{"CALIN_TEST", v}), true)
			if strings.HasPrefix(s, "#") {
				equal(t, pairs[1], Pair{"CALIN_TEST", v})
				equal(t, pairs[2].Value, "2")
			} else {
				equal(t, len(pairs), 1)
			}
		}
	}
}
func TestOneLine(t *testing.T) {
	for _, v := range hostile {
		equal(t, strings.Contains(assignment("K", v), "\n"), false)
	}
}
func TestSystemdSyntax(t *testing.T) {
	pairs, err := ParseEnvFile(`# comment \
continued comment
; another comment
  INDENTED = spaced value` + "   " + `
SINGLE='a "b" \c'
DOUBLE="a \x \$ \\"
CONCAT='a'"b"c
ESCAPED=a\ \#b\\
EMPTY=
REPEATED=1
REPEATED=2
`)
	check(t, err)
	equal(t, slices.Equal(pairs, []Pair{{"INDENTED", "spaced value"}, {"SINGLE", `a "b" \c`}, {"DOUBLE", `a \x $ \`}, {"CONCAT", "abc"}, {"ESCAPED", `a #b\`}, {"EMPTY", ""}, {"REPEATED", "2"}}), true)
}
func TestEscapes(t *testing.T) {
	pairs, err := ParseEnvFile("LEADING=\\ x\nCONTINUED=a\\\nb\nQUOTED=\"a\\\nb\"\nCRLF=1\r\nTRIMMED=x \t\n# comment ending in an escaped line break \\\nSTILL=comment\nESCAPED_AT_END=y\\")
	check(t, err)
	equal(t, slices.Equal(pairs, []Pair{{"LEADING", " x"}, {"CONTINUED", "ab"}, {"QUOTED", "ab"}, {"CRLF", "1"}, {"TRIMMED", "x"}, {"ESCAPED_AT_END", "y"}}), true)
	pairs, err = ParseEnvFile("# only \\")
	check(t, err)
	equal(t, len(pairs), 0)
	pairs, err = ParseEnvFile("A=\"x\" \t'y'")
	check(t, err)
	equal(t, pairs[0].Value, "xy")
}
func TestBroken(t *testing.T) {
	for s, line := range map[string]int{"A=1\nB=\"secret\n": 2, "A=1\nnot an assignment\n": 2, "1A=x\n": 1, "A=1\nB='x": 2, "A=1\nB": 2, "A=1\r\nB\r\n": 2, "A=1\nB C=x\n": 2, "A=1\nB=\"x\\": 2} {
		_, err := ParseEnvFile(s)
		e, ok := errors.AsType[*EnvParseError](err)
		equal(t, ok, true)
		equal(t, e.Line, line)
		equal(t, strings.Contains(err.Error(), "secret"), false)
	}
}
