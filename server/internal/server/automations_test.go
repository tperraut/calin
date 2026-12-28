package server

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"calin/internal/proto"
)

func TestAutomations(t *testing.T) {
	m := manage(t, managedOptions{})
	const path = "/automations"
	equal(t, len(getList[proto.Automation](m, path)), 0)
	schedule := func(name string, enabled bool) string {
		return fmt.Sprintf(`{"name":%q,"enabled":%t,"trigger":{"kind":"schedule","cron":"0 8 * * 1-5"},"session":{"prompt":"Triage on {{date}}","permission_mode":"autonomous"}}`, name, enabled)
	}
	wrong := strings.NewReplacer(" * 1-5", " *", "autonomous", "ask").Replace(schedule(" ", false))
	err := m.expect(400, "POST", path, wrong).Body.String()
	for _, problem := range []string{"name", "schedule", "permission mode"} {
		equal(t, strings.Contains(err, problem), true)
	}
	m.expect(400, "POST", path, `{"name":"x"}`)
	create := func(body string) proto.Automation {
		return read[proto.Automation](t, m.expect(201, "POST", path, body), 201)
	}
	a := create(schedule("Weekdays", false))
	equal(t, a.TriggerText, "Every weekday at 08:00")
	equal(t, a.Enabled, false)
	one := path + "/" + a.ID
	equal(t, reflect.DeepEqual(getOne[proto.Automation](m, one), a), true)
	m.expect(404, "GET", path+"/nope", "")
	changed := read[proto.Automation](t, m.expect(200, "PUT", one, schedule("Weekday mornings", true)), 200)
	equal(t, changed.Name, "Weekday mornings")
	equal(t, changed.NextRunAt != nil, true)
	m.expect(400, "PUT", one, schedule("", true))
	m.expect(404, "PUT", path+"/nope", schedule("x", true))
	equal(t, reflect.DeepEqual(getList[proto.Automation](m, path), []proto.Automation{changed}), true)
	asks := create(strings.Replace(schedule("Asks", false), "autonomous", "accept_edits", 1))
	runPath := path + "/" + asks.ID + "/run"
	run := read[proto.AutomationRun](t, m.expect(201, "POST", runPath, "{}"), 201)
	equal(t, run.Cause, "manual")
	equal(t, run.Outcome, "started")
	m.expect(409, "POST", runPath, "{}")
	m.expect(400, "POST", runPath, "[]")
	m.expect(400, "POST", runPath, `{"number":3}`)
	m.expect(404, "POST", path+"/nope/run", "{}")
	runs := getList[proto.AutomationRun](m, runPath+"s")
	equal(t, len(runs), 1)
	equal(t, runs[0].ID, run.ID)
	equal(t, runs[0].SessionStatus != nil, true)
	m.expect(404, "GET", path+"/nope/runs", "")
	issues := create(fmt.Sprintf(`{"name":"Issues","enabled":false,"trigger":{"kind":"issue","repo_id":%q,"label":"agent"},"session":{"prompt":"Fix #{{number}}: {{title}}","permission_mode":"autonomous"}}`, m.repo("api").ID))
	equal(t, issues.TriggerText, "New issue labelled `agent` in api")
	issuePath := path + "/" + issues.ID + "/run"
	m.expect(400, "POST", issuePath, "{}")
	m.expect(404, "POST", issuePath, `{"number":99}`)
	started := read[proto.AutomationRun](t, m.expect(201, "POST", issuePath, `{"number":2}`), 201)
	s := m.detail(*started.SessionID).Session
	equal(t, s.Issue.Number, 2)
	equal(t, *s.AutomationID, issues.ID)
	m.expect(204, "DELETE", path+"/"+asks.ID, "")
	m.expect(404, "DELETE", path+"/"+asks.ID, "")
	equal(t, *m.detail(*run.SessionID).Session.AutomationID, asks.ID)
	m.expect(202, "POST", "/sessions/"+*run.SessionID+"/stop", "")
}

func TestCronPreview(t *testing.T) {
	m := manage(t, managedOptions{})
	const path = "/automations/cron"
	preview := getOne[proto.CronPreview](m, path+"?expr=*/15%20*%20*%20*%20*")
	equal(t, *preview.Text, "Every 15 minutes")
	equal(t, len(preview.Next), 5)
	for i := range 4 {
		equal(t, preview.Next[i+1]-preview.Next[i], 15*60*1000)
	}
	equal(t, preview.Problem == nil, true)
	for _, query := range []string{"?expr=0%2025%20*%20*%20*", "?expr=", ""} {
		bad := getOne[proto.CronPreview](m, path+query)
		equal(t, bad.Text == nil && len(bad.Next) == 0 && bad.Problem != nil, true)
	}
}
