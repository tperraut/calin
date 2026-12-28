package main

import (
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func TestServeIsTheDefaultCommand(t *testing.T) {
	for _, args := range [][]string{nil, {"serve"}, {"--"}, {"serve", "--"}} {
		got, stop := parse(args)
		if stop != nil || got.command != serveCommand || len(got.values) != 0 {
			t.Errorf("%q: %+v %+v", args, got, stop)
		}
	}
}

func TestValuesAreReadInBothSpellings(t *testing.T) {
	for _, args := range [][]string{
		{"serve", "--bind", "[::1]:9", "--home", "/tmp/x"},
		{"serve", "--home=/tmp/x", "--bind=[::1]:9"},
	} {
		got, stop := parse(args)
		if stop != nil || got.one("bind") != "[::1]:9" || got.one("home") != "/tmp/x" {
			t.Errorf("%q: %+v %+v", args, got, stop)
		}
	}
	got, stop := parse([]string{"server", "install", "--domain=d", "--issuer", "-", "--client-id=", "--allow", "a", "--allow=-b", "--repos-dir", "x", "--repos-dir", "y"})
	if stop != nil {
		t.Fatal(stop.stderr)
	}
	if got.one("issuer") != "-" || !slices.Equal(got.values["allow"], []string{"a", "-b"}) || !slices.Equal(got.values["repos-dir"], []string{"x", "y"}) {
		t.Errorf("%+v", got)
	}
	got, stop = parse([]string{"home", "init", "--scan", "s", "--", "-dir"})
	if stop != nil || got.one("DIR") != "-dir" {
		t.Errorf("%+v %+v", got, stop)
	}
}

func TestWhatClapRefusesIsRefused(t *testing.T) {
	cases := []struct {
		args []string
		says string
	}{
		{[]string{"--nope"}, "unexpected argument '--nope' found"},
		{[]string{"nope"}, "unrecognized subcommand 'nope'"},
		{[]string{"--bind", "x"}, "unexpected argument '--bind' found"},
		{[]string{"-x"}, "unexpected argument '-x' found"},
		{[]string{"--", "serve"}, "unexpected argument 'serve' found"},
		{[]string{"serve", "extra"}, "unexpected argument 'extra' found"},
		{[]string{"serve", "--version"}, "unexpected argument '--version' found"},
		{[]string{"serve", "--", "--bind"}, "unexpected argument '--bind' found"},
		{[]string{"serve", "--bind"}, "a value is required for '--bind <ADDR:PORT>' but none was supplied"},
		{[]string{"serve", "--bind", "--home"}, "a value is required for '--bind <ADDR:PORT>' but none was supplied"},
		{[]string{"serve", "--bind", "-x"}, "unexpected argument '-x' found"},
		{[]string{"serve", "--home="}, "a value is required for '--home <DIR>' but none was supplied"},
		{[]string{"serve", "--home", ""}, "a value is required for '--home <DIR>' but none was supplied"},
		{[]string{"serve", "--bind=a", "--bind", "b"}, "the argument '--bind <ADDR:PORT>' cannot be used multiple times"},
		{[]string{"serve", "--bind", "\xff"}, "invalid UTF-8 was detected"},
		{[]string{"home", "init", "a", "b"}, "unexpected argument 'b' found"},
		{[]string{"home", "init", ""}, "a value is required for '[DIR]' but none was supplied"},
		{[]string{"server", "uninstall", "--port", "70000"}, "invalid value '70000' for '--port <PORT>': 70000 is not in 0..=65535"},
		{[]string{"server", "uninstall", "--port", "x"}, "invalid value 'x' for '--port <PORT>': invalid digit found in string"},
		{[]string{"server", "uninstall", "--port="}, "invalid value '' for '--port <PORT>': cannot parse integer from empty string"},
		{[]string{"server", "check"}, "the following required arguments were not provided:\n  --domain <HOST>\n  --issuer <URL>"},
		{[]string{"server", "install", "--domain", "d"}, "  --issuer <URL>\n  --client-id <ID>\n  --allow <IDENTITY>"},
		{[]string{"import"}, "the following required arguments were not provided:\n  --from <DIR>"},
		{[]string{"import", "--from", "a", "--overwrite-settings=yes"}, "unexpected value 'yes' for '--overwrite-settings' found; no more were expected"},
		{[]string{"import", "--from", "a", "--overwrite-settings", "--overwrite-settings"}, "the argument '--overwrite-settings' cannot be used multiple times"},
	}
	for _, c := range cases {
		_, stop := parse(c.args)
		if stop == nil || stop.code != 2 || stop.stdout != "" || !strings.HasPrefix(stop.stderr, "error: ") {
			t.Errorf("%q: %+v", c.args, stop)
			continue
		}
		contains(t, stop.stderr, c.says, "For more information, try '--help'.")
	}
}

func TestHelpAndVersion(t *testing.T) {
	environment(t)
	for _, args := range [][]string{{"-h"}, {"--help"}, {"help"}, {"-hV"}} {
		got := command(t, args...)
		if got.code != 0 || got.stderr != "" {
			t.Errorf("%q: %+v", args, got)
		}
		contains(t, got.stdout, "A self-hosted orchestrator for coding agents", "Usage: calin [COMMAND]", "serve", "server", "home", "import", "help", "--version")
	}
	for _, args := range [][]string{{"serve", "--help"}, {"help", "serve"}, {"serve", "--bind", "x", "-h", "--nope"}} {
		contains(t, command(t, args...).stdout, "Run the server (the default when no command is given)",
			"--bind <ADDR:PORT>", "Address and port to listen on; loopback only (a reverse proxy makes it public)",
			"[default: 127.0.0.1:4680]", "--home <DIR>", "Data directory [default: $CALIN_HOME, else ~/.calin]")
	}
	for _, args := range [][]string{{"server"}, {"home"}} {
		got := command(t, args...)
		if got.code != 2 || got.stdout != "" {
			t.Errorf("%q: %+v", args, got)
		}
		contains(t, got.stderr, "Usage: calin "+args[0]+" <COMMAND>")
	}
	for _, args := range [][]string{{"-V"}, {"--version"}, {"-Vh", "serve"}} {
		if got := command(t, args...); got.code != 0 || got.stdout != "calin "+version+"\n" {
			t.Errorf("%q: %+v", args, got)
		}
	}
	manifest, err := os.ReadFile("../../../Cargo.toml")
	must(t, err)
	if found := regexp.MustCompile(`(?m)^version = "(.*)"`).FindSubmatch(manifest); found == nil || string(found[1]) != version {
		t.Errorf("the version is %q, Cargo.toml says %q", version, found)
	}
}

func TestEveryOptionIsInItsHelp(t *testing.T) {
	var walk func(path []string, c *spec)
	walk = func(path []string, c *spec) {
		help := c.help(path)
		for _, o := range c.options {
			contains(t, help, o.label(), o.about)
		}
		for _, sub := range c.subs {
			walk(append(slices.Clone(path), sub.name), sub)
		}
	}
	walk([]string{"calin"}, root)
}
