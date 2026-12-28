package git

import (
	"errors"
	"fmt"
	"io/fs"

	"calin/internal/text"
)

// InvalidPathError is a path from outside that is not acceptable: absolute, with `..` or `.git`,
// leaving the root through a link, or naming the wrong kind of entry. 400.
type InvalidPathError struct {
	Path   string
	Reason string
}

func (e *InvalidPathError) Error() string {
	return fmt.Sprintf("invalid path %s: %s", text.Quote(e.Path), e.Reason)
}

// NotFoundError is a file, directory, commit or start point that does not exist. 404.
type NotFoundError struct{ What string }

func (e *NotFoundError) Error() string { return "not found: " + e.What }

// ConflictError is what the current state does not allow: the file changed since it was read, the
// name is already in use, the branch is checked out elsewhere. 409.
type ConflictError struct{ Why string }

func (e *ConflictError) Error() string { return "conflict: " + e.Why }

// NotARepositoryError is a directory that is not the root of a git work tree. 400.
type NotARepositoryError struct {
	Path   string
	Reason string
}

func (e *NotARepositoryError) Error() string {
	return e.Path + " is not the root of a git work tree: " + e.Reason
}

// CommandError is a git or gh that ran and failed for a reason none of the errors above covers,
// or that answered with something that makes no sense. 500.
type CommandError struct {
	// Command is the command line, for logs.
	Command string

	// Stderr is trimmed, or how the command ended when it printed nothing there.
	Stderr string
}

func (e *CommandError) Error() string { return "`" + e.Command + "` failed: " + e.Stderr }

// IOError is a failure of the filesystem or of starting a command, or a command that was
// cancelled by its context, which Err then is. 500.
type IOError struct {
	Context string
	Err     error
}

func (e *IOError) Error() string { return e.Context + ": " + text.OSError(e.Err) }
func (e *IOError) Unwrap() error { return e.Err }

func conflict(format string, args ...any) error {
	return &ConflictError{fmt.Sprintf(format, args...)}
}

// fsError wraps a filesystem error on path; "no such file" becomes a [NotFoundError].
func fsError(path string, err error) error {
	if errors.Is(err, fs.ErrNotExist) {
		return &NotFoundError{path}
	}
	return &IOError{path, err}
}
