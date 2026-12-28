package proto

import "strings"

// What an artifact is, by its file name (design spec, "Artifacts").
type ArtifactKind string

const (

	// `.md`, `.markdown`: a report, a plan.
	ArtifactKindMarkdown ArtifactKind = "markdown"

	// `.html`, `.htm`: a page, such as an archify graph.
	ArtifactKindHtml ArtifactKind = "html"

	// `.svg`.
	ArtifactKindSvg ArtifactKind = "svg"

	// `.png`, `.jpg`, `.jpeg`, `.gif`, `.webp`.
	ArtifactKindImage ArtifactKind = "image"
)

// A file a session produced that the Artifacts view shows. It names the
// file by where it lives, never by an absolute path.
type Artifact struct {
	// The session whose files these are: the task's own, or one it dispatched.
	SessionID    string `json:"session_id"`
	SessionTitle string `json:"session_title"`

	// The repo of that session the file is in. Absent for the session's own
	// work folder, where a session with no repo works.
	SessionRepoID *string `json:"session_repo_id"`

	// The repo's name; absent with `session_repo_id`.
	Repo *string `json:"repo"`

	// Relative to the repo root (or the work folder), with `/` separators.
	Path string       `json:"path"`
	Kind ArtifactKind `json:"kind"`

	// Bytes.
	Size uint64 `json:"size"`

	// Last modification, in Unix milliseconds.
	Modified int64 `json:"modified"`

	// Meant for the user to open; `false` for any other file the agents left
	// (workspace spec, section 7).
	ForUser bool `json:"for_user" wire:"default"`
}

type artifactType struct {
	kind        ArtifactKind
	contentType string
}

func lookupArtifact(name string) (artifactType, bool) {
	dot := strings.LastIndexByte(name, '.')
	if dot < 0 {
		return artifactType{}, false
	}
	switch strings.ToLower(name[dot+1:]) {
	case "md", "markdown":
		return artifactType{ArtifactKindMarkdown, "text/plain; charset=utf-8"}, true
	case "html", "htm":
		return artifactType{ArtifactKindHtml, "text/html; charset=utf-8"}, true
	case "svg":
		return artifactType{ArtifactKindSvg, "image/svg+xml"}, true
	case "png":
		return artifactType{ArtifactKindImage, "image/png"}, true
	case "jpg", "jpeg":
		return artifactType{ArtifactKindImage, "image/jpeg"}, true
	case "gif":
		return artifactType{ArtifactKindImage, "image/gif"}, true
	case "webp":
		return artifactType{ArtifactKindImage, "image/webp"}, true
	default:
		return artifactType{}, false
	}
}

// ArtifactKindOf is the kind of the file called name, from its extension alone, in any letter
// case; false when it is not one the Artifacts view shows.
func ArtifactKindOf(name string) (ArtifactKind, bool) {
	found, ok := lookupArtifact(name)
	return found.kind, ok
}

// ArtifactContentType is the Content-Type the file is served with: fixed by the extension, never
// taken from the file.
func ArtifactContentType(name string) (string, bool) {
	found, ok := lookupArtifact(name)
	return found.contentType, ok
}
