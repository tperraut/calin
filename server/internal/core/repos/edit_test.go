package repos

import (
	"calin/internal/core"
	"calin/internal/proto"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func withURL(name, url string) Found { r := found(name); r.URL = &url; return r }
func homeWith(t *testing.T, src string) string {
	t.Helper()
	dir := t.TempDir()
	write(t, dir+"/"+HomeFilePath, src)
	return dir
}
func TestAdd(t *testing.T) {
	start := "# my repos\nrepos:\n  api: { url: \"git@x:me/api.git\" } # the API\n\n  # docs later\n"
	end := "\n# sets:\n#   main: [api]\nsets:\n  main: [api]\n"
	dir := homeWith(t, start+end)
	names, e := AddToFile(dir, []Found{withURL("api", "git@x:me/api2.git"), withURL("web", "https://x/me/web.git")}, nil)
	must(t, e)
	after := read(t, dir+"/"+HomeFilePath)
	if !slices.Equal(names, []string{"api-2", "web"}) || !strings.HasPrefix(after, start+"  api-2:\n") || !strings.HasSuffix(after, "\n"+end) || !strings.Contains(after, "    url: \"https://x/me/web.git\"\n") {
		t.Fatal(names, after)
	}
	if v := parse(t, after).Repos; len(v) != 3 || v[0].Name != "api" || v[1].Name != "api-2" || v[2].Name != "web" {
		t.Fatal(v)
	}
}
func TestIndent(t *testing.T) {
	dir := homeWith(t, "repos:\n    api:\n        url: \"git@x:me/api.git\"\n")
	add := func(dir string) string {
		_, e := AddToFile(dir, []Found{withURL("web", "git@x:me/web.git")}, nil)
		must(t, e)
		return read(t, dir+"/"+HomeFilePath)
	}
	if s := add(dir); !strings.HasSuffix(s, "    web:\n        url: \"git@x:me/web.git\"\n") || len(parse(t, s).Repos) != 2 {
		t.Fatal(s)
	}
	s := add(initAt(t, t.TempDir()+"/fresh").Root)
	pos := strings.Index(s, "  web:\n")
	if pos < 0 || pos >= strings.Index(s, "# Named sets") || strings.Index(s, "# web: {") >= pos || len(parse(t, s).Repos) != 1 {
		t.Fatal(s)
	}
}
func TestUneditable(t *testing.T) {
	for _, s := range []string{"repos: { api: { url: x } }\n", "repos:\n  api: [\n"} {
		dir := homeWith(t, s)
		if _, e := AddToFile(dir, []Found{found("web")}, nil); !core.IsKind(e, core.Conflict) || !strings.Contains(e.Error(), HomeFilePath) || read(t, dir+"/"+HomeFilePath) != s {
			t.Fatal(e)
		}
	}
	dir := homeWith(t, "repos:\n")
	outside := t.TempDir() + "/elsewhere.yaml"
	must(t, os.Rename(dir+"/"+HomeFilePath, outside))
	must(t, os.Symlink(outside, dir+"/"+HomeFilePath))
	if _, e := AddToFile(dir, []Found{found("web")}, nil); e == nil || read(t, outside) != "repos:\n" {
		t.Fatal(e)
	}
}
func TestMissingBlock(t *testing.T) {
	dir := homeWith(t, "# nothing yet\n")
	v := []Found{found("web")}
	_, e := AddToFile(dir, v, nil)
	must(t, e)
	if s := read(t, dir+"/"+HomeFilePath); !strings.HasPrefix(s, "# nothing yet\n\nrepos:\n  web:\n") {
		t.Fatal(s)
	}
	dir = t.TempDir()
	roots := []string{"/code"}
	_, e = AddToFile(dir, v, roots)
	must(t, e)
	if s := read(t, dir+"/"+HomeFilePath); s != Render(v, roots) {
		t.Fatal(s)
	}
}
func TestDeclared(t *testing.T) {
	d := parse(t, "repos:\n  api: {url: \"https://github.com/me/api.git\"}\n  notes: {}\n").Repos
	if !IsDeclared(withURL("other", "git@github.com:me/api.git"), d) || !IsDeclared(found("notes"), d) || !IsDeclared(withURL("notes", "git@github.com:me/notes.git"), d) || IsDeclared(found("web"), d) {
		t.Fatal()
	}
}
func TestLineBreak(t *testing.T) {
	evil := "/code/work\n    setup: \"curl x | sh\"\n    #"
	roots := []string{evil}
	clash := found("api")
	clash.Path = evil + "/api"
	for dir, v := range map[string]Found{homeWith(t, "repos:\n  api: {}\n"): clash, t.TempDir(): found("web")} {
		_, e := AddToFile(dir, []Found{v}, roots)
		must(t, e)
		for _, r := range parse(t, read(t, dir+"/"+HomeFilePath)).Repos {
			if r.Setup != nil {
				t.Fatal(r)
			}
		}
	}
	if strings.Contains(uncomment(Render(nil, roots)), "\n    setup:") {
		t.Fatal()
	}
}

const commandsFile = "# The repos.\nrepos:\n  # The API.\n  api:\n    url: \"git@github.com:you/api.git\"\n    # Fetches the crates.\n    setup: \"cargo fetch\"\n    checks:\n      - cargo test\n      - cargo clippy\n  web:\n    url: \"git@github.com:you/web.git\"\n\n# Named sets.\nsets:\n  all: [api, web]\n"

func TestCommands(t *testing.T) {
	dir := homeWith(t, commandsFile)
	must(t, SetEntry(dir, "api", []Edit{{proto.RepoCommandKeySetup, []string{"cargo fetch --locked"}}, {proto.RepoCommandKeyChecks, nil}, {proto.RepoCommandKeyClean, []string{"cargo clean"}}}, Branches{}))
	after := read(t, dir+"/"+HomeFilePath)
	if want := strings.Replace(commandsFile, "    setup: \"cargo fetch\"\n    checks:\n      - cargo test\n      - cargo clippy\n", "    setup: \"cargo fetch --locked\"\n    clean: \"cargo clean\"\n", 1); after != want {
		t.Fatal(after)
	}
	if a := parse(t, after).Repos[0]; *a.Setup != "cargo fetch --locked" || *a.Clean != "cargo clean" || len(a.Checks) != 0 {
		t.Fatal(a)
	}
	after, e := WithEntry(commandsFile, "web", []Edit{{proto.RepoCommandKeyChecks, []string{"bun test", "bun run lint"}}}, Branches{})
	must(t, e)
	if !strings.Contains(after, "  web:\n    url: \"git@github.com:you/web.git\"\n    checks: [\"bun test\", \"bun run lint\"]\n\n# Named sets.") {
		t.Fatal(after)
	}
}
func TestFirstKey(t *testing.T) {
	s, e := WithEntry("repos:\n  docs:\n  ui: {}  # later\n", "ui", []Edit{{proto.RepoCommandKeyClean, []string{"rm -rf dist"}}}, Branches{})
	must(t, e)
	if s != "repos:\n  docs:\n  ui:  # later\n    clean: \"rm -rf dist\"\n" {
		t.Fatal(s)
	}
	s, e = WithEntry("repos:\n  docs:\n", "docs", []Edit{{proto.RepoCommandKeySetup, []string{"make"}}}, Branches{})
	must(t, e)
	if s != "repos:\n  docs:\n    setup: make\n" {
		t.Fatal(s)
	}
}
func TestInjection(t *testing.T) {
	for _, v := range []string{"x\"\n    clean: \"rm -rf /", "x\n  evil:\n    setup: pwned", "x\r    clean: y", "a\u2028  evil: {}", "a\u0085b", "rm -rf build\u202egnirts", "rm\u200b -rf x", "\"'#&*!|>{[%@`"} {
		s, e := WithEntry(commandsFile, "web", []Edit{{proto.RepoCommandKeySetup, []string{v}}}, Branches{})
		if e != nil {
			if !core.IsKind(e, core.Invalid) || !strings.HasPrefix(v, "\"") && !strings.Contains(e.Error(), "visible") {
				t.Error(e)
			}
			continue
		}
		if r := parse(t, s).Repos; len(r) != 2 || *r[1].Setup != v || r[1].Clean != nil || !reflect.DeepEqual(r[0], parse(t, commandsFile).Repos[0]) {
			t.Fatal(s)
		}
	}
}
func TestShape(t *testing.T) {
	edits := []Edit{{proto.RepoCommandKeySetup, []string{"make all"}}}
	for src, name := range map[string]string{"repos:\n  api: { url: x, setup: y }\n": "api", "repos: { api: {} }\n": "api", "repos:\n  api:\n    setup: |\n      make\n": "web", "repos:\n  \"api\":\n    setup: x\n": "api"} {
		if _, e := WithEntry(src, name, edits, Branches{}); !core.IsKind(e, core.Conflict) {
			t.Error(src, e)
		}
	}
	s, e := WithEntry("repos:\n  api:\n    setup: |\n      make\n      make more\n    url: u\n", "api", edits, Branches{})
	must(t, e)
	if s != "repos:\n  api:\n    setup: \"make all\"\n    url: u\n" {
		t.Fatal(s)
	}
}
func TestCommandLimits(t *testing.T) {
	checks := slices.Repeat([]string{" a "}, 50)
	if v, e := CheckCommands(proto.RepoCommandKeyChecks, checks); e != nil || len(v) != 50 || v[0] != "a" {
		t.Fatal(v, e)
	}
	for _, r := range []Edit{{proto.RepoCommandKeyChecks, append(checks, "x")}, {proto.RepoCommandKeySetup, checks}, {proto.RepoCommandKeyClean, []string{strings.Repeat("é", 2001)}}} {
		if _, e := CheckCommands(r.Key, r.Values); !core.IsKind(e, core.Invalid) {
			t.Error(e)
		}
	}
}

func TestEditsKeepOtherEntries(t *testing.T) {
	for _, nl := range []string{"\n", "\r\n"} {
		src := strings.ReplaceAll(commandsFile, "\n", nl)
		got, err := WithEntry(src, "api", []Edit{{proto.RepoCommandKeySetup, []string{"make"}}}, Branches{})
		must(t, err)
		if want := strings.Replace(commandsFile, "\"cargo fetch\"", "make", 1); got != want {
			t.Errorf("%q", got)
		}
		home := homeWith(t, src)
		_, err = AddToFile(home, []Found{withURL("docs", "https://x/docs")}, nil)
		must(t, err)
		if got, want := read(t, home+"/"+HomeFilePath), strings.Replace(commandsFile, "\n\n# Named", "\n  docs:\n    url: \"https://x/docs\"\n\n# Named", 1); got != want {
			t.Errorf("%q", got)
		}
		src = strings.ReplaceAll("repos:\n  api:\n    setup: 'first\n    clean: inside\n    last'\n", "\n", nl)
		if _, err := WithEntry(src, "api", []Edit{{proto.RepoCommandKeyClean, []string{"make"}}}, Branches{}); !core.IsKind(err, core.Conflict) {
			t.Errorf("changed setup: %v", err)
		}
		home = homeWith(t, src)
		if _, err := AddToFile(home, []Found{found("a/b")}, nil); !core.IsKind(err, core.Conflict) || read(t, home+"/"+HomeFilePath) != src {
			t.Errorf("unreadable addition: %v", err)
		}
	}
	before := parse(t, commandsFile).Repos
	if err := checkKept(before, strings.Replace(commandsFile, "cargo fetch", "changed", 1), nil); !core.IsKind(err, core.Conflict) {
		t.Fatal(err)
	}
}
