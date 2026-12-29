package server

import (
	"reflect"
	"strings"
	"testing"

	"calin/internal/proto"
)

func (m *managed) permission(id string, seq uint64) (proto.PermissionRequest, uint64) {
	m.t.Helper()
	e := m.eventAfter(id, seq, func(b proto.EventBody) bool { _, ok := b.(*proto.EventPermissionRequested); return ok })
	wait := m.eventAfter(id, e.Seq, func(b proto.EventBody) bool {
		v, ok := b.(*proto.EventSessionStatus)
		return ok && v.Status == "waiting"
	})
	return e.Body.(*proto.EventPermissionRequested).Request, wait.Seq
}

func TestPermissionAnswers(t *testing.T) {
	m := manage(t, managedOptions{})
	id := m.create(`{"prompt":"ask me","permission_mode":"ask"}`).ID
	first, seq := m.permission(id, 0)
	equal(t, m.waitStatus(id, "waiting").Session.PermissionMode, "ask")
	base := "/sessions/" + id + "/permissions/"
	path := base + first.ID
	const allow = `{"decision":"allow"}`
	for _, bad := range []string{"{}", `{"decision":"maybe"}`, `"allow"`} {
		m.expect(400, "POST", path, bad)
	}
	m.expect(404, "POST", base+"nope", allow)
	m.expect(404, "POST", strings.Replace(path, id, unknownSession, 1), allow)
	m.expect(202, "POST", path, `{"decision":"deny","message":"not now"}`)
	m.expect(409, "POST", path, allow)
	second, _ := m.permission(id, seq)
	equal(t, first.ID != second.ID, true)
	m.expect(202, "POST", base+second.ID, allow)
	m.review(id)
	var answers []proto.EventPermissionResolved
	for _, e := range getOne[proto.ConversationSnapshot](m, "/sessions/"+id+"/conversation?full=true").Events {
		if v, ok := e.Body.(*proto.EventPermissionResolved); ok {
			answers = append(answers, *v)
		}
	}
	equal(t, reflect.DeepEqual(answers, []proto.EventPermissionResolved{{RequestID: first.ID, Decision: "deny", By: "user", Message: new("not now")}, {RequestID: second.ID, Decision: "allow", By: "user"}}), true)
}

func TestAllowSession(t *testing.T) {
	m := manage(t, managedOptions{})
	id := m.create(`{"prompt":"ask me","permission_mode":"ask"}`).ID
	req, _ := m.permission(id, 0)
	m.expect(202, "POST", "/sessions/"+id+"/permissions/"+req.ID, `{"decision":"allow_session"}`)
	tools, err := m.manager.Store().AllowedTools(t.Context(), id)
	check(t, err)
	equal(t, len(tools), 1)
	equal(t, tools[0], req.ToolName)
}

func TestInterruptSession(t *testing.T) {
	m := manage(t, managedOptions{})
	id := m.create(`{"prompt":"interrupt me","permission_mode":"ask"}`).ID
	req, seq := m.permission(id, 0)
	base := "/sessions/" + id
	m.expect(409, "POST", base+"/archive", "")
	m.expect(202, "POST", base+"/interrupt", "")
	m.review(id)
	e := m.eventAfter(id, seq, func(b proto.EventBody) bool { _, ok := b.(*proto.EventPermissionResolved); return ok })
	a := e.Body.(*proto.EventPermissionResolved)
	equal(t, a.RequestID, req.ID)
	equal(t, a.Decision, "deny")
	equal(t, a.By, "expired")
	equal(t, strings.Contains(*a.Message, "turn ended"), true)
	m.expect(409, "POST", base+"/permissions/"+req.ID, `{"decision":"allow"}`)
	m.expect(409, "POST", base+"/interrupt", "")
	m.expect(202, "POST", base+"/stop", "")
	m.expect(409, "POST", base+"/interrupt", "")
	m.expect(404, "POST", "/sessions/"+unknownSession+"/interrupt", "")
}

func TestArchiveSession(t *testing.T) {
	m := manage(t, managedOptions{})
	id := m.create(`{"prompt":"archive me"}`).ID
	m.review(id)
	base := "/sessions/" + id
	for range 2 {
		m.expect(204, "POST", base+"/archive", "")
	}
	equal(t, getList[proto.Session](m, "/sessions")[0].Archived, true)
	m.expect(409, "POST", base+"/messages", `{"text":"again"}`)
	m.expect(204, "POST", base+"/unarchive", "")
	equal(t, m.detail(id).Session.Archived, false)
	status(t, call(m, "POST", apiRoot+base+"/archive", ""), 403)
}

func TestPinSession(t *testing.T) {
	m := manage(t, managedOptions{})
	id := m.create(`{"prompt":"pin me"}`).ID
	base := "/sessions/" + id
	for range 2 {
		m.expect(204, "POST", base+"/pin", "")
	}
	equal(t, getList[proto.Session](m, "/sessions")[0].Pinned, true)
	d := m.review(id)
	equal(t, d.Session.Pinned, true)
	m.expect(204, "POST", base+"/unpin", "")
	after := m.detail(id)
	equal(t, after.Session.Pinned, false)
	equal(t, after.Session.HeadSeq, d.Session.HeadSeq+1)
	m.expect(404, "POST", "/sessions/"+unknownSession+"/pin", "")
}

func TestAutoResumeAndAdvisor(t *testing.T) {
	m := manage(t, managedOptions{})
	plain := m.create(`{"prompt":"plain"}`)
	equal(t, plain.Advisor == nil && plain.AutoResume == nil, true)
	s := m.create(`{"prompt":"ask","advisor":true,"auto_resume":false}`)
	equal(t, *s.Advisor, true)
	equal(t, *s.AutoResume, false)
	for name, body := range map[string]string{"advisor": `{"enabled":false}`, "auto-resume": `{"enabled":true}`} {
		path := "/sessions/" + s.ID + "/" + name
		m.expect(204, "PUT", path, body)
		m.expect(400, "PUT", path, `{"enabled":"yes"}`)
		m.expect(404, "PUT", "/sessions/nosuch/"+name, body)
	}
	d := m.detail(s.ID)
	equal(t, *d.Session.Advisor, false)
	equal(t, *d.Session.AutoResume, true)
}

func TestSelectModel(t *testing.T) {
	m := manage(t, managedOptions{})
	s := m.create(`{"prompt":"go","model":"mock-1"}`)
	equal(t, *s.SelectedModel, "mock-1")
	m.review(s.ID)
	path := "/sessions/" + s.ID
	for _, bad := range []string{"{}", `{"model":1}`, `{"model":"--help"}`, `{"model":""}`} {
		m.expect(400, "PUT", path+"/model", bad)
	}
	for _, model := range []string{`"mock-2"`, "null"} {
		m.expect(204, "PUT", path+"/model", `{"model":`+model+"}")
		lead := getList[proto.TeamMember](m, path+"/team")[0]
		equal(t, *lead.Model, "mock-1")
		if model == "null" {
			equal(t, lead.SelectedModel == nil, true)
		} else {
			equal(t, *lead.SelectedModel, "mock-2")
		}
	}
}

func TestSetEffort(t *testing.T) {
	m := manage(t, managedOptions{})
	s := m.create(`{"prompt":"think","effort":"xhigh"}`)
	equal(t, *s.Effort, "xhigh")
	m.review(s.ID)
	path := "/sessions/" + s.ID + "/effort"
	m.expect(204, "PUT", path, `{"effort":"low"}`)
	d := m.detail(s.ID)
	equal(t, *d.Session.Effort, "low")
	equal(t, *d.Agents[0].Effort, "low")
	m.expect(400, "PUT", path, `{"effort":"max"}`)
	m.expect(400, "POST", "/sessions", `{"prompt":"think","effort":"max"}`)
}

func TestRenameSession(t *testing.T) {
	m := manage(t, managedOptions{})
	path := "/sessions/" + m.create(`{"prompt":"rename me"}`).ID + "/title"
	m.expect(204, "PUT", path, `{"title":" Export as PDF "}`)
	equal(t, getList[proto.Session](m, "/sessions")[0].Title, "Export as PDF")
	for _, bad := range []string{`{"title":" "}`, `{"title":"two\nlines"}`} {
		m.expect(400, "PUT", path, bad)
	}
}

func TestResumeSession(t *testing.T) {
	m := manage(t, managedOptions{})
	id := m.create(`{"prompt":"resume me"}`).ID
	m.review(id)
	base := "/sessions/" + id
	m.expect(202, "POST", base+"/stop", "")
	m.waitStatus(id, "cancelled")
	for _, body := range []string{"", " \n", "{}"} {
		m.expect(409, "POST", base+"/resume", body)
	}
	m.expect(400, "POST", base+"/resume", `"not an object"`)
	m.expect(202, "POST", base+"/resume", `{"runner":"codex","model":"gpt-6"}`)
	d := m.review(id)
	var leads []proto.Agent
	for _, a := range d.Agents {
		if a.Role == "lead" {
			leads = append(leads, a)
		}
	}
	equal(t, len(leads), 2)
	equal(t, *leads[1].Model, "gpt-6")
	equal(t, *d.Session.SelectedModel, "gpt-6")
}

func TestAResumeBodyOfOneByteIsRead(t *testing.T) {
	m := manage(t, managedOptions{})
	id := m.create(`{"prompt":"resume me"}`).ID
	m.review(id)
	m.expect(202, "POST", "/sessions/"+id+"/stop", "")
	m.waitStatus(id, "cancelled")
	m.expect(400, "POST", "/sessions/"+id+"/resume", "{")
}
