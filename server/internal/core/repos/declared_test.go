package repos

import (
	"reflect"
	"strings"
	"testing"
)

func parse(t *testing.T, src string) HomeFile {
	t.Helper()
	v, e := Parse(src)
	if e != nil {
		t.Fatal(e)
	}
	return v
}
func TestClean(t *testing.T) {
	v := parse(t, "repos:\n  web:\n    clean: \"rm -rf .next\"\n  api: {clean: \"  \"}\n")
	if *v.Repos[0].Clean != "rm -rf .next" || v.Repos[1].Clean != nil {
		t.Fatal(v)
	}
}
func TestFull(t *testing.T) {
	got := parse(t, "repos:\n  web: { url: https://github.com/you/web.git }\n  api: { url: git@github.com:you/api.git, checks: [\"cargo test\", \"cargo clippy\"], setup: \"cargo fetch\" }\n  docs: {}\nsets:\n  storefront: [web, api]\n  everything: [api, web, docs, gone]\n")
	want := HomeFile{Repos: []Declared{{Name: "web", URL: new("https://github.com/you/web.git")}, {Name: "api", URL: new("git@github.com:you/api.git"), Checks: []string{"cargo test", "cargo clippy"}, Setup: new("cargo fetch")}, {Name: "docs"}}, Sets: []Set{{"storefront", []string{"web", "api"}}, {"everything", []string{"api", "web", "docs", "gone"}}}}
	if !reflect.DeepEqual(got, want) {
		t.Fatal(got)
	}
}
func TestMinimal(t *testing.T) {
	for _, s := range []string{"", "\n", "# nothing yet\n", "repos:\n", "repos: {}\nsets:\n", "{}"} {
		if v := parse(t, s); !reflect.DeepEqual(v, HomeFile{}) {
			t.Fatal(v)
		}
	}
	v := parse(t, "repos:\n  api:\n    url: /srv/git/api\n    checks: make test\n  docs:\n")
	if !reflect.DeepEqual(v, HomeFile{Repos: []Declared{{Name: "api", URL: new("/srv/git/api"), Checks: []string{"make test"}}, {Name: "docs"}}}) {
		t.Fatal(v)
	}
	v = parse(t, "sets:\n  pair: [a, b]\n  none:\n")
	if !reflect.DeepEqual(v.Sets, []Set{{"pair", []string{"a", "b"}}, {"none", nil}}) {
		t.Fatal(v)
	}
}
func TestUnknown(t *testing.T) {
	v := parse(t, "version: 2\nrepos:\n  api: { url: \"  \", setup: \"\", checks: [\"\", \"cargo test\"], owner: platform, tier: 1 }\nworkflows: { nightly: {} }\n")
	if !reflect.DeepEqual(v, HomeFile{Repos: []Declared{{Name: "api", Checks: []string{"cargo test"}}}}) {
		t.Fatal(v)
	}
}
func TestSkipped(t *testing.T) {
	v := parse(t, "repos:\n  a/b: {}\n  \"..\": {}\n  ok: {}\n")
	if len(v.Skipped) != 2 || !strings.Contains(v.Skipped[0], "a/b") || !reflect.DeepEqual(v.Repos, []Declared{{Name: "ok"}}) {
		t.Fatal(v)
	}
	v = parse(t, "repos:\n  ok: {}\n  ok: {url: x}\nsets:\n  pair: [a]\n  pair: [b]\n")
	if !reflect.DeepEqual(v, HomeFile{Repos: []Declared{{Name: "ok"}}, Skipped: []string{"repo ok is declared twice"}, Sets: []Set{{"pair", []string{"a"}}}}) {
		t.Fatal(v)
	}
}
func TestInvalid(t *testing.T) {
	for _, s := range []string{"repos: [api, web]", "repos:\n  api: just a string\n", "repos:\n  api: { url: [1, 2] }\n", "repos: {api: {url: x}", "- a\n- b\n", "sets:\n  pair: { a: 1 }\n", "\tnot yaml: [", "repos: {}\n---\nsets: {}"} {
		if _, e := Parse(s); e == nil || e.Error() == "" || strings.Contains(e.Error(), "\n") {
			t.Fatal(s, e)
		}
	}
}
func TestDeclarationErrorsMatchRust(t *testing.T) {
	for src, want := range map[string]string{
		"repos: [api, web]":                "repos: invalid type: sequence, expected a mapping of names at line 1 column 8",
		"repos:\n  api: just a string\n":   `repos.api: invalid type: string "just a string", expected struct RawRepo at line 2 column 8`,
		"repos:\n  api: { url: [1, 2] }\n": "repos.api.url: invalid type: sequence, expected a string at line 2 column 15",
		"repos: {api: {url: x}":            "did not find expected ',' or '}' at line 2 column 1, while parsing a flow mapping at line 1 column 8",
		"- a\n- b\n":                       "invalid type: sequence, expected struct RawFile",
		"sets:\n  pair: { a: 1 }\n":        "sets.pair: invalid type: map, expected a sequence at line 2 column 9",
		"\tnot yaml: [":                    "found character that cannot start any token, while scanning for the next token",
		"repos: {}\n---\nsets: {}":         "deserializing from YAML containing more than one document is not supported",
		"repos: {a: {setup: a, setup: b}}": "repos.a: duplicate field `setup` at line 1 column 12",
		"repos: {}\nrepos: {}":             "duplicate field `repos`",
		"sets: {a: [x,{}]}":                "sets.a[1]: invalid type: map, expected a string at line 1 column 14",
	} {
		if _, err := Parse(src); err == nil || err.Error() != want {
			t.Errorf("%q gave %v, want %s", src, err, want)
		}
	}
}

func TestChecksRequireStrings(t *testing.T) {
	for _, v := range []string{"[1]", "false", "[null]", "[test, true]", "[[1]]", "{}"} {
		if _, err := Parse("repos: {a: {checks: " + v + "}}"); err == nil || err.Error() != "repos.a: data did not match any variant of untagged enum Checks at line 1 column 12" {
			t.Errorf("%q gave %v", v, err)
		}
	}
	if got := parse(t, "repos: {a: {checks: [yes, 2026-01-03, '1', 010, 1_000]}}").Repos[0].Checks; !reflect.DeepEqual(got, []string{"yes", "2026-01-03", "1", "010", "1_000"}) {
		t.Fatal(got)
	}
}
func TestRemote(t *testing.T) {
	for _, s := range []string{"git@github.com:you/api.git", "git@github.com:you/api", "ssh://git@github.com/you/api", "ssh://git@github.com/you/api.git", "ssh://git@github.com:22/you/api.git", "https://github.com/you/api", "https://github.com/you/api.git", "https://github.com/you/api/", "https://github.com/you/api.git/", "https://GitHub.COM/you/api", "https://user:token@github.com/you/api.git", "http://github.com/you/api", "git://github.com/you/api.git", "github.com:you/api.git", "  https://github.com/you/api.git\n"} {
		if URLKey(s) != "github.com/you/api" {
			t.Error(s)
		}
	}
}
func TestDifferent(t *testing.T) {
	for _, s := range []string{"git@github.com:You/api.git", "git@github.com:you/API.git", "git@github.com:you/api2.git", "git@github.com:you/ap", "git@github.com:other/api.git", "git@gitlab.com:you/api.git", "https://github.com.example/you/api", "https://github.com/you/api/extra", "/you/api", "", "https://gİthub.com/you/api"} {
		if URLKey(s) == URLKey("git@github.com:you/api.git") {
			t.Error(s)
		}
	}
	for s, want := range map[string]string{"git@host:group/sub/name.git": "host/group/sub/name", "ssh://git@[::1]:2222/you/api.git": "[::1]/you/api", "https://host": "host/"} {
		if URLKey(s) != want {
			t.Error(s)
		}
	}
}
func TestLocal(t *testing.T) {
	for _, s := range []string{"/srv/git/api.git", "/srv/git/api", "/srv/git/api/", "file:///srv/git/api.git", "file:///srv/git/api", "file://localhost/srv/git/api/"} {
		if URLKey(s) != "local:/srv/git/api" {
			t.Error(s)
		}
	}
	if URLKey("/srv/git/api") == URLKey("/srv/git/web") || URLKey("./odd:name") != "local:./odd:name" || URLKey("dir/odd:name") != "local:dir/odd:name" || URLKey("nonsense") != URLKey(" nonsense ") {
		t.Fatal()
	}
}

func TestVersionDirectiveAndMergeSignAreRead(t *testing.T) {
	want := HomeFile{Repos: []Declared{{Name: "api", Checks: []string{"<<", "x"}}}}
	for _, head := range []string{"", "%YAML 1.2\n---\n"} {
		got, err := Parse(head + "repos:\n  api:\n    checks: [<<, x]\n")
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("%q: got %v, %v", head, got, err)
		}
	}
	if _, err := Parse("%YAML 1.2\n---\nrepos:\n  api: {}\n"); err != nil {
		t.Error(err)
	}
}

func TestCommentAfterMapping(t *testing.T) {
	f, err := Parse("repos:\r\n  café: {}# c\r\n  web: {setup: 'echo {}#'}# text\r\n")
	if err != nil || len(f.Repos) != 2 || *f.Repos[1].Setup != "echo {}#" {
		t.Fatal(f, err)
	}
}
