package repos

import (
	"encoding/json/v2"
	"os"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
)

const script = "{\"scripts\":{\"test\":\"vitest\"}}"

func uncomment(s string) string {
	return strings.NewReplacer("\n    # setup:", "\n    setup:", "\n    # checks:", "\n    checks:", "\n# sets:", "\nsets:", "\n#   main:", "\n  main:").Replace(s)
}
func TestInitScan(t *testing.T) {
	r := t.TempDir()
	code, more := r+"/code", r+"/more"
	for dir, url := range map[string]string{code + "/api": "git@github.com:you/api.git", code + "/web": "https://user:secret@github.com/you/web.git", code + "/.hidden": "git@github.com:you/hidden.git", code + "/group/deep": "git@github.com:you/deep.git", more + "/api": "git@gitlab.com:else/api.git"} {
		repo(t, dir, url)
	}
	repo(t, code+"/notes")
	repo(t, more+"/lonely")
	write(t, code+"/plain-folder/file", "")
	write(t, code+"/file.txt", "not a folder\n")
	home := code + "/home"
	must(t, os.Mkdir(home, 0700))
	before := snapshot(t, r)
	report := initAt(t, home, code, more, code)
	src := read(t, home+"/"+HomeFilePath)
	got := parse(t, src)
	want := []Declared{{Name: "api", URL: new("git@github.com:you/api.git")}, {Name: "notes"}, {Name: "web", URL: new("https://github.com/you/web.git")}, {Name: "api-2", URL: new("git@gitlab.com:else/api.git")}, {Name: "lonely"}}
	if !reflect.DeepEqual(got.Repos, want) || len(report.Repos) != len(want) || !slices.Equal(report.ScanRoots, []string{code, more}) {
		t.Fatal(got, report)
	}
	for i, v := range want {
		if report.Repos[i].Name != v.Name {
			t.Fatal(report.Repos)
		}
	}
	if strings.Contains(src, "secret") || !strings.Contains(src, "renamed because an earlier repo is named api") || !strings.Contains(src, "No origin remote: found by its folder name") || len(parse(t, uncomment(src)).Sets) != 1 {
		t.Fatal(src)
	}
	after := snapshot(t, r)
	for p := range after {
		if strings.HasPrefix(p, home+"/") {
			delete(after, p)
		}
	}
	if !reflect.DeepEqual(before, after) {
		t.Fatal("scan changed another checkout")
	}
	s := Summary(report, "http://127.0.0.1:4680")
	if !strings.Contains(s, ".calin/repos.yaml (5 repos)") || !strings.Contains(s, "-d '{\"home_repo\":\""+home+"\",\"scan_roots\":[\""+code+"\",\""+more+"\"]}'") {
		t.Fatal(s)
	}
}
func TestGuesses(t *testing.T) {
	code := t.TempDir()
	rust := repo(t, code+"/rust", "git@github.com:you/rust.git")
	web := repo(t, code+"/web", "git@github.com:you/web.git")
	write(t, rust+"/Cargo.toml", "[package]\n")
	write(t, web+"/package.json", script)
	write(t, web+"/bun.lock", "")
	repo(t, code+"/bare")
	r := initAt(t, t.TempDir()+"/home", code)
	src := read(t, r.Root+"/"+HomeFilePath)
	if !strings.Contains(src, "    # Guessed from Cargo.toml:\n    # setup: \"cargo fetch\"\n    # checks: [\"cargo test\"]\n") {
		t.Fatal(src)
	}
	want := []Declared{{Name: "bare"}, {Name: "rust", URL: new("git@github.com:you/rust.git"), Setup: new("cargo fetch"), Checks: []string{"cargo test"}}, {Name: "web", URL: new("git@github.com:you/web.git"), Setup: new("bun install"), Checks: []string{"bun run test"}}}
	if got := parse(t, uncomment(src)).Repos; !reflect.DeepEqual(got, want) {
		t.Fatal(got)
	}
}
func TestProjectKinds(t *testing.T) {
	dir := t.TempDir()
	write(t, dir+"/package.json", `{"Scripts":{"Test":"test"}}`)
	if g := GuessCommands(dir); len(g.Checks) != 0 {
		t.Error(g)
	}
	with := func(files ...string) Guess {
		dir := t.TempDir()
		for i := 0; i < len(files); i += 2 {
			write(t, dir+"/"+files[i], files[i+1])
		}
		return GuessCommands(dir)
	}
	if !reflect.DeepEqual(with(), Guess{}) || !reflect.DeepEqual(with("Cargo.toml", ""), Guess{[]string{"Cargo.toml"}, new("cargo fetch"), []string{"cargo test"}}) {
		t.Fatal()
	}
	for _, r := range [][3]string{{"bun.lockb", "bun install", "bun run test"}, {"bun.lock", "bun install", "bun run test"}, {"pnpm-lock.yaml", "pnpm install", "pnpm test"}, {"yarn.lock", "yarn install", "yarn test"}, {"package-lock.json", "npm ci", "npm test"}} {
		if g := with("package.json", script, r[0], ""); *g.Setup != r[1] || !slices.Equal(g.Checks, []string{r[2]}) {
			t.Error(r, g)
		}
	}
	for _, r := range []struct {
		want  string
		files []string
	}{
		{"npm test", []string{"package.json", script}}, {"", []string{"package.json", "{\"scripts\":{\"build\":\"tsc\"}}"}}, {"", []string{"package.json", "{\"scripts\":{\"test\":\"echo no test specified\"}}"}}, {"", []string{"package.json", "{ bad"}},
		{"pytest", []string{"pyproject.toml", ""}}, {"pytest", []string{"pytest.ini", ""}}, {"pytest", []string{"pytest.ini", "", "pyproject.toml", ""}}, {"go test ./...", []string{"go.mod", ""}}, {"cargo test,go test ./...", []string{"Cargo.toml", "", "go.mod", ""}},
		{"make check", []string{"Makefile", "all: build\ncheck: lint test\n\t$(MAKE) x\ntest:\n\tcargo test\n"}}, {"make test", []string{"Makefile", "build test: x\n"}}, {"", []string{"Makefile", "check := yes\n\tcheck: x\n# check: y\nall:\n"}},
	} {
		if g := with(r.files...); strings.Join(g.Checks, ",") != r.want {
			t.Error(r, g)
		}
	}
	if with("pytest.ini", "").Setup != nil || !reflect.DeepEqual(with("Makefile", "check:\n", "Cargo.toml", ""), Guess{[]string{"Makefile", "Cargo.toml"}, new("cargo fetch"), []string{"make check"}}) {
		t.Fatal()
	}
}
func TestSecrets(t *testing.T) {
	for s, want := range map[string]string{"git@github.com:you/api.git": "git@github.com:you/api.git", "https://github.com/you/api": "https://github.com/you/api", "https://user:token@github.com/you/api.git": "https://github.com/you/api.git", "https://token@github.com/you/api": "https://github.com/you/api", "ssh://git@host:22/you/api.git": "ssh://git@host:22/you/api.git", "ssh://git:pw@host/you/api.git": "ssh://host/you/api.git", "/srv/git/api.git": "/srv/git/api.git", " https://h/x \n": "https://h/x"} {
		if WithoutSecret(s) != want {
			t.Error(s)
		}
	}
	for _, s := range []string{"api", "web-app", "a_b.c", "x1"} {
		if Scalar(s) != s {
			t.Error(s)
		}
	}
	for _, s := range []string{"yes", "No", "true", "null", "1api", "a b", "a:b", "#x", "", "é"} {
		var got string
		if v := Scalar(s); !strings.HasPrefix(v, "\"") || json.Unmarshal([]byte(v), &got) != nil || got != s {
			t.Error(s, v)
		}
	}
}
func TestUnusual(t *testing.T) {
	code := t.TempDir()
	repo(t, code+"/on")
	repo(t, code+"/my repo: v2", "git@h:x/y.git")
	r := initAt(t, t.TempDir()+"/home", code)
	if got := parse(t, read(t, r.Root+"/"+HomeFilePath)).Repos; len(got) != 2 || got[0].Name != "my repo: v2" || got[1].Name != "on" {
		t.Fatal(got)
	}
}
func TestNotes(t *testing.T) {
	code := t.TempDir()
	repo(t, code+"/api")
	write(t, code+"/broken/.git", "gitdir: /nowhere\n")
	count := 1
	if runtime.GOOS != "darwin" {
		must(t, os.Mkdir(code+"/bad\xff", 0700))
		count++
	}
	v, notes, e := Scan(t.Context(), []string{code}, "")
	must(t, e)
	if len(v) != 1 || v[0].Name != "api" || len(notes) != count || strings.Contains(strings.Join(notes, " "), "its name is not valid UTF-8") != (count > 1) || !strings.Contains(strings.Join(notes, " "), "skipped "+code+"/broken: ") {
		t.Fatal(v, notes)
	}
}
func found(name string) Found { return Found{Name: name, Path: "/code/" + name} }
func TestRendered(t *testing.T) {
	if !strings.Contains(Render(nil, []string{"/code", "/more"}), "#\n# No git clone was found directly under /code, /more.\n") {
		t.Fatal()
	}
	a, b, c := found("api"), found("api-2"), found("web")
	a.URL = new("git@example.com:you/api.git")
	a.Guess = Guess{[]string{"Cargo.toml"}, new("cargo fetch"), []string{"cargo test"}}
	b.RenamedFrom = new("api")
	b.Guess = Guess{From: []string{"pytest.ini"}, Checks: []string{"pytest"}}
	c.Guess = Guess{From: []string{"go.mod"}, Setup: new("go mod download")}
	_, body, _ := strings.Cut(Render([]Found{a, b, c, found("docs")}, []string{"/code"}), "\nrepos:\n")
	if body != golden(t, "  api:\n    url: \"git@example.com:you/api.git\"") {
		t.Fatal(body)
	}
}
func golden(t *testing.T, start string) string {
	t.Helper()
	src := read(t, rustHome+"tests.rs")
	_, tail, ok := strings.Cut(src, "r#\""+start)
	if !ok {
		t.Fatal(start)
	}
	body, _, ok := strings.Cut(tail, "\"#")
	if !ok {
		t.Fatal()
	}
	return start + body
}
func TestSmallFiles(t *testing.T) {
	r := t.TempDir()
	must(t, os.Symlink("/dev/zero", r+"/Makefile"))
	write(t, r+"/package.json", strings.Repeat(" ", 300*1024)+"{}")
	if g := GuessCommands(r); !reflect.DeepEqual(g, Guess{}) {
		t.Fatal(g)
	}
}
