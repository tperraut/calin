package server

import (
	"errors"
	"io"
	"net/url"
	"os"
	"strings"

	"calin/internal/proto"
)

func (r *request) uploadAttachment() response {
	q := r.query()
	name := q.text("name")
	if q.bad.code != 0 {
		return q.bad
	}
	data, err := io.ReadAll(r.Body)
	if errors.Is(err, os.ErrDeadlineExceeded) {
		return failure(408, "the upload took too long to arrive")
	}
	if err != nil {
		return attachmentTooLarge()
	}
	attachment, err := r.app.manager.StageAttachment(name, data)
	return result(201, &attachment, err)
}

func (r *request) unstageAttachment() response {
	if bad := r.redeem(&proto.ConfirmForgetAttachment{AttachmentID: r.id()}); bad.code != 0 {
		return bad
	}
	return noContent(r.app.manager.UnstageAttachment(r.id()))
}

func (r *request) deleteAttachment() response {
	id := r.PathValue("attachment_id")
	if bad := r.redeem(&proto.ConfirmDeleteAttachment{SessionID: r.id(), AttachmentID: id}); bad.code != 0 {
		return bad
	}
	return noContent(r.app.manager.DeleteAttachment(r.change(), r.id(), id))
}

func (r *request) getAttachment() response {
	attachment, data, err := r.app.manager.Attachment(r.Context(), r.id(), r.PathValue("attachment_id"))
	if err != nil {
		return coreFailure(err)
	}
	typ := headerASCII(attachment.ContentType)
	if typ == "" {
		typ = "application/octet-stream"
	}
	return r.download(typ, data, disposition(attachment), "default-src 'none'; sandbox")
}

func disposition(a proto.Attachment) string {
	kind := "attachment"
	if a.IsImage() {
		kind = "inline"
	}
	ascii := strings.Map(func(c rune) rune {
		if c < ' ' || c > '~' || c == '"' || c == '\\' {
			return '_'
		}
		return c
	}, a.Name)
	encoded := strings.NewReplacer("+", "%20", "~", "%7E").Replace(url.QueryEscape(a.Name))
	return kind + `; filename="` + ascii + `"; filename*=UTF-8''` + encoded
}

func (r *request) githubAttachment() response {
	const refusal = "GitHub images can only be loaded from Calin"
	for _, site := range r.Header.Values("Sec-Fetch-Site") {
		if site != "same-origin" && site != "none" {
			return failure(403, refusal)
		}
	}
	if len(r.Header.Values("Origin")) != 0 && !r.fromApp() {
		return failure(403, refusal)
	}
	typ, data, err := r.app.manager.GitHubAttachment(r.Context(), r.id())
	if err != nil {
		return coreFailure(err)
	}
	r.out.Set("Cross-Origin-Resource-Policy", "same-origin")
	return r.download(typ, data, "inline", "default-src 'none'; sandbox; style-src 'unsafe-inline'; font-src data:; frame-ancestors 'none'; base-uri 'none'")
}
