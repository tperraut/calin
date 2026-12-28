package git

import (
	"strings"
	"unicode/utf8"

	"calin/internal/proto"
	"calin/internal/text"
)

const (
	// maxPatchFiles is how many changed files a diff lists at most.
	maxPatchFiles = 200

	// maxPatchBytes is how much patch text a diff keeps at most, all files together.
	maxPatchBytes = mebibyte
)

// ParsePullRequestDiff splits the unified patch `gh pr diff` prints into one entry per file. At
// most 200 files and 1 MiB of patch text are kept; the first file that does not fit, and every one
// after it, is left out (Truncated).
//
// Everything in it is outside input: paths and lines are kept as text and never used to reach the
// disk.
func ParsePullRequestDiff(patch string) proto.PullRequestDiff {
	return parsePatch(patch, maxPatchFiles, maxPatchBytes)
}

func parsePatch(patch string, maxFiles, maxBytes int) proto.PullRequestDiff {
	diff := proto.PullRequestDiff{Files: []proto.PullRequestFileDiff{}}
	kept := 0
	add := func(section *patchSection) (fits bool) {
		file := section.file()
		if len(diff.Files) >= maxFiles || kept+len(file.Patch) > maxBytes {
			diff.Truncated = true
			return false
		}
		kept += len(file.Patch)
		diff.Files = append(diff.Files, file)
		return true
	}
	var current *patchSection
	for _, line := range lines(patch) {
		if current != nil && current.takeContent(line) {
			continue
		}
		if header, starts := strings.CutPrefix(line, "diff --git "); starts {
			if current != nil && !add(current) {
				return diff
			}
			current = &patchSection{header: header}
		} else if current != nil {
			current.takeHeader(line)
		}
	}
	if current != nil {
		add(current)
	}
	return diff
}

// patchSection is what is known of the file whose part of a patch is being read.
type patchSection struct {
	header string

	// The paths of the `---` and `+++` lines and of a rename; nil until known.
	old, new, renamedFrom, renamedTo *string

	added, deleted, binary bool

	hunks                    strings.Builder
	addedLines, removedLines uint32

	// Lines of the current hunk still to read, on the old and the new side. A line inside a hunk
	// is content whatever it starts with, so the counts tell a removed `-- x` from a header.
	oldLeft, newLeft uint32
}

func (s *patchSection) file() proto.PullRequestFileDiff {
	status := proto.ChangeStatusModified
	switch {
	case s.renamedFrom != nil:
		status = proto.ChangeStatusRenamed
	case s.added:
		status = proto.ChangeStatusAdded
	case s.deleted:
		status = proto.ChangeStatusDeleted
	}
	return proto.PullRequestFileDiff{
		Path:    s.path(),
		OldPath: s.renamedFrom,
		Status:  status,
		Added:   s.addedLines,
		Removed: s.removedLines,
		Binary:  s.binary,
		Patch:   s.hunks.String(),
	}
}

func (s *patchSection) path() string {
	for _, path := range []*string{s.renamedTo, s.new, s.old} {
		if path != nil {
			return *path
		}
	}
	if path, ok := headerPath(s.header); ok {
		return path
	}
	return s.header
}

func (s *patchSection) keep(line string) {
	s.hunks.WriteString(line)
	s.hunks.WriteByte('\n')
}

// takeContent takes line when it is in a hunk. A hunk whose counts promise more than the patch has
// ends at the first line that is no content.
func (s *patchSection) takeContent(line string) bool {
	if line != "" && !strings.ContainsRune(` +-\`, rune(line[0])) {
		s.oldLeft, s.newLeft = 0, 0
	}
	if s.oldLeft == 0 && s.newLeft == 0 {
		return false
	}
	switch {
	case strings.HasPrefix(line, "-"):
		s.oldLeft -= min(s.oldLeft, 1)
		s.removedLines++
	case strings.HasPrefix(line, "+"):
		s.newLeft -= min(s.newLeft, 1)
		s.addedLines++
	case strings.HasPrefix(line, `\`):
	default:
		// A space, or a blank line from a tool that trimmed it.
		s.oldLeft -= min(s.oldLeft, 1)
		s.newLeft -= min(s.newLeft, 1)
	}
	s.keep(line)
	return true
}

func (s *patchSection) takeHeader(line string) {
	key, value := line, ""
	for _, prefix := range []string{"rename from ", "rename to ", "--- ", "+++ "} {
		if rest, has := strings.CutPrefix(line, prefix); has {
			key, value = prefix, rest
		}
	}
	switch {
	case strings.HasPrefix(line, "@@ "):
		if old, new, ok := hunkCounts(line); ok {
			s.oldLeft, s.newLeft = old, new
			s.keep(line)
		}
	case strings.HasPrefix(line, `\`) && s.hunks.Len() > 0:
		// "\ No newline at end of file" after the last line of a hunk.
		s.keep(line)
	case strings.HasPrefix(line, "new file mode"):
		s.added = true
	case strings.HasPrefix(line, "deleted file mode"):
		s.deleted = true
	case key == "rename from ":
		s.renamedFrom = new(unquote(value))
	case key == "rename to ":
		s.renamedTo = new(unquote(value))
	case key == "--- ":
		s.old = sidePath(value, "a/")
	case key == "+++ ":
		s.new = sidePath(value, "b/")
	case strings.HasPrefix(line, "Binary files "), strings.HasPrefix(line, "GIT binary patch"):
		s.binary = true
	}
}

// hunkCounts are the line counts of `@@ -12,5 +12,7 @@ context`; a count left out is one line.
func hunkCounts(line string) (old, new uint32, ok bool) {
	count := func(span string) (uint32, bool) {
		if _, lines, has := strings.Cut(span, ","); has {
			return parseUint32(lines)
		}
		return 1, true
	}
	parts := strings.Split(strings.TrimPrefix(line, "@@ "), " ")
	if len(parts) < 2 || !strings.HasPrefix(parts[0], "-") || !strings.HasPrefix(parts[1], "+") {
		return 0, 0, false
	}
	old, okOld := count(parts[0][1:])
	new, okNew := count(parts[1][1:])
	return old, new, okOld && okNew
}

// sidePath is the path of a `---` or `+++` line, without its `a/` or `b/`; nil for `/dev/null`.
func sidePath(side, prefix string) *string {
	path := unquote(side)
	if path == "/dev/null" {
		return nil
	}
	return new(strings.TrimPrefix(path, prefix))
}

// headerPath is the path of `a/P b/P`, the header of a file that was not renamed: the two halves
// are alike, so the middle is found by length. It falls back to the last ` b/` for any other shape.
func headerPath(header string) (string, bool) {
	const middle = " b/"
	if body, plain := strings.CutPrefix(header, "a/"); plain {
		length := len(body) - len(middle)
		if length < 0 {
			return "", false
		}
		if path := body[:length/2]; length%2 == 0 {
			if !utf8.ValidString(path) {
				return "", false
			}
			if body == path+middle+path {
				return path, true
			}
		}
	}
	if at := strings.LastIndex(header, ` "b/`); at >= 0 {
		return strings.CutPrefix(unquote(header[at+1:]), "b/")
	}
	at := strings.LastIndex(header, middle)
	if at < 0 {
		return "", false
	}
	return header[at+len(middle):], true
}

// unquote reads a path as git prints it: plain (git ends one with a space in it by a tab), or in
// double quotes with C escapes, bytes in octal.
func unquote(path string) string {
	inner, opened := strings.CutPrefix(path, `"`)
	inner, closed := strings.CutSuffix(inner, `"`)
	if !opened || !closed {
		return strings.TrimRight(path, "\t")
	}
	var out []byte
	for i := 0; i < len(inner); i++ {
		if inner[i] != '\\' {
			out = append(out, inner[i])
			continue
		}
		if i++; i == len(inner) {
			break
		}
		switch c := inner[i]; {
		case c == 'n':
			out = append(out, '\n')
		case c == 't':
			out = append(out, '\t')
		case isOctal(c):
			value := c - '0'
			for range 2 {
				if i+1 == len(inner) || !isOctal(inner[i+1]) {
					break
				}
				i++
				value = value*8 + inner[i] - '0'
			}
			out = append(out, value)
		default:
			out = append(out, c)
		}
	}
	return text.Lossy(out)
}

func isOctal(c byte) bool { return '0' <= c && c <= '7' }
