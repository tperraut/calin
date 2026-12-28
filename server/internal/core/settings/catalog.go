package settings

import (
	"cmp"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"calin/internal/core"
	"calin/internal/files"
	"calin/internal/proto"
	"calin/internal/text"
	"calin/internal/workflow"
	"go.yaml.in/yaml/v4"
)

const maxFile = 512 << 10

type Roots struct{ ClaudeDir, HomeRepo string }
type location struct {
	base    string
	allowed []string
	prefix  string
	source  proto.CatalogSource
}

func canonical(dir string) string {
	if dir == "" {
		return ""
	}
	real, err := files.Canonicalize(dir)
	if err != nil {
		return ""
	}
	return real
}
func inside(path, root string) bool {
	if root == "" {
		return false
	}
	rel, err := filepath.Rel(root, path)
	return err == nil && filepath.IsLocal(rel)
}
func readLimit(path string, limit int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, limit))
}
func plugins(claude string) []location {
	dir := canonical(filepath.Join(claude, "plugins"))
	if dir == "" {
		return nil
	}
	data, err := readLimit(filepath.Join(dir, "installed_plugins.json"), 1<<20)
	if err != nil {
		return nil
	}
	value, err := proto.Canonical(data)
	var file struct {
		Plugins map[string]jsontext.Value `json:"plugins"`
	}
	if err != nil || json.Unmarshal(value, &file) != nil {
		return nil
	}
	var result []location
	keys := slices.Sorted(maps.Keys(file.Plugins))
	for _, key := range keys[:min(len(keys), 64)] {
		name, _, _ := strings.Cut(key, "@")
		var installs []jsontext.Value
		if CheckName(name) != nil || strings.Contains(name, ":") || json.Unmarshal(file.Plugins[key], &installs) != nil {
			continue
		}
		for _, item := range installs {
			var install struct {
				Path string `json:"installPath"`
			}
			if json.Unmarshal(item, &install) != nil {
				continue
			}
			if path := canonical(install.Path); inside(path, dir) {
				result = append(result, location{path, []string{path}, name + ":", proto.CatalogSourcePlugin})
			}
		}
	}
	return result
}

var kinds = []proto.CatalogKind{proto.CatalogKindAgent, proto.CatalogKindSkill, proto.CatalogKindCommand}

func (r Roots) Read() []proto.CatalogEntry {
	home, claude := canonical(r.HomeRepo), canonical(r.ClaudeDir)
	var dirs []location
	if home != "" {
		dirs = append(dirs, location{filepath.Join(home, ".claude"), []string{home}, "", proto.CatalogSourceProject})
	}
	if claude != "" {
		dirs = append(dirs, location{claude, []string{claude, home}, "", proto.CatalogSourceUser})
		dirs = append(dirs, plugins(claude)...)
	}
	var list []proto.CatalogEntry
	for _, kind := range kinds {
		seen := map[string]bool{}
		for _, dir := range dirs {
			for _, entry := range dir.scan(kind) {
				if !seen[entry.Name] {
					seen[entry.Name] = true
					list = append(list, entry)
				}
			}
		}
	}
	slices.SortFunc(list, func(a, b proto.CatalogEntry) int {
		return cmp.Or(slices.Index(kinds, a.Kind)-slices.Index(kinds, b.Kind), strings.Compare(a.Name, b.Name))
	})
	return list[:min(len(list), 2000)]
}
func (dir location) scan(kind proto.CatalogKind) []proto.CatalogEntry {
	folder := filepath.Join(dir.base, string(kind)+"s")
	f, err := os.Open(folder)
	if err != nil {
		return nil
	}
	names, _ := f.Readdirnames(1000)
	f.Close()
	slices.Sort(names)
	var out []proto.CatalogEntry
	for _, file := range names {
		if !utf8.ValidString(file) {
			continue
		}
		stem, path := file, filepath.Join(folder, file)
		if kind == proto.CatalogKindSkill {
			path = filepath.Join(path, "SKILL.md")
		} else {
			var ok bool
			stem, ok = strings.CutSuffix(file, ".md")
			if !ok {
				continue
			}
		}
		path = canonical(path)
		if path == "" || !slices.ContainsFunc(dir.allowed, func(root string) bool { return inside(path, root) }) {
			continue
		}
		if info, e := os.Stat(path); e != nil || !info.Mode().IsRegular() {
			continue
		}
		name, desc, ok := describe(kind, stem, path)
		if !ok {
			continue
		}
		entry := proto.CatalogEntry{Kind: kind, Name: dir.prefix + name, Description: desc, Source: dir.source}
		if utf8.ValidString(path) {
			entry.Path = &path
		}
		out = append(out, entry)
	}
	return out
}

type metadata struct {
	Name        *string `yaml:"name"`
	Description string  `yaml:"description"`
}

func frontMatter(head string) (metadata, bool) {
	first, rest, ok := strings.Cut(strings.TrimPrefix(head, "\ufeff"), "\n")
	if !ok || strings.TrimRightFunc(first, unicode.IsSpace) != "---" {
		return metadata{}, false
	}
	end := 0
	for line := range strings.Lines(rest) {
		if strings.TrimRightFunc(line, unicode.IsSpace) == "---" {
			return parseMetadata(rest[:end])
		}
		end += len(line)
	}
	return metadata{}, false
}
func parseMetadata(src string) (metadata, bool) {
	if strings.Contains(src, "*") && strings.Contains(src, "&") {
		if _, err := workflow.ReadDraft(src, 1000); err != nil {
			return metadata{}, false
		}
	}
	loader, err := yaml.NewLoader(strings.NewReader(src))
	if err != nil {
		return metadata{}, false
	}
	var m *metadata
	err = loader.Load(&m)
	if err == io.EOF {
		return metadata{}, true
	}
	if err != nil || m == nil || loader.Load(new(yaml.Node)) != io.EOF {
		return metadata{}, false
	}
	return *m, true
}
func describe(kind proto.CatalogKind, stem, path string) (string, string, bool) {
	data, err := readLimit(path, 64<<10)
	if err != nil {
		return "", "", false
	}
	m, ok := frontMatter(text.Lossy(data))
	if !ok && kind != proto.CatalogKindCommand || m.Name == nil && kind == proto.CatalogKindAgent {
		return "", "", false
	}
	name := or(m.Name, stem)
	return name, core.FirstChars(strings.Join(strings.Fields(m.Description), " "), 1024), CheckName(name) == nil
}
func (r Roots) ReadFile(kind proto.CatalogKind, name string, source proto.CatalogSource) (proto.CatalogFile, error) {
	if err := CheckName(name); err != nil {
		return proto.CatalogFile{}, err
	}
	for _, v := range r.Read() {
		if v.Kind != kind || v.Name != name || v.Source != source || v.Path == nil {
			continue
		}
		data, err := readLimit(*v.Path, maxFile+1)
		if err != nil {
			return proto.CatalogFile{}, core.Storage(err)
		}
		cut := len(data) > maxFile
		if cut {
			data = data[:maxFile]
			i := len(data) - 1
			for i > 0 && !utf8.RuneStart(data[i]) {
				i--
			}
			if !utf8.FullRune(data[i:]) {
				data = data[:i]
			}
		}
		if !utf8.Valid(data) {
			return proto.CatalogFile{}, core.Errorf(core.Invalid, "the file of %s is not text", name)
		}
		return proto.CatalogFile{Text: string(data), Truncated: cut}, nil
	}
	return proto.CatalogFile{}, core.Errorf(core.Missing, "Claude Code lists no %s here", name)
}
