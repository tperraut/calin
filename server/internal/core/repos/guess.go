package repos

import (
	"calin/internal/core"
	"calin/internal/files"
	"calin/internal/git"
	"calin/internal/proto"
	"calin/internal/text"
	"context"
	"encoding/json/v2"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"
)

type Found struct {
	Name, Path       string
	URL, RenamedFrom *string
	Guess            Guess
}
type Guess struct {
	From   []string
	Setup  *string
	Checks []string
}

func Scan(ctx context.Context, roots []string, home string) ([]Found, []string, error) {
	var found []Found
	var notes []string
	known := map[string]bool{home: true}
	names := map[string]bool{}
	for _, root := range roots {
		entries, err := os.ReadDir(root)
		if err != nil {
			return nil, nil, ioSentence(err, "read", root)
		}
		for _, entry := range entries {
			if err := ctx.Err(); err != nil {
				return nil, nil, err
			}
			if !entry.IsDir() {
				continue
			}
			name := entry.Name()
			path := root + "/" + name
			if !utf8.ValidString(name) {
				notes = append(notes, "skipped "+text.Lossy([]byte(path))+": its name is not valid UTF-8")
				continue
			}
			if strings.HasPrefix(name, ".") || !holdsGit(path) {
				continue
			}
			real, err := files.Canonicalize(path)
			if err != nil || known[real] {
				continue
			}
			info, err := git.InspectClone(ctx, real)
			if err != nil {
				notes = append(notes, fmt.Sprintf("skipped %s: %s", real, err))
				continue
			}
			v := Found{Name: name, Path: real, Guess: GuessCommands(real)}
			if info.RemoteURL != nil {
				v.URL = new(WithoutSecret(*info.RemoteURL))
			}
			v.unique(names)
			found = append(found, v)
			known[real] = true
		}
	}
	return found, notes, nil
}
func (v *Found) unique(taken map[string]bool) {
	base := v.Name
	for i := 2; taken[v.Name]; i++ {
		v.Name = fmt.Sprintf("%s-%d", base, i)
		v.RenamedFrom = &base
	}
	taken[v.Name] = true
}
func IsDeclared(v Found, declared []Declared) bool {
	for _, d := range declared {
		if d.URL == nil && filepath.Base(v.Path) == d.Name || d.URL != nil && v.URL != nil && URLKey(*d.URL) == URLKey(*v.URL) {
			return true
		}
	}
	return false
}
func WithoutSecret(url string) string {
	url = strings.TrimSpace(url)
	scheme, rest, ok := strings.Cut(url, "://")
	if !ok {
		return url
	}
	auth, _, _ := strings.Cut(rest, "/")
	i := strings.LastIndexByte(auth, '@')
	if i >= 0 && (core.LowerASCII(scheme) == "http" || core.LowerASCII(scheme) == "https" || strings.Contains(auth[:i], ":")) {
		return scheme + "://" + rest[i+1:]
	}
	return url
}
func small(path string) string {
	const limit = 256 << 10
	meta, err := os.Lstat(path)
	if err != nil || !meta.Mode().IsRegular() || meta.Size() > limit {
		return ""
	}
	f, e := git.OpenNoFollow(path)
	if e != nil {
		return ""
	}
	defer f.Close()
	data, e := io.ReadAll(io.LimitReader(f, limit+1))
	if e != nil || len(data) > limit || !utf8.Valid(data) {
		return ""
	}
	return string(data)
}
func makeTarget(dir string) (string, string) {
	for _, name := range []string{"Makefile", "makefile", "GNUmakefile"} {
		src := small(dir + "/" + name)
		for _, target := range []string{"check", "test"} {
			for line := range strings.Lines(src) {
				if strings.ContainsRune("\t #", rune(line[0])) {
					continue
				}
				names, rest, ok := strings.Cut(line, ":")
				if ok && !strings.HasPrefix(rest, "=") && slices.Contains(strings.Fields(names), target) {
					return name, target
				}
			}
		}
	}
	return "", ""
}
func regular(path string) bool { info, e := os.Stat(path); return e == nil && info.Mode().IsRegular() }
func nodeCommands(dir string) (string, string) {
	data, err := proto.Canonical([]byte(small(dir + "/package.json")))
	if err != nil {
		return "", ""
	}
	var manifest struct {
		Scripts struct {
			Test string `json:"test"`
		} `json:"scripts"`
	}
	if json.Unmarshal(data, &manifest) != nil || strings.TrimSpace(manifest.Scripts.Test) == "" || strings.Contains(manifest.Scripts.Test, "no test specified") {
		return "", ""
	}
	for _, m := range [][3]string{{"bun.lock", "bun install", "bun run test"}, {"bun.lockb", "bun install", "bun run test"}, {"pnpm-lock.yaml", "pnpm install", "pnpm test"}, {"yarn.lock", "yarn install", "yarn test"}, {"package-lock.json", "npm ci", "npm test"}} {
		if regular(dir + "/" + m[0]) {
			return m[1], m[2]
		}
	}
	return "npm install", "npm test"
}
func GuessCommands(dir string) Guess {
	var g Guess
	makefile, target := makeTarget(dir)
	if makefile != "" {
		g.From = []string{makefile}
		g.Checks = []string{"make " + target}
	}
	add := func(name, setup, check string) {
		g.From = append(g.From, name)
		if g.Setup == nil && setup != "" {
			g.Setup = &setup
		}
		if makefile == "" {
			g.Checks = append(g.Checks, check)
		}
	}
	if regular(dir + "/Cargo.toml") {
		add("Cargo.toml", "cargo fetch", "cargo test")
	}
	if setup, check := nodeCommands(dir); setup != "" {
		add("package.json", setup, check)
	}
	if regular(dir + "/go.mod") {
		add("go.mod", "go mod download", "go test ./...")
	}
	for _, name := range []string{"pyproject.toml", "pytest.ini"} {
		if regular(dir + "/" + name) {
			add(name, "", "pytest")
			break
		}
	}
	return g
}
