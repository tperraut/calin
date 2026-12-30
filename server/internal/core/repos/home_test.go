package repos

import (
	"calin/internal/core"
	"calin/internal/git"
	"calin/internal/workflow"
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

var homeFiles = []string{".calin/repos.yaml", ".calin/workflows/implement-and-check.yaml", ".calin/workflows/implement-review.yaml", ".calin/workflows/cross-review.yaml", "scripts/link-claude.sh", "README.md", "skills/.gitkeep", "agents/.gitkeep", "commands/.gitkeep"}

func read(t *testing.T, path string) string {
	t.Helper()
	b, e := os.ReadFile(path)
	must(t, e)
	return string(b)
}
func initAt(t *testing.T, dir string, roots ...string) Report {
	t.Helper()
	r, e := Init(t.Context(), dir, roots)
	must(t, e)
	return r
}
func snapshot(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	must(t, filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		var value string
		switch {
		case d.IsDir():
			value = "dir"
		case d.Type()&os.ModeSymlink != 0:
			value, err = os.Readlink(p)
			value = "link:" + value
		default:
			value = read(t, p)
		}
		out[p] = value
		return err
	}))
	return out
}
func TestEmptyHome(t *testing.T) {
	dir := t.TempDir() + "/home"
	r := initAt(t, dir)
	if !r.Initialized || r.Root != dir || !slices.Equal(r.Created, homeFiles) || len(r.Kept) != 0 || gitCmd(t, dir, "symbolic-ref", "HEAD") != "refs/heads/main" {
		t.Fatal(r)
	}
	info, e := git.InspectClone(t.Context(), dir)
	must(t, e)
	if info.Head != nil {
		t.Fatal(info)
	}
	for _, name := range homeFiles[1:6] {
		got := read(t, dir+"/"+name)
		if got != read(t, "templates/"+filepath.Base(name)) {
			t.Fatal(name)
		}
		if strings.HasSuffix(name, ".yaml") {
			if _, problems := workflow.Parse("example", got); len(problems) != 0 {
				t.Fatal(problems)
			}
		}
	}
	src := read(t, dir+"/"+homeFiles[0])
	if len(parse(t, src).Repos) != 0 {
		t.Fatal(src)
	}
	example := parse(t, strings.ReplaceAll(src, "\n  # ", "\n  ")).Repos
	if len(example) != 2 || example[0].Name != "api" || example[1].Name != "web" || !slices.Equal(example[0].Checks, []string{"cargo test"}) {
		t.Fatal(example)
	}
	script, e := os.Stat(dir + "/" + homeFiles[4])
	must(t, e)
	if script.Mode().Perm() != 0755 || !strings.Contains(read(t, dir+"/README.md"), "Settings") {
		t.Fatal(script)
	}
	for _, name := range homeFiles[6:] {
		if read(t, dir+"/"+name) != "" {
			t.Fatal(name)
		}
	}
}
func TestExisting(t *testing.T) {
	dir := committed(t, t.TempDir()+"/home")
	write(t, dir+"/README", "original")
	write(t, dir+"/"+homeFiles[1], "mine: true\n")
	write(t, dir+"/skills/tool.md", "a skill\n")
	head := gitCmd(t, dir, "rev-parse", "HEAD")
	before := snapshot(t, dir)
	r := initAt(t, dir)
	if r.Initialized || gitCmd(t, dir, "rev-parse", "HEAD") != head || !slices.Equal(r.Created, []string{homeFiles[0], homeFiles[2], homeFiles[3], homeFiles[4], homeFiles[7], homeFiles[8]}) || !slices.Equal(r.Kept, []string{"README", homeFiles[1], "skills/"}) {
		t.Fatal(r)
	}
	after := snapshot(t, dir)
	for path, v := range before {
		if !strings.HasPrefix(path, dir+"/.git") && after[path] != v {
			t.Fatal(path)
		}
	}
	for _, name := range []string{"README.md", "skills/.gitkeep"} {
		if _, e := os.Stat(dir + "/" + name); !os.IsNotExist(e) {
			t.Fatal(e)
		}
	}
}
func TestRepeat(t *testing.T) {
	dir := t.TempDir() + "/home"
	initAt(t, dir)
	before := snapshot(t, dir)
	r := initAt(t, dir)
	s := Summary(r, "http://127.0.0.1:4680")
	if len(r.Created) != 0 || r.Initialized || !slices.Equal(r.Kept, []string{"README.md", homeFiles[0], homeFiles[1], homeFiles[2], homeFiles[3], homeFiles[4], "skills/", "agents/", "commands/"}) || !reflect.DeepEqual(before, snapshot(t, dir)) || !strings.Contains(s, "Kept as they were:") || strings.Contains(s, "Created:") {
		t.Fatal(r)
	}
}
func TestExistingList(t *testing.T) {
	root := t.TempDir()
	repo(t, root+"/code/api")
	dir := root + "/home"
	write(t, dir+"/"+HomeFilePath, "repos: {}\n")
	r := initAt(t, dir, root+"/code")
	if read(t, dir+"/"+HomeFilePath) != "repos: {}\n" || !slices.Contains(r.Kept, HomeFilePath) || len(r.Repos) != 0 || !strings.Contains(r.Notes[0], "scan was not used") {
		t.Fatal(r)
	}
}
func TestSentences(t *testing.T) {
	r := t.TempDir()
	write(t, r+"/file", "x")
	for p, want := range map[string]string{r + "/file": "is a file, not a directory.", "relative/home": "is not an absolute path."} {
		if _, e := Init(t.Context(), p, nil); !core.IsKind(e, core.Invalid) || !strings.HasSuffix(e.Error(), want) {
			t.Fatal(e)
		}
	}
	if _, e := Init(t.Context(), r+"/h", []string{r + "/none"}); !core.IsKind(e, core.Invalid) || !strings.Contains(e.Error(), "does not exist or is not a directory") {
		t.Fatal(e)
	}
	locked := r + "/locked"
	must(t, os.Mkdir(locked, 0555))
	t.Cleanup(func() { must(t, os.Chmod(locked, 0755)) })
	if os.WriteFile(locked+"/probe", nil, 0600) != nil {
		if _, e := Init(t.Context(), locked+"/home", nil); !core.IsKind(e, core.Conflict) || !strings.HasSuffix(e.Error(), ": permission denied.") || !strings.HasPrefix(e.Error(), "Cannot create ") {
			t.Fatal(e)
		}
	}
}
func TestGuide(t *testing.T) {
	guide := read(t, "../../../../docs/guide.md")
	yaml := func(heading string) string {
		_, after, ok := strings.Cut(guide, heading)
		if !ok {
			t.Fatal(heading)
		}
		_, src, ok := strings.Cut(after, "```yaml\n")
		if !ok {
			t.Fatal(heading)
		}
		src, _, _ = strings.Cut(src, "```")
		return src
	}
	if _, p := workflow.Parse("example", yaml("### The format by example")); len(p) != 0 {
		t.Fatal(p)
	}
	f := parse(t, yaml("### The repo list"))
	if len(f.Repos) != 3 || f.Repos[0].Name != "api" || f.Repos[1].Name != "web" || f.Repos[2].Name != "notes" || f.Sets[0].Name != "storefront" || !slices.Equal(f.Sets[0].Members, []string{"api", "web"}) {
		t.Fatal(f)
	}
}
func TestPlan(t *testing.T) {
	dir := t.TempDir() + "/home"
	p, e := Plan(dir)
	must(t, e)
	if _, e := os.Stat(dir); !os.IsNotExist(e) || p.Exists || !p.GitInit || !slices.Equal(p.Create, homeFiles) || len(p.Keep) > 0 {
		t.Fatal(p)
	}
	if r := initAt(t, dir); !slices.Equal(r.Created, p.Create) {
		t.Fatal(r)
	}
	p, e = Plan(dir)
	must(t, e)
	if !p.Exists || p.GitInit || len(p.Create) > 0 || len(p.Keep) != len(homeFiles) {
		t.Fatal(p)
	}
	if _, e = Plan("relative"); !core.IsKind(e, core.Invalid) {
		t.Fatal(e)
	}
}
func TestOutsideLink(t *testing.T) {
	root := t.TempDir()
	home := repo(t, root+"/home")
	must(t, os.Mkdir(root+"/outside", 0700))
	must(t, os.Symlink(root+"/outside", home+"/scripts"))
	before := snapshot(t, root)
	if _, err := Plan(home); err == nil {
		t.Fatal()
	}
	if _, err := Init(t.Context(), home, nil); err == nil || !reflect.DeepEqual(before, snapshot(t, root)) {
		t.Fatal(err)
	}
	must(t, os.Remove(home+"/scripts"))
	must(t, os.Mkdir(home+"/real-scripts", 0700))
	must(t, os.Symlink(home+"/real-scripts", home+"/scripts"))
	initAt(t, home)
	if _, e := os.Stat(home + "/real-scripts/link-claude.sh"); e != nil {
		t.Fatal(e)
	}
}
func TestInitAfterCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	dir := t.TempDir() + "/home"
	r, err := Init(ctx, dir, nil)
	must(t, err)
	if !r.Initialized || !holdsGit(dir) || len(r.Created) != len(homeFiles) {
		t.Fatal(r)
	}
}

func TestAnApprovedReviewEndsTheReviewWorkflowInSuccess(t *testing.T) {
	flow, problems := workflow.Parse("implement-review", template("implement-review.yaml"))
	if len(problems) != 0 {
		t.Fatal(problems)
	}
	state, _ := workflow.Start(flow, workflow.Context{})
	for _, result := range []workflow.NodeResult{workflow.NewResult("implement", "done"), workflow.NewResult("checks", "pass"), workflow.NewResult("commit", "done"), workflow.NewResult("review", "approve")} {
		next, _, e := workflow.Advance(state, result)
		must(t, e)
		state = next
	}
	if state.Finish == nil || state.Finish.Status != workflow.Success {
		t.Fatal(state.Finish)
	}
}
