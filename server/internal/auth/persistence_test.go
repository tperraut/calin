package auth

import (
	"errors"
	"testing"
	"time"

	"calin/internal/secret"
)

func TestLookupDuringStoreWrite(t *testing.T) {
	s, clock := fixture(t)
	a := session(t, s, alice)
	d := device(t, s, bob)
	started, release := make(chan struct{}), make(chan struct{})
	s.write = func(path string, data []byte) error {
		select {
		case <-started:
		default:
			close(started)
			<-release
		}
		return secret.WriteAtomically(path, data)
	}
	writing := make(chan error, 1)
	go func() { _, err := s.SignOut(a.Token); writing <- err }()
	<-started
	clock.Advance(1)
	read := make(chan bool, 1)
	go func() { read <- s.AuthenticateSession(a.Token) == nil && s.AuthenticateDeviceToken(d.Token) != nil }()
	select {
	case ok := <-read:
		close(release)
		noErr(t, <-writing)
		check(t, ok)
	case <-time.After(time.Second):
		close(release)
		<-writing
		<-read
		t.Fatal("lookups waited for disk")
	}
	noErr(t, s.Flush())
	saved := reopen(t, s, allowed)
	equal(t, len(saved.ListSessions(alice)), 0)
	equal(t, *saved.ListDeviceTokens(bob)[0].LastUsed, clock.Now())
}

func TestFailedSnapshotKeepsNewChanges(t *testing.T) {
	s, _ := fixture(t)
	a := session(t, s, alice)
	started, release := make(chan struct{}), make(chan struct{})
	s.write = func(path string, data []byte) error {
		select {
		case <-started:
			return secret.WriteAtomically(path, data)
		default:
			close(started)
			<-release
			return errors.New("write failed")
		}
	}
	created := make(chan error, 1)
	go func() { _, err := s.CreateDeviceToken(alice, "lost"); created <- err }()
	<-started
	revoked := make(chan error, 1)
	go func() { _, err := s.SignOut(a.Token); revoked <- err }()
	close(release)
	check(t, <-created != nil)
	noErr(t, <-revoked)
	noErr(t, s.Flush())
	saved := reopen(t, s, allowed)
	equal(t, len(saved.ListSessions(alice)), 0)
	equal(t, len(saved.ListDeviceTokens(alice)), 0)
}
