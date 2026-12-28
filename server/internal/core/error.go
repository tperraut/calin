package core

import (
	"errors"
	"syscall"
)

// ErrorKind says what went wrong; the server answers each with one HTTP status.
type ErrorKind int

const (
	// Invalid is a request that is wrong in itself: a blank prompt, an unknown runner, a path
	// that leaves its repo.
	Invalid ErrorKind = iota
	// NotFound is an unknown session.
	NotFound
	// Missing is something other than a session that does not exist.
	Missing
	// Conflict is a fine request that the current state does not allow.
	Conflict
	// Closed is a call on a store that was closed.
	Closed
	// InUse is a data directory another process holds.
	InUse
	// Corrupt is a log that cannot be read.
	Corrupt
	// Git is a failure of git or the file system that the caller cannot fix.
	Git
	// IO is a failure of the store's own files.
	IO
	// Index is a failure of the SQLite index.
	Index
	// Encoding is a value that does not convert to or from JSON.
	Encoding
)

type Error struct {
	Kind    ErrorKind
	Message string
	cause   error
}

func (e *Error) Error() string { return e.Message }

func (e *Error) Unwrap() error { return e.cause }

// IsRefusal reports whether the caller asked for something that cannot be done, as opposed to the
// server failing at something it should be able to do.
func (e *Error) IsRefusal() bool {
	return e.Kind == Invalid || e.Kind == NotFound || e.Kind == Missing || e.Kind == Conflict
}

// IsKind reports whether err is, or wraps, an [Error] of this kind.
func IsKind(err error, kind ErrorKind) bool {
	var e *Error
	return errors.As(err, &e) && e.Kind == kind
}

func SessionNotFound(sessionID string) error {
	return &Error{Kind: NotFound, Message: "unknown session " + sessionID}
}

func ErrClosed() error {
	return &Error{Kind: Closed, Message: "the store is closed"}
}

func DirectoryInUse(root string) error {
	return &Error{Kind: InUse, Message: "another Calin process is using the data directory " + root}
}

func CorruptLog(sessionID, detail string) error {
	return &Error{Kind: Corrupt, Message: "the log of session " + sessionID + " is corrupt: " + detail}
}

// Storage wraps an error of the file system.
func Storage(err error) error {
	return wrap(IO, "storage: ", err)
}

// IndexFailure wraps an error of SQLite.
func IndexFailure(err error) error {
	return wrap(Index, "index: ", err)
}

// EncodingFailure wraps an error of the JSON codec.
func EncodingFailure(err error) error {
	return wrap(Encoding, "encoding: ", err)
}

func wrap(kind ErrorKind, prefix string, err error) error {
	if err == nil {
		return nil
	}
	return &Error{Kind: kind, Message: prefix + describe(err), cause: err}
}

// describe leaves the path out of a file error: these messages reach clients.
func describe(err error) string {
	var errno syscall.Errno
	if errors.As(err, &errno) {
		return errno.Error()
	}
	return err.Error()
}
