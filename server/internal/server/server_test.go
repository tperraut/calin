package server

import (
	"calin/internal/testkit"
	"testing"
)

func TestMain(m *testing.M) { testkit.Main(m) }
func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
func equal[T comparable](t *testing.T, got, want T) {
	t.Helper()
	if got != want {
		t.Fatalf("got %#v, want %#v", got, want)
	}
}
