package install

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

func TestStaging(t *testing.T) {
	i := build(t, typical())
	for dir, want := range map[string]error{"staging": ErrStagingNotAbsolute, "/tmp/a\nb": ErrStagingNotPrintable, "/tmp/\xff": ErrStagingNotPrintable} {
		_, err := InstallPlan(i, dir)
		equal(t, err, want)
	}
}
func TestQuotedPaths(t *testing.T) {
	p, err := InstallPlan(build(t, typical()), "/home/me/it's here")
	check(t, err)
	contains(t, RenderSteps(p.Steps), `install -m 0644 -o root -g root '/home/me/it'\''s here/calin.service' /etc/systemd/system/calin.service`)
}
func planFor(t *testing.T, b Builder) Plan {
	p, err := InstallPlan(build(t, b), "/tmp/stage")
	check(t, err)
	return p
}
func TestFiles(t *testing.T) {
	p := planFor(t, awkward())
	equal(t, len(p.Files), 3)
	for n, f := range p.Files {
		equal(t, f.Target, []string{UnitPath, EnvPath, CaddyPath}[n])
		equal(t, f.Mode, []uint32{0644, 0600, 0644}[n])
		equal(t, f.Owner, "root")
		equal(t, f.Group, "root")
		equal(t, f.Sensitive, n == 1)
		want := fmt.Sprintf("install -m %04o -o root -g root /tmp/stage/%s %s", f.Mode, f.StagingName, f.Target)
		equal(t, slices.ContainsFunc(p.Steps, func(s Step) bool { return s.Command == want }), true)
	}
}
func TestOrder(t *testing.T) {
	p := planFor(t, typical())
	prev := -1
	for _, word := range []string{"useradd", "install -d -m 0750 -o calin -g calin /var/lib/calin", "/srv/calin", "calin.service /etc/systemd", "calin.env", "calin.caddy", "daemon-reload", "enable --now", "reload caddy", "sudo -u calin -H claude"} {
		n := slices.IndexFunc(p.Steps, func(s Step) bool { return strings.Contains(s.Command, word) })
		if n <= prev {
			t.Fatal(word)
		}
		prev = n
	}
	contains(t, p.Steps[len(p.Steps)-1].Summary, "https://calin.example.com/auth/callback")
}
func TestUninstall(t *testing.T) {
	for _, b := range []Builder{typical(), awkward()} {
		i := build(t, b)
		p := Uninstall(i)
		l := i.Layout()
		for _, s := range p.Steps {
			for _, word := range append([]string{"rm -r", "userdel", "deluser", l.DataDir, l.HomeDir}, l.ExtraDirs...) {
				equal(t, strings.Contains(s.Command, word), false)
			}
			for word := range strings.FieldsSeq(s.Command) {
				if strings.HasPrefix(word, "/") {
					equal(t, slices.Contains([]string{UnitPath, EnvPath, CaddyPath, envDir}, word), true)
				}
			}
		}
		safe, danger, ok := strings.Cut(p.String(), "Optional and destructive")
		equal(t, ok, true)
		equal(t, strings.Contains(safe, "rm -rf") || strings.Contains(safe, "userdel"), false)
		for _, path := range append([]string{l.DataDir}, l.ExtraDirs...) {
			contains(t, danger, "rm -rf "+path)
		}
		contains(t, danger, "userdel")
	}
}
func TestPlanSecrets(t *testing.T) {
	p := planFor(t, awkward())
	i := build(t, awkward())
	for _, v := range []any{p, p.Files[1], Uninstall(i), RenderSteps(p.Steps)} {
		equal(t, strings.Contains(fmt.Sprintf("%+v %#v", v, v), "s3cr"), false)
	}
	contains(t, p.Files[1].Content(), "s3cr")
}
func TestQuote(t *testing.T) {
	for word, want := range map[string]string{"/tmp/stage/calin.env": "/tmp/stage/calin.env", "a b": "'a b'", "it's": `'it'\''s'`, "$HOME": "'$HOME'", "": "''"} {
		equal(t, shellQuote(word), want)
	}
}
