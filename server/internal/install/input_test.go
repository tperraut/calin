package install

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"calin/internal/secret"
	"calin/internal/testkit"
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
		t.Fatalf("got %v, want %v", got, want)
	}
}
func contains(t *testing.T, s, part string) {
	t.Helper()
	if !strings.Contains(s, part) {
		t.Fatalf("%q missing from %q", part, s)
	}
}

const password = "s3cr\"et $HOME 'x' \\ #1"
const issuer = "https://example.eu.auth0.com/"

func typical() Builder {
	return Builder{Domain: "calin.example.com", Issuer: issuer, ClientID: "Xq3BfZ9kLmN0pRsT", AllowedUsers: []string{"owner@example.com"}}
}
func awkward() Builder {
	return Builder{
		Domain: "agents.dev-box.example.org", Issuer: "https://login.example.org:8443/realms/main", ClientID: "calin client", ClientSecret: new(secret.New(password)), AllowedUsers: []string{"Owner.Name+calin@example.org", "sub:auth0|5f1e2d3c"},
		User: new("agents"), HomeDir: new("/var/lib/agents-home"), DataDir: new("/srv/agents/data"), Binary: new("/opt/calin/bin/calin"), Port: new(uint16(18080)), ExtraDirs: []string{"/srv/agents/repos", "/opt/work"},
	}
}
func build(t *testing.T, b Builder) Input { t.Helper(); i, err := b.Build(); check(t, err); return i }
func invalid(t *testing.T, b Builder, fields ...Field) string {
	t.Helper()
	_, err := b.Build()
	return problems(t, err, fields...)
}
func problems(t *testing.T, err error, fields ...Field) string {
	t.Helper()
	list, ok := errors.AsType[InputErrors](err)
	if !ok {
		t.Fatalf("expected invalid input, got %v", err)
	}
	equal(t, len(list), len(fields))
	for n, v := range list {
		equal(t, v.Field, fields[n])
		contains(t, err.Error(), string(fields[n])+": "+v.Message)
	}
	return err.Error()
}
func TestDefaults(t *testing.T) {
	i := build(t, typical())
	l := i.Layout()
	equal(t, l.User, "calin")
	equal(t, l.HomeDir, "/home/calin")
	equal(t, l.DataDir, "/var/lib/calin")
	equal(t, l.Binary, "/usr/local/bin/calin")
	equal(t, l.Port, uint16(4680))
	equal(t, slices.Equal(l.ExtraDirs, []string{"/srv/calin"}), true)
	equal(t, i.PublicURL(), "https://calin.example.com")
	equal(t, i.ClientSecret(), nil)
}
func table(t *testing.T, validate func(string) string, good []string, bad map[string]string) {
	t.Helper()
	for _, s := range good {
		if m := validate(s); m != "" {
			t.Errorf("%q: %s", s, m)
		}
	}
	for s, want := range bad {
		m := validate(s)
		if m == "" || !strings.Contains(m, want) {
			t.Errorf("%q: want %q in %q", s, want, m)
		}
	}
}
func TestDomain(t *testing.T) {
	table(t, validateDomain, []string{"calin.example.com", "a.b", "x-1.example.co.uk", "123.example.com", "xn--bcher-kva.example"}, map[string]string{
		"": "required", "https://calin.example.com": "scheme", "calin.example.com/app": "path", "calin.example.com:8443": "port", "Calin.Example.com": "lowercase", "calin_example.com": "only lowercase", "calin example.com": "only lowercase", "calin.example.com\n": "only lowercase", "localhost": "dot", "calin..example.com": "empty label", ".example.com": "empty label", "example.com.": "empty label", "-calin.example.com": "hyphen", "calin-.example.com": "hyphen", "192.0.2.1": "IP address", "[::1]": "IP address", "::1": "port", strings.Repeat("a", 64) + ".com": "63", strings.Repeat(strings.Repeat("a", 60)+".", 5) + "com": "253",
	})
}
func TestClientID(t *testing.T) {
	for id, want := range map[string]string{" abc": "spaces", "abc ": "spaces", "a\tb": "line breaks"} {
		b := typical()
		b.ClientID = id
		contains(t, invalid(t, b, ClientID), want)
	}
}
func TestNonUTF8(t *testing.T) { equal(t, validatePath("/srv/\xff"), "is not valid UTF-8") }
func TestExtraDirs(t *testing.T) {
	b := typical()
	b.ExtraDirs = []string{"/srv/repos", "/etc/repos", "relative"}
	m := strings.Split(invalid(t, b, ExtraDirs, ExtraDirs), "\n")
	contains(t, m[0], "system location")
	contains(t, m[1], "absolute")
	b.ExtraDirs = []string{"/home/calin"}
	contains(t, invalid(t, b, ExtraDirs), "already the data or home directory")
}
func TestIssuer(t *testing.T) {
	table(t, validateIssuer, []string{issuer, "https://accounts.google.com", "https://login.example.com:8443/realms/main"}, map[string]string{
		"": "required", "http://example.com": "https://", "example.com": "https://", "https://": "no host", "https:///path": "no host", "https://example.com/?x=1": "query", "https://example.com/#a": "fragment", "https://user:pw@example.com": "credentials", "https://exa mple.com": "spaces", "https://example.com\n": "line breaks", "https://ex_ample.com": "invalid host",
	})
}
func TestAllowedUser(t *testing.T) {
	table(t, validateAllowedUser, []string{"owner@example.com", "First.Last+tag@sub.example.org", "sub:auth0|123456", "sub:google-oauth2|1"}, map[string]string{
		"": "neither", "owner": "neither", "owner@localhost": "valid email", "@example.com": "valid email", "owner@": "valid email", "a@b@example.com": "valid email", "owner@example.com.": "valid email", "sub:": "subject", "a@example.com,b@example.com": "comma", "owner @example.com": "space", "owner@example.com\n": "line breaks",
	})
}
func TestUser(t *testing.T) {
	table(t, validateUser, []string{"calin", "_calin", "calin-svc", "c4lin_2"}, map[string]string{"": "", "root": "", "Calin": "", "1calin": "", "cal in": "", "cal.in": "", strings.Repeat("a", 33): ""})
}
func TestPath(t *testing.T) {
	table(t, validateStateDir, []string{"/var/lib/calin", "/srv/calin", "/home/calin", "/opt/repos/a-b_c.d"}, map[string]string{
		"": "required", "var/lib/calin": "absolute", "/": "root directory", "/srv/calin/": "end with", "/srv//calin": "//", "/srv/../etc": "..", "/srv/./calin": "..", "/srv/my repos": "only letters", "/srv/calin\n": "only letters", "/srv/$HOME": "only letters", "/etc/calin": "system", "/usr/local/calin": "system", "/tmp/calin": "system", "/var/tmp/calin": "system", "/srv": "top-level", "/home": "top-level",
	})
	equal(t, validatePath("/usr/local/bin/calin"), "")
}
func TestPort(t *testing.T) {
	for _, port := range []uint16{1024, 4680, 65535, 0, 80, 443, 1023} {
		b := typical()
		b.Port = &port
		if port >= 1024 {
			build(t, b)
		} else {
			invalid(t, b, Port)
		}
	}
}
func TestAllProblems(t *testing.T) {
	b := Builder{Domain: "https://Calin.example.com", Issuer: "http://idp.example.com", ClientSecret: new(secret.New("")), AllowedUsers: []string{"not-an-email", "sub:"}, User: new("root"), HomeDir: new("relative"), DataDir: new("/etc/calin"), Binary: new("calin"), Port: new(uint16(80)), ExtraDirs: []string{"/srv/calin", "/srv/calin"}}
	m := invalid(t, b, Domain, Issuer, ClientID, ClientSecret, AllowedUsers, AllowedUsers, User, HomeDir, DataDir, Binary, Port, ExtraDirs)
	contains(t, m, "client id: is required")
	for line := range strings.Lines(m) {
		_, _, ok := strings.Cut(line, ": ")
		equal(t, ok, true)
	}
}
func TestNoUsers(t *testing.T) { b := typical(); b.AllowedUsers = nil; invalid(t, b, AllowedUsers) }
func TestDuplicates(t *testing.T) {
	b := typical()
	b.AllowedUsers = append(b.AllowedUsers, "OWNER@example.com")
	b.ExtraDirs = []string{"/srv/repos", "/var/lib/calin"}
	m := invalid(t, b, AllowedUsers, ExtraDirs)
	contains(t, m, "listed twice")
	contains(t, m, "already the data")
}
func TestNewlines(t *testing.T) {
	b := typical()
	b.Domain += "\nX=1"
	b.Issuer += "\nX=1"
	b.ClientID += "\nX=1"
	b.ClientSecret = new(secret.New("s3cret\nX=1"))
	b.AllowedUsers[0] += "\nX=1"
	invalid(t, b, Domain, Issuer, ClientID, ClientSecret, AllowedUsers)
	b = typical()
	b.ClientSecret = new(secret.New("a\rb"))
	invalid(t, b, ClientSecret)
}
func TestHideSecret(t *testing.T) {
	const value = "hunter2-very-secret"
	b := typical()
	b.ClientSecret = new(secret.New(value + "\n"))
	_, err := b.Build()
	problems(t, err, ClientSecret)
	b.ClientSecret = new(secret.New(value))
	i := build(t, b)
	equal(t, i.ClientSecret().Reveal(), value)
	for _, v := range []any{b, i, err} {
		if strings.Contains(fmt.Sprintf("%v %+v %#v", v, v, v), value) {
			t.Fatal("secret shown")
		}
	}
}
func TestCheckTarget(t *testing.T) {
	target, err := (Builder{Domain: "calin.example.com", Issuer: issuer}).BuildCheckTarget()
	check(t, err)
	equal(t, target.PublicURL(), "https://calin.example.com")
	equal(t, target.Layout().User, "calin")
	_, err = (Builder{Domain: "bad", Port: new(uint16(1))}).BuildCheckTarget()
	problems(t, err, Domain, Issuer, Port)
}
