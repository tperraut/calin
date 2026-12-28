package install

import (
	"fmt"
	"strings"

	"calin/internal/auth"
)

const (
	UnitPath        = "/etc/systemd/system/calin.service"
	UnitName        = "calin.service"
	envDir          = "/etc/calin"
	EnvPath         = envDir + "/calin.env"
	caddyDir        = "/etc/caddy/conf.d"
	CaddyPath       = caddyDir + "/calin.caddy"
	caddyfile       = "/etc/caddy/Caddyfile"
	CaddyImportLine = "import " + caddyDir + "/*.caddy"
	generated       = "# Calin, written by `calin server install`. Re-run it rather than editing this file.\n"
)

var required = []string{auth.EnvPublicURL, auth.EnvIssuer, auth.EnvClientID, auth.EnvAllowedUsers}

func (l ServiceLayout) servicePath() string {
	return l.HomeDir + "/.local/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin"
}

func RenderUnit(l ServiceLayout) string {
	rw := append([]string{l.DataDir}, l.ExtraDirs...)
	rw = append(rw, l.HomeDir)
	return generated + fmt.Sprintf(`# docs/specs/2026-11-27-remote-access.md, section 5.

[Unit]
Description=Calin, a self-hosted orchestrator for coding agents
# Sign-in fetches the provider's metadata at startup: wait for a configured network.
Wants=network-online.target
After=network-online.target

[Service]
Type=simple
# A dedicated unprivileged user: agents and their shells run as it.
User=%s
Group=%s
WorkingDirectory=%s
# Public mode settings (spec section 2). Root-only, mode 0600: it holds the client secret.
EnvironmentFile=%s
# Agent CLIs installed per user (Claude Code's installer, for one) live in ~/.local/bin.
Environment=PATH=%s
# Loopback only: the reverse proxy is the only way in (spec section 1).
ExecStart=%s serve --bind %s --home %s
Restart=on-failure
RestartSec=5s
# A stop signals every process of the service, so no agent or shell outlives it.
KillMode=control-group

# Hardening that leaves agents able to build, test and reach the network.
# No privilege gain through setuid binaries or file capabilities.
NoNewPrivileges=yes
# A private /tmp and /var/tmp, emptied when the service stops.
PrivateTmp=yes
# The whole file system is read-only except the paths below.
ProtectSystem=strict
# Calin's data, the repositories, and the home where agent CLIs keep their logins.
ReadWritePaths=%s
# No writes to /proc/sys and /sys, no kernel modules, a read-only cgroup tree.
ProtectKernelTunables=yes
ProtectKernelModules=yes
ProtectControlGroups=yes
# No new setuid or setgid files, no personality switches, no realtime scheduling.
RestrictSUIDSGID=yes
LockPersonality=yes
RestrictRealtime=yes
# Left out on purpose:
# ProtectHome would hide the service user's home, where agents keep logins and caches.
# PrivateNetwork would cut agents off from their APIs, git remotes and package registries.
# MemoryDenyWriteExecute breaks JIT runtimes such as Node.js (which runs Claude Code) and the JVM.
# A restrictive SystemCallFilter breaks compilers, package managers and test tools.

[Install]
WantedBy=multi-user.target
`, l.User, l.User, l.HomeDir, EnvPath, l.servicePath(), l.Binary, l.Bind(), l.DataDir, strings.Join(rw, " "))
}

func RenderEnv(i Input) string {
	var out strings.Builder
	out.WriteString("# Calin's public-mode settings (docs/specs/2026-11-27-remote-access.md, section 2),\n")
	out.WriteString("# read by systemd through EnvironmentFile= in calin.service.\n")
	if i.secret != nil {
		out.WriteString("# This file holds a secret, the OpenID Connect client secret: keep it owned by root\n")
	} else {
		out.WriteString("# This file is where the client secret goes when there is one: keep it owned by root\n")
	}
	out.WriteString("# with mode 0600 and never share it.\n")
	line := func(k, v string) { out.WriteString(assignment(k, v) + "\n") }
	line(auth.EnvPublicURL, i.PublicURL())
	line(auth.EnvIssuer, i.issuer)
	line(auth.EnvClientID, i.id)
	if i.secret != nil {
		line(auth.EnvClientSecret, i.secret.Reveal())
	}
	line(auth.EnvAllowedUsers, strings.Join(i.allowed, ","))
	return out.String()
}

func RenderCaddy(domain string, l ServiceLayout) string {
	return generated + fmt.Sprintf(`# The main Caddyfile loads it with: %s
#
# Calin's Host and Origin guards and its rate limits rely on two things Caddy does by
# default: it passes the Host header through unchanged and it sets X-Forwarded-For.
# Another proxy put in Caddy's place must do both, or Calin refuses its requests.

# The site address alone gives automatic HTTPS: a certificate and a redirect from HTTP.
%s {
	# Enough for a file saved from the editor; larger bodies are refused.
	request_body {
		max_size 10MB
	}
	encode zstd gzip
	# WebSocket upgrades pass through as they are. No cache directives for /api or /auth:
	# Calin sets its own Cache-Control headers.
	reverse_proxy %s
}
`, CaddyImportLine, domain, l.Bind())
}

func normalizeUnit(s string) []string {
	var lines []string
	for line := range strings.Lines(s) {
		v := strings.Join(strings.Fields(line), " ")
		if v != "" && v[0] != '#' && v[0] != ';' {
			lines = append(lines, v)
		}
	}
	return lines
}
