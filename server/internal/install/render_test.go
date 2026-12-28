package install

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"calin/internal/process"
)

func TestUnit(t *testing.T) {
	for _, b := range []Builder{typical(), awkward()} {
		i := build(t, b)
		l := i.Layout()
		unit := RenderUnit(l)
		dirs := map[string][]string{}
		for _, line := range normalizeUnit(unit) {
			if k, v, ok := strings.Cut(line, "="); ok {
				dirs[k] = append(dirs[k], v)
			}
		}
		for key, want := range map[string]string{
			"NoNewPrivileges": "yes", "PrivateTmp": "yes", "ProtectSystem": "strict", "ProtectKernelTunables": "yes", "ProtectKernelModules": "yes", "ProtectControlGroups": "yes", "RestrictSUIDSGID": "yes", "LockPersonality": "yes", "RestrictRealtime": "yes", "KillMode": "control-group", "Restart": "on-failure", "EnvironmentFile": EnvPath, "After": "network-online.target", "Wants": "network-online.target", "WantedBy": "multi-user.target", "User": l.User, "Group": l.User,
			"ExecStart": fmt.Sprintf("%s serve --bind 127.0.0.1:%d --home %s", l.Binary, l.Port, l.DataDir), "RestartSec": "5s",
		} {
			if !slices.Equal(dirs[key], []string{want}) {
				t.Errorf("%s: %v", key, dirs[key])
			}
		}
		for n, k := range []string{"ProtectHome", "PrivateNetwork", "MemoryDenyWriteExecute", "SystemCallFilter", "PrivateUsers", "DynamicUser"} {
			equal(t, len(dirs[k]), 0)
			if n < 4 {
				equal(t, slices.ContainsFunc(strings.Split(unit, "\n"), func(line string) bool { return strings.HasPrefix(line, "#") && strings.Contains(line, k) }), true)
			}
		}
		for _, dir := range append([]string{l.HomeDir, l.DataDir}, l.ExtraDirs...) {
			equal(t, slices.Contains(strings.Fields(dirs["ReadWritePaths"][0]), dir), true)
		}
	}
}
func TestCaddy(t *testing.T) {
	for _, b := range []Builder{typical(), awkward()} {
		i := build(t, b)
		site := RenderCaddy(i.Domain(), i.Layout())
		lines := normalizeUnit(site)
		equal(t, lines[0], i.Domain()+" {")
		equal(t, lines[len(lines)-1], "}")
		for _, v := range []string{fmt.Sprintf("reverse_proxy 127.0.0.1:%d", i.Layout().Port), "max_size 10MB", "encode zstd gzip"} {
			equal(t, slices.Contains(lines, v), true)
		}
		for _, l := range lines {
			equal(t, strings.Contains(l, "Cache-Control") || strings.HasPrefix(l, "header"), false)
		}
		equal(t, strings.Count(site, "{"), strings.Count(site, "}"))
		contains(t, site, "X-Forwarded-For")
		contains(t, site, "Host")
	}
}
func TestEnv(t *testing.T) {
	env := RenderEnv(build(t, awkward()))
	pairs, err := ParseEnvFile(env)
	check(t, err)
	equal(t, slices.Equal(pairs, []Pair{{"CALIN_PUBLIC_URL", "https://agents.dev-box.example.org"}, {"CALIN_OIDC_ISSUER", "https://login.example.org:8443/realms/main"}, {"CALIN_OIDC_CLIENT_ID", "calin client"}, {"CALIN_OIDC_CLIENT_SECRET", password}, {"CALIN_ALLOWED_USERS", "Owner.Name+calin@example.org,sub:auth0|5f1e2d3c"}}), true)
	contains(t, env, "holds a secret")
}
func TestWithoutSecret(t *testing.T) {
	env := RenderEnv(build(t, typical()))
	equal(t, strings.Contains(env, "CALIN_OIDC_CLIENT_SECRET"), false)
	pairs, err := ParseEnvFile(env)
	check(t, err)
	equal(t, len(pairs), 4)
	for n, p := range pairs {
		equal(t, p.Key, required[n])
	}
}
func TestDeterministic(t *testing.T) {
	a, b := build(t, awkward()), build(t, awkward())
	equal(t, RenderUnit(a.Layout()), RenderUnit(b.Layout()))
	equal(t, RenderEnv(a), RenderEnv(b))
	equal(t, RenderCaddy(a.Domain(), a.Layout()), RenderCaddy(b.Domain(), b.Layout()))
}
func restyle(unit string) string {
	var out strings.Builder
	for line := range strings.Lines(unit) {
		if !strings.HasPrefix(line, "#") {
			out.WriteString("  " + strings.ReplaceAll(line, " ", "  ") + "  \n\n# a note\n")
		}
	}
	return out.String()
}
func TestNormalize(t *testing.T) {
	u := RenderUnit(build(t, typical()).Layout())
	equal(t, slices.Equal(normalizeUnit(u), normalizeUnit(restyle(u))), true)
	equal(t, slices.Equal(normalizeUnit(u), normalizeUnit(strings.ReplaceAll(u, "Restart=on-failure", "Restart=always"))), false)
}
func complaints(stderr, path string) []string {
	var out []string
	for _, line := range strings.Split(stderr, "\n") {
		l := strings.ToLower(line)
		if strings.TrimSpace(l) == "" || strings.HasPrefix(line, "/") && !strings.HasPrefix(line, path) {
			continue
		}
		if strings.Contains(l, "user") && !strings.Contains(l, "failed to parse") && !strings.Contains(l, "unknown") {
			continue
		}
		out = append(out, line)
	}
	return out
}
func TestComplaints(t *testing.T) {
	want := []string{"/tmp/x/calin.service:4: Unknown key 'Nope' in section [Service], ignoring.", "calin.service: Command /usr/bin/nope is not executable"}
	got := complaints("/usr/lib/systemd/system/xfs_scrub_all.service:26: Support for option CPUAccounting= has been removed and it is ignored\n"+strings.Join(want, "\n")+"\n", "/tmp/x/calin.service")
	equal(t, slices.Equal(got, want), true)
}
func TestSystemdAnalyze(t *testing.T) {
	run := func(args ...string) (process.Result, error) {
		return process.Run(t.Context(), exec.Command("systemd-analyze", args...), process.Options{})
	}
	if r, err := run("--version"); err != nil || !r.Status.Success() {
		t.Skip("systemd-analyze unavailable")
	}
	for _, b := range []Builder{typical(), awkward()} {
		b.Binary = new("/usr/bin/true")
		path := filepath.Join(t.TempDir(), "calin.service")
		check(t, os.WriteFile(path, []byte(RenderUnit(build(t, b).Layout())), 0600))
		r, err := run("verify", "--man=no", path)
		check(t, err)
		if !r.Status.Success() || len(complaints(string(r.Stderr), path)) > 0 {
			t.Fatal(string(r.Stderr))
		}
	}
}
