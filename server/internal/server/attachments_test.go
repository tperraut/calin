package server

import (
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"calin/internal/core/workspace"
	"calin/internal/proto"
)

func (m *managed) confirmation(action string) string {
	m.t.Helper()
	return read[proto.Confirmation](m.t, m.expect(201, "POST", "/confirmations", action), 201).Token
}

func (m *managed) confirmed(code int, method, path, action, body string) *httptest.ResponseRecorder {
	m.t.Helper()
	return m.expect(code, method, path, body, proto.ConfirmHeader, m.confirmation(action))
}

func TestGithubImages(t *testing.T) {
	m := manage(t, managedOptions{})
	const base = "/github/attachments/"
	const path = base + "ab12cdef-1234-4321-9012-abcdef123456"
	status(t, call(m, "GET", apiRoot+path, "", "Accept", "image/*", "Sec-Fetch-Site", "same-origin"), 403)
	image := m.expect(200, "GET", path, "", "Accept", "image/*", "Sec-Fetch-Site", "same-origin")
	equal(t, strings.Contains(image.Body.String(), "<svg "), true)
	equal(t, image.Header().Get("Cross-Origin-Resource-Policy"), "same-origin")
	inert(t, image, "image/svg+xml", "inline", "default-src 'none'; sandbox; style-src 'unsafe-inline'; font-src data:; frame-ancestors 'none'; base-uri 'none'")
	for _, site := range []string{"cross-site", "same-site"} {
		m.expect(403, "GET", path, "", "Sec-Fetch-Site", "same-origin", "Sec-Fetch-Site", site)
	}
	status(t, call(m, "GET", apiRoot+path, "", append([]string{"Origin", "https://evil.example"}, m.browser[4:]...)...), 403)
	for _, bad := range []string{"https%3A%2F%2Fevil.example", "ab12cdef-1234-4321-9012-abcdef12345g", "ab12cdef1234-4321-9012-abcdef123456", "ab12cdef-1234-4321-9012-abcdef123456%2Fother"} {
		m.expect(400, "GET", base+bad, "")
	}
}

func (m *managed) stage(name, body string) proto.Attachment {
	m.t.Helper()
	return read[proto.Attachment](m.t, m.expect(201, "POST", "/attachments?name="+name, body), 201)
}

func TestAttachmentFiles(t *testing.T) {
	m := manage(t, managedOptions{})
	const png = "\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR"
	page := m.stage("..%2Fevil.svg", "<svg onload=alert(1)>")
	equal(t, page.Name, "evil.svg")
	equal(t, page.ContentType, "text/plain; charset=utf-8")
	shot := m.stage("shot%20one.png", png)
	equal(t, shot.ContentType, "image/png")
	req := httptest.NewRequest("POST", apiRoot+"/attachments?name=a.bin", strings.NewReader("\x7fELF\x02\x01\x00\x00"))
	req.Host = local
	req.Header.Set("Content-Type", "image/png")
	w := httptest.NewRecorder()
	m.ServeHTTP(w, req)
	status(t, w, 400)
	m.expect(400, "POST", "/attachments?name=empty.txt", "")
	id := m.create(fmt.Sprintf(`{"prompt":"look","attachments":[%q,%q]}`, page.ID, shot.ID)).ID
	base := "/sessions/" + id + "/attachments/"
	path := base + shot.ID
	image := m.expect(200, "GET", path, "")
	equal(t, image.Body.String(), png)
	inert(t, image, "image/png", `inline; filename="shot one.png"; filename*=UTF-8''shot%20one.png`, "default-src 'none'; sandbox")
	svg := m.expect(200, "GET", base+page.ID, "")
	inert(t, svg, "text/plain; charset=utf-8", `attachment; filename="evil.svg"; filename*=UTF-8''evil.svg`, "default-src 'none'; sandbox")
	m.expect(404, "GET", base+"..%2F..%2Fcalin.db", "")
	m.expect(404, "GET", base+unknownSession, "")
	for _, other := range []string{unknownSession, m.create(`{"prompt":"other"}`).ID} {
		m.expect(404, "GET", "/sessions/"+other+"/attachments/"+shot.ID, "")
	}
	m.expect(403, "DELETE", path, "")
	action := fmt.Sprintf(`{"action":"delete_attachment","session_id":%q,"attachment_id":%q}`, id, shot.ID)
	m.confirmed(204, "DELETE", path, action, "")
	m.expect(404, "GET", path, "")
	m.confirmed(404, "DELETE", path, action, "")
}

func TestStagedUploads(t *testing.T) {
	m := manage(t, managedOptions{})
	m.expect(413, "POST", "/attachments?name=big.txt", strings.Repeat("a", workspace.MaxAttachmentBytes+1))
	note := m.stage("note.txt", "hello")
	path := "/attachments/" + note.ID
	m.expect(403, "DELETE", path, "")
	action := fmt.Sprintf(`{"action":"forget_attachment","attachment_id":%q}`, note.ID)
	m.confirmed(204, "DELETE", path, action, "")
	m.confirmed(404, "DELETE", path, action, "")
	id := m.create(`{"prompt":"start"}`).ID
	m.review(id)
	messages := "/sessions/" + id + "/messages"
	m.expect(400, "POST", messages, fmt.Sprintf(`{"text":"x","attachments":[%q]}`, note.ID))
	m.expect(400, "POST", messages, `{"text":"","attachments":[]}`)
	fresh := m.stage("note.txt", "hello")
	m.expect(202, "POST", messages, fmt.Sprintf(`{"text":"","attachments":[%q]}`, fresh.ID))
	var ids []string
	for i := range 11 {
		ids = append(ids, fmt.Sprintf("%q", m.stage(fmt.Sprintf("%d.txt", i), "x").ID))
	}
	m.expect(400, "POST", messages, `{"text":"many","attachments":[`+strings.Join(ids, ",")+"]}")
}
