package core

import (
	"calin/internal/git"
	"fmt"
)

func Errorf(kind ErrorKind, format string, args ...any) error {
	return &Error{Kind: kind, Message: fmt.Sprintf(format, args...)}
}
func GitFailure(err error) error {
	if err == nil {
		return nil
	}
	e := &Error{cause: err, Message: err.Error()}
	switch err.(type) {
	case *git.InvalidPathError, *git.NotARepositoryError:
		e.Kind = Invalid
	case *git.NotFoundError:
		e.Kind = Missing
	case *git.ConflictError:
		e.Kind = Conflict
	default:
		e.Kind = Git
		e.Message = "git: " + e.Message
	}
	return e
}

// ReadOnlyImport refuses to change a task copied from the Rust server (Go server spec, section 4).
func ReadOnlyImport() error {
	return Errorf(Conflict, "this task was imported from the Rust server: it can only be read here")
}
