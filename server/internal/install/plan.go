package install

import (
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"calin/internal/auth"
	"calin/internal/secret"
)

type PlannedFile struct {
	Target, StagingName string
	Mode                uint32
	Owner, Group        string
	Sensitive           bool
	content             secret.Secret
}

func (f PlannedFile) Content() string { return f.content.Reveal() }

type Step struct {
	Summary, Command string
	Root             bool
}

func root(summary, command string) Step { return Step{summary, command, true} }

type Plan struct {
	Files []PlannedFile
	Steps []Step
}

type UninstallPlan struct{ Steps, OptionalDestructive []Step }

var (
	ErrStagingNotAbsolute  = errors.New("the staging directory must be an absolute path")
	ErrStagingNotPrintable = errors.New("the staging directory must be valid UTF-8 without control characters")
	shellWord              = regexp.MustCompile("^[a-zA-Z0-9/._+@:,=-]+$")
)

func shellQuote(s string) string {
	if shellWord.MatchString(s) {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'"
}

func InstallPlan(i Input, staging string) (Plan, error) {
	if !filepath.IsAbs(staging) {
		return Plan{}, ErrStagingNotAbsolute
	}
	if !utf8.ValidString(staging) || strings.IndexFunc(staging, unicode.IsControl) >= 0 {
		return Plan{}, ErrStagingNotPrintable
	}
	l := i.layout
	user := l.User
	files := []PlannedFile{
		{UnitPath, UnitName, 0644, "root", "root", false, secret.New(RenderUnit(l))},
		{EnvPath, "calin.env", 0600, "root", "root", true, secret.New(RenderEnv(i))},
		{CaddyPath, "calin.caddy", 0644, "root", "root", false, secret.New(RenderCaddy(i.domain, l))},
	}
	mkdir := "install -d -m 0750 -o " + user + " -g " + user + " "
	steps := []Step{
		root("Create the service user `"+user+"` with a home directory and no login shell",
			fmt.Sprintf("id -u %s >/dev/null 2>&1 || useradd --system --user-group --create-home --home-dir %s --shell /usr/sbin/nologin %s", user, l.HomeDir, user)),
		root("Create the data directory, owned by the service user", mkdir+l.DataDir),
	}
	if len(l.ExtraDirs) > 0 {
		steps = append(steps, root("Create the directories for repositories, owned by the service user", mkdir+strings.Join(l.ExtraDirs, " ")))
	}
	steps = append(steps, root("Create the configuration directories", "install -d -m 0755 -o root -g root "+envDir+" "+caddyDir))
	for _, file := range files {
		command := fmt.Sprintf("install -m %04o -o %s -g %s %s %s", file.Mode, file.Owner, file.Group, shellQuote(staging+"/"+file.StagingName), file.Target)
		steps = append(steps, root("Install "+file.Target, command))
	}
	steps = append(steps,
		root("Make the main Caddyfile load "+caddyDir+" (adds the import line once)", fmt.Sprintf("grep -qxF '%s' %s || echo '%s' >> %s", CaddyImportLine, caddyfile, CaddyImportLine, caddyfile)),
		root("Make systemd read the new unit", "systemctl daemon-reload"),
		root("Start Calin now and at every boot", "systemctl enable --now calin.service"),
		root("Reload Caddy so it serves the domain and obtains its certificate", "systemctl reload caddy"),
		root("Sign in the agent CLIs as `"+user+"`: in Calin's own terminal after your first sign-in, or here (then `gh auth login` the same way)", "sudo -u "+user+" -H claude"),
		Step{Summary: "Register " + i.PublicURL() + auth.CallbackPath + " as a redirect URI with your identity provider"},
	)
	return Plan{files, steps}, nil
}

func Uninstall(i Input) UninstallPlan {
	l := i.layout
	repos := ""
	if len(l.ExtraDirs) > 0 {
		repos = " in " + strings.Join(l.ExtraDirs, ", ")
	}
	steps := []Step{
		root("Stop Calin and keep it from starting at boot", "systemctl disable --now calin.service"),
		root("Remove the unit", "rm -f "+UnitPath),
		root("Make systemd forget the unit", "systemctl daemon-reload"),
		root("Remove the environment file, which holds the client secret", "rm -f "+EnvPath+" && rmdir --ignore-fail-on-non-empty "+envDir),
		root("Remove the Caddy site", "rm -f "+CaddyPath),
		root("Reload Caddy so it stops serving the domain (the import line in "+caddyfile+" can stay)", "systemctl reload caddy"),
		{Summary: "Kept: the data directory " + l.DataDir + ", the repositories" + repos + ", and the user `" + l.User + "` with its agent logins"},
	}
	optional := []Step{root("Delete Calin's data: sessions, their logs, sign-in sessions and device tokens", "rm -rf "+l.DataDir)}
	for _, d := range l.ExtraDirs {
		optional = append(optional, root("Delete "+d+" and every repository in it, with any work not pushed", "rm -rf "+d))
	}
	optional = append(optional, root("Delete the user `"+l.User+"` and its home, with the agent CLIs' logins", "userdel --remove "+l.User))
	return UninstallPlan{steps, optional}
}

func RenderSteps(steps []Step) string {
	var out strings.Builder
	for n, s := range steps {
		marker := ""
		if s.Root && s.Command != "" {
			marker = " [root]"
		}
		fmt.Fprintf(&out, "%d. %s%s\n", n+1, s.Summary, marker)
		if s.Command != "" {
			out.WriteString("   " + s.Command + "\n")
		}
	}
	return out.String()
}

func (p UninstallPlan) String() string {
	return RenderSteps(p.Steps) + "\nOptional and destructive: run these only to erase everything. They cannot be undone.\n" + RenderSteps(p.OptionalDestructive)
}
