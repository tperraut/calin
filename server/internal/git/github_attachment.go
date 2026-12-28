package git

import (
	"bytes"
	"context"
	"strings"
	"unicode/utf8"

	"calin/internal/process"
)

const (
	maxAttachment        = 10 * mebibyte
	maxAttachmentHeaders = 64 << 10
	mebibyte             = 1 << 20
)

// AttachmentID names a file attached to an issue or a pull request.
type AttachmentID struct{ id string }

// ParseAttachmentID takes a UUID in any case.
func ParseAttachmentID(id string) (AttachmentID, bool) {
	if len(id) != 36 {
		return AttachmentID{}, false
	}
	for i := range len(id) {
		dash := i == 8 || i == 13 || i == 18 || i == 23
		if dash && id[i] != '-' || !dash && !isHex(id[i]) {
			return AttachmentID{}, false
		}
	}
	return AttachmentID{strings.ToLower(id)}, true
}

func isHex(b byte) bool {
	return '0' <= b && b <= '9' || 'a' <= b && b <= 'f' || 'A' <= b && b <= 'F'
}

// Attachment is the content of an attachment, false when it cannot be read or is over 10 MiB.
func (g GitHub) Attachment(ctx context.Context, id AttachmentID) ([]byte, bool) {
	ran, err := g.runBytes(ctx, "", process.Options{MaxStdout: maxAttachmentHeaders + maxAttachment + 1},
		"api", "--include", "https://github.com/user-attachments/assets/"+id.id)
	if err != nil || !ran.Status.Success() {
		return nil, false
	}
	return attachmentBody(ran.Stdout)
}

func attachmentBody(answer []byte) ([]byte, bool) {
	headers, _, ended := bytes.Cut(answer[:min(len(answer), maxAttachmentHeaders)], []byte("\r\n\r\n"))
	if !ended || !utf8.Valid(headers) || !bytes.HasPrefix(headers, []byte("HTTP/")) {
		return nil, false
	}
	status, _, _ := strings.Cut(string(headers), "\n")
	words := strings.Fields(status)
	body := answer[len(headers)+len("\r\n\r\n"):]
	if len(words) < 2 || words[1] != "200" || len(body) > maxAttachment {
		return nil, false
	}
	return body, true
}
