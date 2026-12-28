package automations

import (
	"bytes"
	"calin/internal/core"
	"calin/internal/proto"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"
)

func stored() Stored {
	return Stored{ID: "a1", Name: "Nightly", Enabled: true, Trigger: &proto.TriggerSchedule{Cron: "0 3 * * *"}, Session: proto.AutomationSession{Prompt: "Triage on {{date}}", PermissionMode: proto.PermissionModeAutonomous, Repos: []proto.AttachRepoRequest{}}, CreatedAt: 1, EnabledAt: new(int64(1)), Seen: []uint32{3, 7}, Runs: []StoredRun{{ID: "run-2", At: 2, Cause: "schedule", Outcome: proto.AutomationOutcomeStarted, SessionID: new("s1")}}}
}
func TestTriggersArePutInWords(t *testing.T) {
	names := map[string]string{"r-api": "api"}
	for trigger, want := range map[proto.AutomationTrigger]string{
		&proto.TriggerSchedule{Cron: "0 8 * * 1-5"}:               "Every weekday at 08:00",
		&proto.TriggerSchedule{Cron: "0 8 * * *"}:                 "Every day at 08:00",
		&proto.TriggerSchedule{Cron: "*/15 * * * *"}:              "Every 15 minutes",
		&proto.TriggerSchedule{Cron: "30 9 * * 1"}:                "At 09:30 on Mondays",
		&proto.TriggerSchedule{Cron: "0 0 1 * *"}:                 "On the 1st of every month at 00:00",
		&proto.TriggerSchedule{Cron: "0 8 * 1-6 *"}:               "Cron: 0 8 * 1-6 *",
		&proto.TriggerSchedule{Cron: "  not   a cron "}:           "Cron: not a cron",
		&proto.TriggerIssue{RepoID: "r-api", Label: new("agent")}: "New issue labelled `agent` in api",
		&proto.TriggerIssue{RepoID: "r-api"}:                      "New issue in api",
		&proto.TriggerPullRequest{RepoID: "r-api"}:                "New pull request in api",
		&proto.TriggerPullRequest{RepoID: "r-gone"}:               "New pull request in r-gone",
	} {
		if got := TriggerText(trigger, names); got != want {
			t.Error(got, want)
		}
	}
}
func TestFailuresInARowCountFailedSessionsAndFailedStartsSinceEnabling(t *testing.T) {
	statuses := map[string]proto.SessionStatus{"failed-1": proto.SessionStatusFailed, "failed-2": proto.SessionStatusFailed, "review": proto.SessionStatusReview, "running": proto.SessionStatusRunning}
	started := func(at int64, id string) StoredRun {
		return StoredRun{At: at, Outcome: proto.AutomationOutcomeStarted, SessionID: &id}
	}
	failed := StoredRun{At: 3, Outcome: proto.AutomationOutcomeFailed}
	three := []StoredRun{started(5, "failed-2"), {At: 4, Outcome: proto.AutomationOutcomeSkipped}, failed, started(2, "failed-1"), started(1, "review")}
	if FailuresInARow(three, nil, statuses) != 3 || FailuresInARow(three, new(int64(3)), statuses) != 2 {
		t.Fatal()
	}
	for _, r := range []struct {
		runs []StoredRun
		want int
	}{
		{[]StoredRun{started(4, "failed-2"), started(3, "review"), failed, failed}, 1}, {[]StoredRun{started(2, "running"), failed}, 0}, {[]StoredRun{started(1, "gone")}, 0}, {nil, 0},
	} {
		if got := FailuresInARow(r.runs, nil, statuses); got != r.want {
			t.Fatal(got)
		}
	}
}
func add(all *[]Stored) error { *all = append(*all, stored()); return nil }
func TestAutomationsAreKeptInAFileThatSurvivesARestart(t *testing.T) {
	h := core.NewHome(t.TempDir())
	s := Load(h)
	if len(s.All()) != 0 {
		t.Fatal()
	}
	if _, err := os.Stat(h.AutomationsPath()); !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if err := s.Change(add); err != nil {
		t.Fatal(err)
	}
	err := s.Change(func(all *[]Stored) error {
		*(*all)[0].Runs[0].SessionID = "changed"
		*all = nil
		return errors.New("no")
	})
	if err == nil || !reflect.DeepEqual(s.All(), []Stored{stored()}) {
		t.Fatal(s.All())
	}
	again := Load(h)
	if !reflect.DeepEqual(again.All(), []Stored{stored()}) || !reflect.DeepEqual(*again.Get("a1"), stored()) || again.Get("nope") != nil {
		t.Fatal(again.All())
	}
	files, err := os.ReadDir(h.Root())
	if err != nil || len(files) != 1 || files[0].Name() != "automations.json" {
		t.Fatal(files, err)
	}
	want, err := os.ReadFile("../testdata/automations.json")
	if err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(h.AutomationsPath()); err != nil || !bytes.Equal(got, want) {
		t.Fatalf("%v\n%s", err, got)
	}
}
func TestAFileFromBeforeAutoArchiveAndOnceLoadsWithBothOff(t *testing.T) {
	h := core.NewHome(t.TempDir())
	raw, err := os.ReadFile("../testdata/automations.json")
	if err != nil {
		t.Fatal(err)
	}
	old := strings.NewReplacer("\"auto_archive\": false,", "", "\"once\": false,", "", ",\n          \"archived\": false", "", "\"version\": 1", "\"version\": 2").Replace(string(raw))
	if err := os.WriteFile(h.AutomationsPath(), []byte(old), 0600); err != nil {
		t.Fatal(err)
	}
	if got := Load(h).All(); !reflect.DeepEqual(got, []Stored{stored()}) {
		t.Fatal(got)
	}
}
func TestACorruptFileMeansNoAutomationsAndIsKeptAside(t *testing.T) {
	h := core.NewHome(t.TempDir())
	for i, extra := range []string{"1e999", strings.Repeat("[", 130) + "0" + strings.Repeat("]", 130)} {
		bad := `{"version":1,"automations":[],"unknown":` + extra + `}`
		if err := os.WriteFile(h.AutomationsPath(), []byte(bad), 0600); err != nil {
			t.Fatal(err)
		}
		mode := []os.FileMode{0600, 0640}[i]
		if err := os.Chmod(h.AutomationsPath(), mode); err != nil {
			t.Fatal(err)
		}
		Load(h)

		if info, err := os.Stat(h.AutomationsPath() + ".corrupt"); err != nil || info.Mode().Perm() != mode {
			t.Fatal(info, err)
		}
		if data, err := os.ReadFile(h.AutomationsPath() + ".corrupt"); err != nil || string(data) != bad {
			t.Errorf("missing backup: %v", err)
		}
	}
	for _, bad := range []string{"{ not json", "[]", `{"version":1,"automations":[{"id":3}]}`, `{"version":1,"automations":[{}]}`} {
		if err := os.WriteFile(h.AutomationsPath(), []byte(bad), 0600); err != nil {
			t.Fatal(err)
		}
		s := Load(h)
		if len(s.All()) != 0 {
			t.Fatal(s.All())
		}
		for i := range 2 {
			if i == 1 {
				if err := s.Change(add); err != nil {
					t.Fatal(err)
				}
			}
			if data, err := os.ReadFile(h.AutomationsPath() + ".corrupt"); err != nil || string(data) != bad {
				t.Fatal(string(data), err)
			}
		}
	}
	other := core.NewHome(t.TempDir())
	if err := os.Mkdir(other.AutomationsPath(), 0700); err != nil {
		t.Fatal(err)
	}
	s := Load(other)
	if len(s.All()) != 0 || !core.IsKind(s.Change(add), core.IO) || len(s.All()) != 0 {
		t.Fatal(s.All())
	}
}
func TestRunsAreKeptNewestFirstAndAtMostFifty(t *testing.T) {
	var a Stored
	for i := range 60 {
		a.Record(StoredRun{At: int64(i)})
	}
	if len(a.Runs) != 50 || a.Runs[0].At != 59 || a.Runs[49].At != 10 {
		t.Fatal(a.Runs)
	}
}
func TestTheViewSaysWhenAScheduleFiresNextAndHidesPollStateOfSchedules(t *testing.T) {
	a := stored()
	a.LastPollAt = new(int64(5))
	a.LastPollProblem = new("issue")
	now := int64(1795860000000)
	view := func() proto.Automation {
		return a.View(now, time.UTC, nil, map[string]proto.SessionStatus{"s1": proto.SessionStatusReview})
	}
	v := view()
	if *v.NextRunAt != now+17*3600000 || v.TriggerText != "Every day at 03:00" || v.LastPollAt != nil || v.LastPollProblem != nil || *v.LastRun.SessionStatus != proto.SessionStatusReview {
		t.Fatal(v)
	}
	a.Enabled = false
	if view().NextRunAt != nil {
		t.Fatal()
	}
	a.Trigger = &proto.TriggerIssue{RepoID: "r"}
	if *view().LastPollAt != 5 || *view().LastPollProblem != "issue" {
		t.Fatal()
	}
}

func TestAutomationCopies(t *testing.T) {
	s := Load(core.NewHome(t.TempDir()))
	original := stored()
	if err := s.Change(func(list *[]Stored) error { *list = []Stored{original}; return nil }); err != nil {
		t.Fatal(err)
	}
	original.Seen[0] = 42
	s.All()[0].Seen[1] = 43
	*s.Get(original.ID).Runs[0].SessionID = "changed"
	if got := s.All(); !reflect.DeepEqual(got, []Stored{stored()}) {
		t.Fatal(got)
	}
}
