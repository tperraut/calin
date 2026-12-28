package git

import (
	"bytes"
	"strconv"
	"strings"

	"calin/internal/proto"
	"calin/internal/text"
)

// changedPaths are the entries of a diff, by path.
type changedPaths map[string]*changedPath

type changedPath struct {
	file proto.ChangedFile

	// oldBlob is the id of its blob at the base.
	oldBlob string

	// unverified means git listed the path as modified without reading it: its index entry is out
	// of date, which a mere `touch` causes. The content may be identical.
	unverified bool

	// counted means line counts were reported.
	counted bool
}

// count records line counts as git prints them; `-` for both marks a binary file.
func (c *changedPath) count(added, removed string) {
	c.counted = true
	plus, plusErr := strconv.ParseUint(added, 10, 32)
	minus, minusErr := strconv.ParseUint(removed, 10, 32)
	if plusErr != nil || minusErr != nil {
		c.file.Binary = true
		return
	}
	c.file.Added, c.file.Removed = uint32(plus), uint32(minus)
}

// parseDiff parses `git diff-index --raw --numstat -z`: all raw records, then all numstat records.
func parseDiff(out []byte) (changedPaths, error) {
	files := changedPaths{}
	for records := (diffFields{out}); len(records.rest) > 0; {
		field, _ := records.next()
		raw, isRaw := strings.CutPrefix(field, ":")
		switch {
		case field == "":
		case isRaw:
			change, ok := records.raw(raw)
			if !ok {
				return nil, errMalformedDiff
			}
			files[change.file.Path] = change
		default:
			path, added, removed, ok := records.numstat(field)
			if change := files[path]; ok && change != nil {
				change.count(added, removed)
				continue
			}
			return nil, errMalformedDiff
		}
	}
	return files, nil
}

// errMalformedDiff is diff output that is not what git writes.
var errMalformedDiff = &CommandError{"git diff-index --raw --numstat -z", "unexpected output"}

// diffFields reads NUL-terminated fields.
type diffFields struct{ rest []byte }

func (f *diffFields) next() (string, bool) {
	field, rest, ended := bytes.Cut(f.rest, []byte{0})
	f.rest = rest
	return text.Lossy(field), ended || len(field) > 0
}

// raw reads `<old mode> <new mode> <old id> <new id> <status><score>`, then the path, or the old
// and the new path for a rename or a copy.
func (f *diffFields) raw(record string) (*changedPath, bool) {
	parts := strings.Split(record, " ")
	if len(parts) != 5 || parts[4] == "" {
		return nil, false
	}
	oldMode, newMode, oldBlob, newBlob, code := parts[0], parts[1], parts[2], parts[3], parts[4][0]
	path, ok := f.next()
	if !ok {
		return nil, false
	}
	change := &changedPath{file: proto.ChangedFile{Path: path}, oldBlob: oldBlob}
	switch code {
	case 'R':
		change.file.Status, change.file.OldPath = proto.ChangeStatusRenamed, &path
		change.file.Path, ok = f.next()
	// Copies are not asked for; should git report one, it is a new file.
	case 'C':
		change.file.Status = proto.ChangeStatusAdded
		change.file.Path, ok = f.next()
	case 'A':
		change.file.Status = proto.ChangeStatusAdded
	case 'D':
		change.file.Status = proto.ChangeStatusDeleted
	// Content, mode or type changed, or the path is in a merge conflict.
	default:
		change.file.Status = proto.ChangeStatusModified
	}
	// An all-zero id stands for "whatever is on disk".
	change.unverified = code == 'M' && oldMode == newMode && strings.Trim(newBlob, "0") == ""
	return change, ok
}

// numstat reads `<added>\t<removed>\t<path>`, or with an empty path followed by the old and the
// new path.
func (f *diffFields) numstat(record string) (path, added, removed string, ok bool) {
	parts := strings.SplitN(record, "\t", 3)
	if len(parts) < 3 {
		return "", "", "", false
	}
	path, ok = parts[2], true
	if path == "" {
		if _, ok = f.next(); ok {
			path, ok = f.next()
		}
	}
	return path, parts[0], parts[1], ok
}
