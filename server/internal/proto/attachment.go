package proto

import "strings"

// A file the user gave the agent with a message (workspace spec, section 1).
type Attachment struct {
	// ULID.
	ID string `json:"id"`

	// The file name, sanitised: one path segment, safe characters only.
	Name string `json:"name"`

	// What the server recognised the bytes as, never what the browser
	// claimed: `image/png`, `image/jpeg`, `image/gif`, `image/webp`,
	// `application/pdf` or `text/plain; charset=utf-8`.
	ContentType string `json:"content_type"`

	// In bytes.
	Size uint64 `json:"size"`
}

// IsImage is true for the types the transcript shows as a picture.
func (a Attachment) IsImage() bool {
	return strings.HasPrefix(a.ContentType, "image/")
}
