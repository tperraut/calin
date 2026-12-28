package settings

import (
	"calin/internal/core"
	"calin/internal/proto"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	agent   = proto.CatalogKindAgent
	skill   = proto.CatalogKindSkill
	command = proto.CatalogKindCommand
	user    = proto.CatalogSourceUser
	project = proto.CatalogSourceProject
	plugin  = proto.CatalogSourcePlugin
)

func roots(t *testing.T) Roots { return Roots{ClaudeDir: t.TempDir(), HomeRepo: t.TempDir()} }
func put(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
}
func front(name string) string { return "---\nname: " + name + "\n---\n" }
func TestCatalog(t *testing.T) {
	r := roots(t)
	for path, body := range map[string]string{
		"agents/reviewer.md":      "---\nname: reviewer\ndescription: Reads a diff.\ntools: Bash\n---\nBody.",
		"skills/archify/SKILL.md": "---\nname: archify\ndescription: >\n  Draws\n  diagrams.\n---\n# Archify",
		"commands/ship.md":        "---\ndescription: Ship it\n---\nShip $ARGUMENTS\n", "commands/plain.md": "Just a prompt.\n",
	} {
		put(t, r.ClaudeDir+"/"+path, body)
	}
	l := r.Read()
	if len(l) != 4 {
		t.Fatal(l)
	}
	for i, x := range []struct {
		k          proto.CatalogKind
		n, d, path string
	}{{agent, "reviewer", "Reads a diff.", "agents/reviewer.md"}, {skill, "archify", "Draws diagrams.", "skills/archify/SKILL.md"}, {command, "plain", "", "commands/plain.md"}, {command, "ship", "Ship it", "commands/ship.md"}} {
		v := l[i]
		resolved, e := filepath.EvalSymlinks(r.ClaudeDir + "/" + x.path)
		if e != nil || v.Kind != x.k || v.Name != x.n || v.Description != x.d || v.Source != user || *v.Path != resolved {
			t.Error(v)
		}
	}
}
func TestRootWithLinkAndParent(t *testing.T) {
	r := roots(t)
	put(t, r.HomeRepo+"/nested/child/file", "")
	put(t, r.HomeRepo+"/nested/commands/a.md", "a")
	if err := os.Symlink(r.HomeRepo+"/nested/child", r.ClaudeDir+"/link"); err != nil {
		t.Fatal(err)
	}
	r.ClaudeDir += "/link/.."
	if got := r.Read(); len(got) != 1 || got[0].Name != "a" {
		t.Fatal(got)
	}
}
func projectAgent(t *testing.T) Roots {
	r := roots(t)
	put(t, r.ClaudeDir+"/agents/coder.md", front("coder")+"User.\n")
	put(t, r.HomeRepo+"/.claude/agents/coder.md", "---\nname: coder\ndescription: Project one\n---\nProject.\n")
	return r
}
func TestShadow(t *testing.T) {
	if l := projectAgent(t).Read(); len(l) != 1 || l[0].Source != project || l[0].Description != "Project one" {
		t.Fatal(l)
	}
}
func TestMalformed(t *testing.T) {
	r := roots(t)
	for i, b := range []string{front("good"), "Just text", "---\nname: oops\n", front("[broken"), "---\ndescription: missing\n---\n", front("--dangerous"), front("has space"), "\xff\xfe\x00"} {
		put(t, fmt.Sprintf("%s/agents/%d.md", r.ClaudeDir, i), b)
	}
	put(t, r.ClaudeDir+"/agents/text.txt", front("text"))
	put(t, r.ClaudeDir+"/skills/broken/SKILL.md", "---\n: : :\n  - [\n---\n")
	put(t, r.ClaudeDir+"/skills/empty/SKILL.md", "")
	put(t, r.ClaudeDir+"/commands/odd.md", front("[broken"))
	put(t, r.ClaudeDir+"/commands/plain.md", "---\nname: wrong\ndescription: [not, text]\n---\n")
	if l := r.Read(); len(l) != 3 || l[2].Name != "plain" || l[0].Name != "good" || l[0].Kind != agent || l[1].Name != "odd" || l[1].Kind != command || l[1].Description != "" {
		t.Fatal(l)
	}
}
func TestHeadCap(t *testing.T) {
	r := roots(t)
	filler := strings.Repeat("x", 128<<10)
	put(t, r.ClaudeDir+"/agents/fits.md", front("fits")+filler)
	put(t, r.ClaudeDir+"/agents/huge.md", "---\nname: huge\ndescription: "+filler+"\n---\n")
	if l := r.Read(); len(l) != 1 || l[0].Name != "fits" {
		t.Fatal(l)
	}
}
func TestDescription(t *testing.T) {
	r := roots(t)
	put(t, r.ClaudeDir+"/agents/talker.md", "---\nname: talker\ndescription: |\n  "+strings.Repeat("word ", 1000)+"\n  second line\n---\n")
	if d := r.Read()[0].Description; len(d) != 1024 || strings.Contains(d, "\n") {
		t.Fatal(d)
	}
}
func TestAliasBudget(t *testing.T) {
	r := roots(t)
	y := "---\nname: bomb\na: &a [x,x,x,x,x,x,x,x,x]\n"
	for c := 'b'; c <= 'l'; c++ {
		y += fmt.Sprintf("%c: &%c [%s]\n", c, c, strings.Repeat("*"+string(c-1)+", ", 9))
	}
	put(t, r.ClaudeDir+"/agents/bomb.md", y+"---\n")
	put(t, r.ClaudeDir+"/agents/fine.md", front("fine"))
	if l := r.Read(); len(l) != 1 || l[0].Name != "fine" {
		t.Fatal(l)
	}
}
func TestMissingFolders(t *testing.T) {
	if len((Roots{}).Read()) != 0 || len(roots(t).Read()) != 0 {
		t.Fatal()
	}
}
func links(t *testing.T) Roots {
	r := roots(t)
	other := t.TempDir()
	put(t, r.HomeRepo+"/agents/linked.md", front("linked"))
	put(t, other+"/outside.md", front("outside"))
	put(t, other+"/skill/SKILL.md", front("outside-skill"))
	for link, target := range map[string]string{"agents/linked.md": r.HomeRepo + "/agents/linked.md", "agents/outside.md": other + "/outside.md", "skills/outside-skill": other + "/skill", "agents/dangling.md": r.ClaudeDir + "/gone.md"} {
		path := r.ClaudeDir + "/" + link
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, path); err != nil {
			t.Fatal(err)
		}
	}
	return r
}
func TestLinks(t *testing.T) {
	if l := links(t).Read(); len(l) != 1 || l[0].Name != "linked" || l[0].Kind != agent {
		t.Error(l)
	}
}
func TestPlugin(t *testing.T) {
	r := roots(t)
	base := r.ClaudeDir + "/plugins"
	install := base + "/cache/market/tools/1.0"
	put(t, install+"/skills/brainstorm/SKILL.md", front("brainstorm"))
	put(t, install+"/commands/go.md", "---\ndescription: Go\n---\n")
	put(t, base+"/installed_plugins.json", fmt.Sprintf(`{"version":2,"plugins":{"tools@market":[{"installPath":%q}]}}`, install))
	if l := r.Read(); len(l) != 2 || l[0].Name != "tools:brainstorm" || l[1].Name != "tools:go" || l[0].Source != plugin || l[1].Source != plugin {
		t.Fatal(l)
	}
}
func TestPluginJSONUsesValueSemantics(t *testing.T) {
	r := roots(t)
	base := r.ClaudeDir + "/plugins"
	put(t, base+"/commands/help.md", front("help"))
	for field, want := range map[string]int{`"x":1e999`: 0, `"plugins":{}`: 1} {
		put(t, base+"/installed_plugins.json", fmt.Sprintf(`{%s,"plugins":{"tools@market":[{"installPath":%q}]}}`, field, base))
		if got := r.Read(); len(got) != want {
			t.Errorf("%s gave %v", field, got)
		}
	}
}

func TestBadPlugin(t *testing.T) {
	r := roots(t)
	base := r.ClaudeDir + "/plugins"
	other := t.TempDir()
	inside := base + "/cache/p"
	put(t, other+"/agents/sneaky.md", front("sneaky"))
	put(t, inside+"/agents/inside.md", front("inside"))
	put(t, base+"/installed_plugins.json", fmt.Sprintf(`{"version":2,"plugins":{"out@m":[{"installPath":%q}],"bad name@m":[{"installPath":%q}],"x@m":[{"installPath":"../../../../etc"}]}}`, other, inside))
	if l := r.Read(); len(l) != 0 {
		t.Fatal(l)
	}
}
func TestBrokenPlugins(t *testing.T) {
	r := roots(t)
	put(t, r.ClaudeDir+"/plugins/installed_plugins.json", "{ not json")
	put(t, r.ClaudeDir+"/agents/kept.md", front("kept"))
	if l := r.Read(); len(l) != 1 || l[0].Name != "kept" {
		t.Fatal(l)
	}
}
func TestNames(t *testing.T) {
	for _, s := range []string{"reviewer", "plugin:agent", "a.b_c-d", "x"} {
		if e := CheckName(s); e != nil {
			t.Error(e)
		}
	}
	for _, s := range []string{"", "-x", ".x", "a b", "a/b", "a\nb", strings.Repeat("x", 101)} {
		if !core.IsKind(CheckName(s), core.Invalid) {
			t.Error(s)
		}
	}
}
func TestReadFile(t *testing.T) {
	r := roots(t)
	for _, x := range []struct {
		k          proto.CatalogKind
		n, p, body string
	}{{agent, "reviewer", "agents/reviewer.md", front("reviewer") + "Body.\n"}, {skill, "archify", "skills/archify/SKILL.md", front("archify") + "# Archify\n"}, {command, "plain", "commands/plain.md", "Just a prompt.\n"}} {
		put(t, r.ClaudeDir+"/"+x.p, x.body)
		if v, e := r.ReadFile(x.k, x.n, user); e != nil || v.Truncated || v.Text != x.body {
			t.Error(v, e)
		}
	}
}
func TestMissingEntry(t *testing.T) {
	r := projectAgent(t)
	for _, x := range []struct {
		k proto.CatalogKind
		n string
		s proto.CatalogSource
	}{{agent, "nobody", user}, {skill, "coder", project}, {agent, "coder", user}} {
		if _, e := r.ReadFile(x.k, x.n, x.s); !core.IsKind(e, core.Missing) {
			t.Error(e)
		}
	}
	if v, e := r.ReadFile(agent, "coder", project); e != nil || !strings.HasSuffix(v.Text, "Project.\n") {
		t.Error(v, e)
	}
}
func TestNameBeforeLookup(t *testing.T) {
	r := roots(t)
	put(t, r.ClaudeDir+"/agents/x.md", front("x"))
	put(t, r.ClaudeDir+"/secret.md", "secret")
	for _, s := range []string{"../secret", "a/b", "..", "x\x00y", "", "-x"} {
		if _, e := r.ReadFile(agent, s, user); !core.IsKind(e, core.Invalid) {
			t.Error(e)
		}
	}
}
func TestEscape(t *testing.T) {
	if _, e := links(t).ReadFile(agent, "outside", user); !core.IsKind(e, core.Missing) {
		t.Fatal(e)
	}
}
func TestFileCap(t *testing.T) {
	r := roots(t)
	for _, x := range []struct {
		name, tail string
		short      int
	}{{"big", "", 0}, {"bigger", "tail", 0}, {"split", "é", 1}} {
		header := front(x.name)
		put(t, r.ClaudeDir+"/agents/"+x.name+".md", header+strings.Repeat("x", (512<<10)-len(header)-x.short)+x.tail)
		if v, e := r.ReadFile(agent, x.name, user); e != nil || v.Truncated != (x.tail != "") || len(v.Text) != (512<<10)-x.short || strings.HasSuffix(v.Text, "tail") {
			t.Error(x, e)
		}
	}
}
func TestBinary(t *testing.T) {
	r := roots(t)
	put(t, r.ClaudeDir+"/agents/odd.md", front("odd")+"\xff\xfe\x00")
	if _, e := r.ReadFile(agent, "odd", user); !core.IsKind(e, core.Invalid) || !strings.Contains(e.Error(), "not text") {
		t.Error(e)
	}
}

func TestFrontMatterScalarsAreReadAsText(t *testing.T) {
	r := roots(t)
	put(t, r.ClaudeDir+"/skills/empty/SKILL.md", "---\n---\nBody\n")
	put(t, r.ClaudeDir+"/skills/comment/SKILL.md", "---\n# note\n---\n")
	put(t, r.ClaudeDir+"/skills/bool/SKILL.md", "---\nname: True\ndescription: 2020-01-02\n---\n")
	put(t, r.ClaudeDir+"/skills/null/SKILL.md", "---\nnull\n---\n")
	put(t, r.ClaudeDir+"/skills/large/SKILL.md", "---\nname: 0x2a\ndescription: 1e999\n---\n")
	put(t, r.ClaudeDir+"/skills/number/SKILL.md", "---\nname: 404\ndescription: 1.10\n---\n")
	got := map[string]string{}
	for _, v := range r.Read() {
		got[v.Name] = v.Description
	}
	if want := map[string]string{"empty": "", "0x2a": "1e999", "404": "1.10", "True": "2020-01-02", "comment": ""}; !maps.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}
