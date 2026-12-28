package main

import (
	"context"
	"io"
	"os"
)

type action func(ctx context.Context, inv invocation, defaults instance, stdout io.Writer) error

var layoutOptions = []option{
	{name: "user", value: "NAME", about: "The unprivileged user the service runs as"},
	{name: "data-dir", value: "DIR", kind: path, about: "Calin's data directory"},
	{name: "binary", value: "PATH", kind: path, about: "Where the calin binary is installed"},
	{name: "port", value: "PORT", kind: port, about: "The loopback port the service listens on"},
	{name: "repos-dir", value: "DIR", kind: path, repeated: true,
		about: "A directory the service may write to, where your repositories live (repeatable)"},
}

var serveCommand = &spec{
	name: "serve", about: "Run the server (the default when no command is given)", action: serve,
	options: []option{
		{name: "bind", value: "ADDR:PORT",
			about: "Address and port to listen on; loopback only (a reverse proxy makes it public) [default: 127.0.0.1:4680]"},
		{name: "home", value: "DIR", kind: path, about: "Data directory [default: $CALIN_HOME, else ~/.calin]"},
	},
}

var root = &spec{about: "A self-hosted orchestrator for coding agents", subs: []*spec{
	serveCommand,
	{name: "server", about: "Install Calin as a service on a Linux server, or verify an installation", subs: []*spec{
		{name: "install", about: "Write the service files to a staging directory and print the commands to run as root",
			action: installServer, options: join([]option{
				{name: "domain", value: "HOST", required: true, about: "The domain users will type, for example calin.example.com"},
				{name: "issuer", value: "URL", required: true, about: "The OpenID Connect issuer URL of your sign-in provider"},
				{name: "client-id", value: "ID", required: true, about: "The client id registered with the provider"},
				{name: "client-secret-file", value: "FILE", kind: path,
					about: "A file holding the client secret, if the provider gave one. It is read here, never passed on the command line, so it stays out of your shell history"},
				{name: "allow", value: "IDENTITY", required: true, repeated: true,
					about: "An identity allowed to sign in: an email address or sub:<subject> (repeatable)"},
			}, layoutOptions, []option{
				{name: "staging", value: "DIR", kind: path,
					about: "Where to write the files before you copy them into place [default: calin-install]"},
			})},
		{name: "check", about: "Verify an installation: the service, the public URL, the sign-in provider, the agent logins",
			action: checkServer, options: join([]option{
				{name: "domain", value: "HOST", required: true, about: "The domain the installation serves"},
				{name: "issuer", value: "URL", required: true, about: "The OpenID Connect issuer URL it signs in with"},
			}, layoutOptions)},
		{name: "uninstall", about: "Print how to remove an installation. Data and repositories are never removed for you",
			action: uninstallServer, options: layoutOptions},
	}},
	{name: "home", about: "Set up a home repo: the repository every session starts from", subs: []*spec{
		{name: "init",
			about:  "Scaffold a home repo: the repo list, two workflows, a README and a script that links skills into ~/.claude. Never overwrites a file and never commits",
			action: initHome, options: []option{
				{name: "DIR", value: "DIR", kind: path, positional: true,
					about: "The home repo's folder; created, and given `git init`, if needed [default: .]"},
				{name: "scan", value: "DIR", kind: path, repeated: true,
					about: "A folder whose subfolders are git clones to list in .calin/repos.yaml (repeatable)"},
			}},
	}},
	{name: "import", about: "Copy the data directory of the Rust server into this one", action: importRust, options: []option{
		{name: "from", value: "DIR", kind: path, required: true, about: "The data directory to copy; it is only read"},
		{name: "home", value: "DIR", kind: path, about: "Data directory [default: $CALIN_HOME, else ~/.calin]"},
		{name: "overwrite-settings", kind: flag, about: "Replace the settings already here with the source's"},
	}},
}}

func join(groups ...[]option) []option {
	var out []option
	for _, group := range groups {
		out = append(out, group...)
	}
	return out
}

// shownDefaults rewrites the defaults a help text names to those of the instance.
func shownDefaults(help string) string {
	if os.Getenv(envInstance) != "go" {
		return help
	}
	return goHelp.Replace(help)
}
