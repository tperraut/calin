package settings

import (
	"bytes"
	"calin/internal/core"
	"calin/internal/git"
	"calin/internal/proto"
	"calin/internal/testkit"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestMain(m *testing.M) { testkit.Main(m) }
func TestValidation(t *testing.T) {
	for _, r := range []struct {
		settings proto.Settings
		why      string
	}{
		{proto.Settings{Fallback: proto.Fallback{Order: []proto.RunnerModel{{Runner: " "}}}}, "names a runner"},
		{proto.Settings{Fallback: proto.Fallback{Order: []proto.RunnerModel{{Runner: "codex"}, {Runner: " codex", Model: new("")}}}}, "listed twice"},
		{proto.Settings{Fallback: proto.Fallback{Order: make([]proto.RunnerModel, 9)}}, "at most 8"},
		{proto.Settings{WorktreeRetention: &proto.WorktreeRetention{IdleDays: 100001}}, "worktree_retention"},
		{proto.Settings{Roles: &[]proto.Role{{Name: "a"}, {Name: " a "}}}, "listed twice"},
		{proto.Settings{GithubProject: new("bad")}, "github_project"},
		{proto.Settings{GithubRefreshMinutes: new(uint32(121))}, "github_refresh_minutes"},
		{proto.Settings{UpdateCheckMinutes: new(uint32(1441))}, "update_check_minutes"},
	} {
		if err := validate(t.Context(), &r.settings); !core.IsKind(err, core.Invalid) || !strings.Contains(err.Error(), r.why) {
			t.Error(r, err)
		}
	}
	for _, r := range []struct {
		role proto.Role
		why  string
	}{
		{proto.Role{Name: "  "}, "one line"}, {proto.Role{Name: "two\nlines"}, "one line"}, {proto.Role{Name: "x", Description: strings.Repeat("x", 1025)}, "longer than"}, {proto.Role{Name: "x", Hint: strings.Repeat("x", 1025)}, "longer than"}, {proto.Role{Name: "x", Instructions: strings.Repeat("x", 16385)}, "longer than"}, {proto.Role{Name: "x", Model: new("--dangerously")}, "not a model name"}, {proto.Role{Name: "x", Agent: new("--dangerously")}, "not an agent name"}, {proto.Role{Name: "x", Agent: new("two words")}, "not an agent name"}, {proto.Role{Name: "x", Agent: new("a/b")}, "not an agent name"},
	} {
		if err := checkRoles([]proto.Role{r.role}); !core.IsKind(err, core.Invalid) || !strings.Contains(err.Error(), r.why) {
			t.Error(r, err)
		}
	}
	v := proto.Settings{Fallback: proto.Fallback{Enabled: true, Order: []proto.RunnerModel{{Runner: "codex", Model: new("a")}, {Runner: "codex", Model: new("b")}}}}
	if err := validate(t.Context(), &v); err != nil || len(v.Fallback.Order) != 2 || !v.Fallback.Enabled {
		t.Error(err)
	}
}
func TestCompaction(t *testing.T) {
	h := core.NewHome(t.TempDir())
	s := Load(h)
	if s.CompactionThreshold() != 25 {
		t.Fatal()
	}
	for _, p := range []uint32{1, 100, 33, 0, 101} {
		got, err := s.Replace(t.Context(), proto.Settings{CompactionThresholdPercent: &p})
		if p < 1 || p > 100 {
			if !core.IsKind(err, core.Invalid) {
				t.Error(p, err)
			}
		} else if err != nil || *got.CompactionThresholdPercent != p {
			t.Error(got, err)
		}
	}
	if Load(h).CompactionThreshold() != 33 {
		t.Fatal()
	}
}
func TestDefaults(t *testing.T) {
	h := core.NewHome(t.TempDir())
	v := Load(h).Get()
	if v.HomeRepo != nil || len(v.ScanRoots) != 0 || *v.CloneRoot != h.DefaultCloneRoot() || *v.MaxParallel != 4 || *v.GithubRefreshMinutes != 5 || *v.UpdateCheckMinutes != 15 || *v.DefaultPermissionMode != proto.PermissionModeAutonomous || *v.LeadRole != "planner" || *v.MaxChildren != 4 || *v.MaxDepth != 3 || *v.CompactionThresholdPercent != 25 || len(*v.Roles) != 6 {
		t.Fatal(v)
	}
	if _, e := os.Stat(h.SettingsPath()); !os.IsNotExist(e) {
		t.Fatal(e)
	}
}
func TestDefaultRunner(t *testing.T) {
	l := []proto.RunnerInfo{{ID: "claude", Default: true, Models: []proto.ModelInfo{{ID: "opus", Default: true}, {ID: "sonnet"}}}, {ID: "codex"}, {ID: "mock"}}
	WithDefaults(l, proto.Settings{DefaultRunner: new("codex"), DefaultModels: map[string]string{"claude": "sonnet"}})
	if l[0].ID != "codex" || !l[0].Default || l[1].ID != "claude" || l[1].Default || l[2].ID != "mock" || l[2].Default || l[1].Models[0].Default || !l[1].Models[1].Default {
		t.Fatal(l)
	}
	WithDefaults(l, proto.Settings{DefaultRunner: new("gone"), DefaultModels: map[string]string{"claude": "gone"}})
	if !l[0].Default || !l[1].Models[1].Default {
		t.Fatal(l)
	}
}
func TestSeededRoles(t *testing.T) {
	roles := Roles(proto.Settings{})
	var names []string
	for _, r := range roles {
		names = append(names, r.Name)
		if r.Description == "" || r.Hint == "" || r.Instructions == "" || r.Runner != nil || r.Model != nil || r.Effort != nil || *r.CanDispatch != (r.Name == "planner") {
			t.Error(r)
		}
	}
	if strings.Join(names, " ") != "planner explorer coder debugger tester reviewer" || !strings.Contains(roles[0].Instructions, "ask_user") || !strings.Contains(roles[0].Instructions, "never merge a pull request or push to a default branch without being explicitly asked.\n8.") || checkRoles(roles) != nil {
		t.Fatal(names)
	}
	h := core.NewHome(t.TempDir())
	if _, err := Load(h).Replace(t.Context(), proto.Settings{Roles: new(SeededRoles()), MaxParallel: new(uint32(8))}); err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile("../testdata/settings.json")
	if err != nil {
		t.Fatal(err)
	}
	if got, e := os.ReadFile(h.SettingsPath()); e != nil || !bytes.Equal(got, want) {
		t.Fatalf("%v\n%s", e, got)
	}
	if !reflect.DeepEqual(*Load(h).Get().Roles, roles) {
		t.Fatal("roles changed")
	}
}
func TestDispatch(t *testing.T) {
	s := proto.Settings{Roles: &[]proto.Role{{Name: "boss"}, {Name: "helper"}, {Name: "sub-boss", CanDispatch: new(true)}}, LeadRole: new("boss")}
	for i, r := range Roles(s) {
		if *r.CanDispatch != (i != 1) {
			t.Error(r)
		}
	}
	(*s.Roles)[0].CanDispatch = new(false)
	if *Roles(s)[0].CanDispatch {
		t.Fatal()
	}
}
func TestReplace(t *testing.T) {
	h := core.NewHome(t.TempDir())
	s := Load(h)
	root, code := t.TempDir(), t.TempDir()
	if err := git.InitRepository(t.Context(), root); err != nil {
		t.Fatal(err)
	}
	v := proto.Settings{HomeRepo: new("  " + root + "/. "), ScanRoots: []string{code, "  ", code + "/"}, CloneRoot: new(root + "/not/yet"), MaxParallel: new(uint32(2)), DefaultRunner: new(" codex "), DefaultModels: map[string]string{"claude": "sonnet", "codex": " "}, DefaultEfforts: map[string]proto.Effort{"claude": proto.EffortXhigh}, Roles: &[]proto.Role{{Name: " critic ", Runner: new(" "), Model: new(" opus "), Agent: new(" reviewer "), Instructions: " Be blunt. ", Description: " Reviews a change. ", Hint: " A strong model. "}}, LeadRole: new(" critic "), MaxChildren: new(uint32(2)), MaxDepth: new(uint32(5)), CompactionThresholdPercent: new(uint32(45)), UpdateCheckMinutes: new(uint32(0)), WorktreeRetention: &proto.WorktreeRetention{KeepFinished: 5, ArchivedDays: 30}, DefaultPermissionMode: new(proto.PermissionModeAcceptEdits), GithubRefreshMinutes: new(uint32(10)), HomePull: new(false), GithubProject: new(" https://github.com/orgs/acme/projects/3 "), ProjectAutoMove: new(true), Fallback: proto.Fallback{Enabled: true, Order: []proto.RunnerModel{{Runner: " codex ", Model: new(" gpt-6 ")}, {Runner: "claude", Model: new(" ")}}}}
	got, err := s.Replace(t.Context(), v)
	if err != nil {
		t.Fatal(err)
	}
	v.HomeRepo = &root
	v.ScanRoots = []string{code}
	v.DefaultRunner = new("codex")
	v.DefaultModels = map[string]string{"claude": "sonnet"}
	v.Roles = &[]proto.Role{{Name: "critic", Model: new("opus"), Agent: new("reviewer"), Instructions: "Be blunt.", Description: "Reviews a change.", Hint: "A strong model.", CanDispatch: new(true)}}
	v.LeadRole = new("critic")
	v.GithubProject = new("https://github.com/orgs/acme/projects/3")
	v.Fallback.Order = []proto.RunnerModel{{Runner: "codex", Model: new("gpt-6")}, {Runner: "claude"}}
	for _, actual := range []proto.Settings{got, s.Get(), Load(h).Get()} {
		if !reflect.DeepEqual(v, actual) {
			t.Fatalf("%+v vs %+v", actual, v)
		}
	}
	if _, err := os.Stat(h.SettingsPath() + ".tmp"); !os.IsNotExist(err) {
		t.Fatal(err)
	}
	cleared, err := s.Replace(t.Context(), proto.Settings{HomeRepo: new(""), CloneRoot: new(" ")})
	if err != nil || cleared.HomeRepo != nil || *cleared.CloneRoot != h.DefaultCloneRoot() || *cleared.MaxParallel != 4 {
		t.Fatal(cleared, err)
	}
	data, err := os.ReadFile(h.SettingsPath())
	if err != nil {
		t.Fatal(err)
	}
	empty, _ := proto.Marshal(&proto.Settings{})
	actual, e := proto.Unmarshal[proto.Settings](data)
	raw, _ := proto.Marshal(&actual)
	if e != nil || !bytes.Equal(raw, empty) {
		t.Error(string(data))
	}
}
func TestRefusals(t *testing.T) {
	h := core.NewHome(t.TempDir())
	s := Load(h)
	root := t.TempDir()
	if e := git.InitRepository(t.Context(), root); e != nil {
		t.Fatal(e)
	}
	if e := os.Mkdir(root+"/src", 0700); e != nil {
		t.Fatal(e)
	}
	for _, r := range [][3]uint32{{1, 1, 1}, {64, 16, 8}} {
		v, e := s.Replace(t.Context(), proto.Settings{MaxParallel: &r[0], MaxChildren: &r[1], MaxDepth: &r[2], LeadRole: new("coder")})
		if e != nil || *v.MaxParallel != r[0] || *v.MaxChildren != r[1] || *v.MaxDepth != r[2] {
			t.Fatal(v, e)
		}
	}
	before, e := s.Replace(t.Context(), proto.Settings{HomeRepo: &root})
	if e != nil {
		t.Fatal(e)
	}
	for _, v := range []proto.Settings{
		{MaxChildren: new(uint32(0))}, {MaxChildren: new(uint32(17))}, {MaxDepth: new(uint32(0))}, {MaxDepth: new(uint32(9))}, {LeadRole: new("nobody")}, {MaxParallel: new(uint32(0))}, {MaxParallel: new(uint32(65))}, {HomeRepo: new(root + "/src")}, {HomeRepo: new(h.Root())}, {HomeRepo: new(root + "/missing")}, {HomeRepo: new("relative/home")}, {ScanRoots: []string{root + "/missing"}}, {ScanRoots: []string{h.SettingsPath()}}, {ScanRoots: []string{"relative"}}, {CloneRoot: new("relative")}, {CloneRoot: new(h.SettingsPath())},
	} {
		if _, e := s.Replace(t.Context(), v); !core.IsKind(e, core.Invalid) {
			t.Error(v, e)
		}
	}
	if !reflect.DeepEqual(s.Get(), before) || !reflect.DeepEqual(Load(h).Get(), before) {
		t.Fatalf("before %#v now %#v", before.ScanRoots, s.Get().ScanRoots)
	}
}
func TestCorruptSettings(t *testing.T) {
	h := core.NewHome(t.TempDir())
	path := h.SettingsPath()
	defaults := Load(h).Get()
	for _, raw := range []string{"", `{"home_repo":7}`, "[1,2]", `{"scan_roots"`, `{"scan_roots":[],"later":true}`, `{"scan_roots":[],"default_budget":{"tokens":5,"cost_usd":null}}`} {
		if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(defaults, Load(h).Get()) {
			t.Error(raw)
		}
	}
	for raw, want := range map[string]uint32{"0": 1, "900": 64, "7": 7} {
		if err := os.WriteFile(path, []byte(`{"max_parallel":`+raw+"}"), 0600); err != nil {
			t.Fatal(err)
		}
		if *Load(h).Get().MaxParallel != want {
			t.Error(raw)
		}
	}
	if err := os.WriteFile(path, []byte("garbage"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, e := Load(h).Replace(t.Context(), proto.Settings{}); e != nil || !reflect.DeepEqual(defaults, Load(h).Get()) {
		t.Error(e)
	}
	if e := os.Remove(path); e != nil {
		t.Fatal(e)
	}
	if e := os.Mkdir(path, 0700); e != nil {
		t.Fatal(e)
	}
	if !reflect.DeepEqual(defaults, Load(h).Get()) {
		t.Fatal()
	}
}
func TestPreferences(t *testing.T) {
	s := Load(core.NewHome(t.TempDir()))
	_, e := s.Modify(t.Context(), func(v *proto.Settings) {
		v.TaskPreferences = &proto.TaskPreferences{IdleHandoff: new(proto.IdleModeFresh), CheckOutput: new(true)}
		v.ScanRoots = []string{t.TempDir()}
	})
	got := s.TaskPreferences(&proto.TaskPreferences{CheckOutput: new(false)})
	if e != nil || *got.CheckOutput || *got.IdleHandoff != proto.IdleModeFresh || slices.Contains(s.Get().ScanRoots, "") {
		t.Fatal(e, got)
	}
}

func TestSettingsCopies(t *testing.T) {
	s := Load(core.NewHome(t.TempDir()))
	dir := t.TempDir()
	input := proto.Settings{ScanRoots: []string{dir}}
	saved, err := s.Replace(t.Context(), input)
	if err != nil {
		t.Fatal(err)
	}
	input.ScanRoots[0] = "input"
	saved.ScanRoots[0] = "saved"
	s.Get().ScanRoots[0] = "get"
	if got := s.Get().ScanRoots[0]; got != dir {
		t.Fatal(got)
	}
}
