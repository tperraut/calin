package core

import (
	"calin/internal/git"
	"testing"
)

func TestGitFailure(t *testing.T) {
	for err, kind := range map[error]ErrorKind{&git.InvalidPathError{}: Invalid, &git.NotARepositoryError{}: Invalid, &git.NotFoundError{}: Missing, &git.ConflictError{}: Conflict, &git.CommandError{}: Git} {
		got := GitFailure(err)
		want := err.Error()
		if kind == Git {
			want = "git: " + want
		}
		if !IsKind(got, kind) || got.Error() != want {
			t.Fatal(got)
		}
	}
}
