package install

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	"calin/internal/secret"
)

const (
	active    = "systemctl is-active calin.service"
	enabled   = "systemctl is-enabled calin.service"
	agentEnv  = "env HOME=/home/calin PATH=/home/calin/.local/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin "
	claude    = "runuser -u calin -- " + agentEnv + "claude --version"
	gh        = "runuser -u calin -- " + agentEnv + "gh auth status"
	loopback  = "http://127.0.0.1:4680/api/v1/health"
	public    = "https://calin.example.com/api/v1/health"
	discovery = issuer + ".well-known/openid-configuration"
)

type command struct {
	out CommandOutput
	err error
}
type answer struct {
	response HTTPResponse
	err      error
}
type file struct {
	info    FileInfo
	statErr error
	data    string
	readErr error
}
type fake struct {
	target   CheckTarget
	commands map[string]command
	pages    map[string]answer
	files    map[string]file
	ran      []string
}

func ok(code int, out string) command { return command{out: CommandOutput{Code: &code, Stdout: out}} }
func page(status int, body string) answer {
	return answer{response: HTTPResponse{status, []byte(body)}}
}
func healthy(t *testing.T, b Builder) *fake {
	i := build(t, b)
	plan, err := InstallPlan(i, "/stage")
	check(t, err)
	f := &fake{target: i.CheckTarget, files: map[string]file{},
		commands: map[string]command{active: ok(0, "active\n"), enabled: ok(0, "enabled\n"), "id -un": ok(0, "root\n"), claude: ok(0, "2.1.0 (Claude Code)\n"), gh: ok(0, "Logged in to github.com account x\n")},
		pages:    map[string]answer{loopback: page(200, health), public: page(200, health), discovery: page(200, `{"issuer":"https://example.eu.auth0.com/","jwks_uri":"x"}`)},
	}
	for _, v := range plan.Files {
		f.files[v.Target] = file{info: FileInfo{Mode: v.Mode}, data: v.Content()}
	}
	return f
}
func fixture(t *testing.T) *fake {
	b := typical()
	b.ClientSecret = new(secret.New(password))
	return healthy(t, b)
}
func (f *fake) Run(_ context.Context, program string, args ...string) (CommandOutput, error) {
	line := strings.Join(append([]string{program}, args...), " ")
	f.ran = append(f.ran, line)
	v, exists := f.commands[line]
	if !exists {
		return CommandOutput{}, ErrNotFound
	}
	return v.out, v.err
}
func (f *fake) Get(_ context.Context, url string) (HTTPResponse, error) {
	v, exists := f.pages[url]
	if !exists {
		return HTTPResponse{}, ErrConnect
	}
	return v.response, v.err
}
func (f *fake) Metadata(path string) (FileInfo, error) { v := f.files[path]; return v.info, v.statErr }
func (f *fake) Read(path string) ([]byte, error) {
	v := f.files[path]
	return []byte(v.data), v.readErr
}
func (f *fake) run(t *testing.T) CheckReport {
	t.Helper()
	r := RunChecks(t.Context(), f.target, f)
	out := fmt.Sprintf("%v %#v", r, r)
	for _, s := range []string{"s3cr", "Xq3BfZ9kLmN0pRsT", "owner@example.com", "hidden-value", "gho_SECRETTOKEN"} {
		if strings.Contains(out, s) {
			t.Fatal("secret shown in check output")
		}
	}
	return r
}
func TestHealthy(t *testing.T) {
	f := fixture(t)
	r := f.run(t)
	equal(t, len(r.Results), 10)
	for _, v := range r.Results {
		equal(t, v.Status, Pass)
		equal(t, v.Remedy, "")
	}
	equal(t, r.IsUsable(), true)
	equal(t, strings.HasSuffix(r.String(), "Usable: yes\n"), true)
	for _, cmd := range f.ran {
		if cmd != active && cmd != enabled && cmd != "id -un" && cmd != claude && cmd != gh {
			t.Fatal(cmd)
		}
	}
}
func TestUnitFile(t *testing.T) {
	f := fixture(t)
	u := f.files[UnitPath].data
	for _, v := range []struct {
		data   string
		err    error
		status Status
	}{
		{"", os.ErrNotExist, Fail}, {restyle(u), nil, Pass}, {strings.ReplaceAll(u, "ProtectSystem=strict", "ProtectSystem=full\nEnvironment=TOKEN=hidden-value"), nil, Fail}, {u + "\n[Service]\nNice=5\n", nil, Fail}, {"", os.ErrPermission, CouldNotCheck}, {"[Unit]\n", nil, Fail},
	} {
		f.files[UnitPath] = file{data: v.data, readErr: v.err}
		r := f.run(t)
		x := r.Get(UnitFile)
		equal(t, x.Status, v.status)
		equal(t, r.IsUsable(), true)
		if strings.Contains(v.data, "hidden-value") {
			contains(t, x.Reason, "ProtectSystem=strict")
			equal(t, x.Remedy != "", true)
		}
	}
}
func TestStates(t *testing.T) {
	f := fixture(t)
	f.commands[active] = ok(3, "inactive\n")
	r := f.run(t)
	v := r.Get(ServiceActive)
	equal(t, v.Status, Fail)
	contains(t, v.Reason, "inactive")
	contains(t, v.Remedy, "journalctl")
	equal(t, r.Usability(), NotUsable)
	equal(t, strings.HasSuffix(r.String(), "Usable: no\n"), true)
	f = fixture(t)
	f.commands[enabled] = ok(1, "disabled\n")
	r = f.run(t)
	equal(t, r.Get(ServiceEnabled).Status, Fail)
	equal(t, r.IsUsable(), true)
	delete(f.commands, active)
	delete(f.commands, enabled)
	r = f.run(t)
	equal(t, r.Get(ServiceActive).Status, CouldNotCheck)
	equal(t, r.Get(ServiceEnabled).Status, CouldNotCheck)
	equal(t, r.Usability(), Unknown)
}
func TestEnvFile(t *testing.T) {
	f := fixture(t)
	good := f.files[EnvPath]
	env := good.data
	run := func(v file, status Status) CheckResult {
		t.Helper()
		f.files[EnvPath] = v
		r := f.run(t).Get(EnvFile)
		equal(t, r.Status, status)
		return r
	}
	bad := func(data string) CheckResult { v := good; v.data = data; return run(v, Fail) }
	run(file{statErr: os.ErrNotExist}, Fail)
	v := good
	v.info.Mode = 0644
	r := run(v, Fail)
	contains(t, r.Reason, "0644")
	equal(t, r.Remedy, "chmod 600 /etc/calin/calin.env")
	v.info.Mode = 04600
	contains(t, run(v, Fail).Reason, "4600")
	v = good
	v.info.UID = 1000
	contains(t, run(v, Fail).Remedy, "chown")
	v = good
	v.readErr = os.ErrPermission
	contains(t, run(v, CouldNotCheck).Remedy, "root")
	run(file{statErr: os.ErrPermission}, CouldNotCheck)
	without, _, _ := strings.Cut(env, "CALIN_ALLOWED_USERS")
	contains(t, bad(without).Reason, "CALIN_ALLOWED_USERS")
	contains(t, bad(env+"CALIN_X=\"s3cr unterminated\n").Reason, "line")
	other := strings.ReplaceAll(env, "https://calin.example.com", "https://other.example.com")
	equal(t, bad(other).Reason, EnvPath+": CALIN_PUBLIC_URL does not match the domain")
	equal(t, bad(strings.ReplaceAll(env, issuer, "https://other.example.com/")).Reason, EnvPath+": CALIN_OIDC_ISSUER does not match the issuer")
	equal(t, bad(strings.ReplaceAll(other, issuer, "https://other.example.com/")).Reason, EnvPath+": CALIN_PUBLIC_URL does not match the domain; CALIN_OIDC_ISSUER does not match the issuer")
	contains(t, bad("CALIN_X=\xff\n").Reason, "not valid UTF-8")
	v = good
	v.readErr = errors.New("invalid data")
	r = run(v, CouldNotCheck)
	equal(t, strings.HasPrefix(r.Reason, "cannot read"), true)
	equal(t, r.Remedy, "")
	run(good, Pass)
}
func TestLoopback(t *testing.T) {
	f := fixture(t)
	for _, a := range []answer{{err: ErrConnect}, {err: ErrHTTPTimeout}} {
		f.pages[loopback] = a
		r := f.run(t)
		equal(t, r.Get(LoopbackListening).Status, Fail)
		equal(t, r.Get(LoopbackHealth).Status, CouldNotCheck)
		equal(t, r.IsUsable(), false)
	}
	for n, a := range []answer{page(200, `{"name":"calin","version":"0.0.1","dry_run":false,"runners":[]}`), page(404, "<html>nginx</html>"), page(200, "not json"), page(200, `{"name":"other","auth":"required"}`)} {
		f.pages[loopback] = a
		r := f.run(t)
		equal(t, r.Get(LoopbackListening).Status, Pass)
		v := r.Get(LoopbackHealth)
		equal(t, v.Status, Fail)
		if n == 0 {
			contains(t, v.Reason, "public mode is off")
		} else {
			contains(t, v.Reason, "without Calin's health body")
		}
	}
}
func TestPublic(t *testing.T) {
	f := fixture(t)
	for _, v := range []struct {
		a              answer
		reason, remedy string
	}{
		{answer{err: fmt.Errorf("%w: invalid peer certificate", ErrTLS)}, "TLS", "DNS"},
		{answer{err: fmt.Errorf("%w: dns error", ErrConnect)}, "cannot connect", "DNS"},
		{answer{err: ErrHTTPTimeout}, "no answer", "Caddy"},
		{page(502, ""), "cannot reach Calin", "proxies to 127.0.0.1:4680"},
		{page(503, ""), "cannot reach Calin", "proxies to 127.0.0.1:4680"},
		{page(504, ""), "cannot reach Calin", "proxies to 127.0.0.1:4680"},
		{page(200, "<html>Caddy works!</html>"), "without Calin's health", "import"},
	} {
		f.pages[public] = v.a
		r := f.run(t)
		x := r.Get(PublicURL)
		equal(t, x.Status, Fail)
		contains(t, x.Reason, v.reason)
		contains(t, x.Remedy, v.remedy)
		equal(t, r.Usability(), NotUsable)
	}
}
func TestProvider(t *testing.T) {
	f := fixture(t)
	f.pages[discovery] = page(200, `{"issuer":"https://example.eu.auth0.com"}`)
	equal(t, f.run(t).Get(Provider).Status, Pass)
	f.pages[discovery] = page(200, `{"issuer":"https://evil.example.com/"}`)
	v := f.run(t).Get(Provider)
	equal(t, v.Status, Fail)
	contains(t, v.Remedy, "https://evil.example.com/")
	for _, a := range []answer{page(404, "not found"), page(200, "[]"), page(200, `{"issuer":5}`), {err: ErrConnect}} {
		f.pages[discovery] = a
		equal(t, f.run(t).Get(Provider).Status, Fail)
	}
}
func TestAgentCLIs(t *testing.T) {
	run := func(line string, out command) CheckReport { f := fixture(t); f.commands[line] = out; return f.run(t) }
	r := run(claude, ok(127, ""))
	v := r.Get(Claude)
	equal(t, v.Status, Fail)
	contains(t, v.Reason, "not on calin's PATH")
	equal(t, r.IsUsable(), true)
	equal(t, run(claude, ok(1, "")).Get(Claude).Status, Fail)
	v = run(gh, ok(1, "token gho_SECRETTOKEN invalid")).Get(GH)
	equal(t, v.Status, Fail)
	contains(t, v.Remedy, "gh auth login")
	equal(t, run(gh, ok(127, "")).Get(GH).Status, Fail)
	r = run("id -un", ok(0, "alice\n"))
	for _, k := range []Check{Claude, GH} {
		v = r.Get(k)
		equal(t, v.Status, CouldNotCheck)
		contains(t, v.Reason, "as root or as `calin`")
	}
	f := fixture(t)
	f.commands["id -un"] = ok(0, "calin\n")
	f.commands[agentEnv+"claude --version"] = ok(0, "2.1.0\n")
	f.commands[agentEnv+"gh auth status"] = ok(0, "")
	r = f.run(t)
	equal(t, r.Get(Claude).Status, Pass)
	equal(t, r.Get(GH).Status, Pass)
	equal(t, run(claude, command{err: ErrNotFound}).Get(Claude).Status, CouldNotCheck)
	equal(t, run("id -un", command{err: ErrNotFound}).Get(GH).Status, CouldNotCheck)
	equal(t, run(claude, command{err: ErrCommandTimeout}).Get(Claude).Status, CouldNotCheck)
	v = run(gh, command{err: ErrCommandTimeout}).Get(GH)
	equal(t, v.Status, CouldNotCheck)
	contains(t, v.Reason, "could not run gh")
	v = run(claude, command{}).Get(Claude)
	equal(t, v.Status, Fail)
	equal(t, v.Reason, "`claude --version` exited with a signal")
}
func TestLayout(t *testing.T) {
	f := healthy(t, awkward())
	r := f.run(t)
	equal(t, r.Get(UnitFile).Status, Pass)
	equal(t, r.Get(EnvFile).Status, Pass)
	v := r.Get(LoopbackListening)
	equal(t, v.Status, Fail)
	contains(t, v.Reason, "127.0.0.1:18080")
	contains(t, strings.Join(f.ran, "\n"), "runuser -u agents -- env HOME=/var/lib/agents-home")
}
func TestTable(t *testing.T) {
	f := fixture(t)
	f.commands[active] = ok(3, "failed\n")
	s := f.run(t).String()
	for _, k := range []Check{UnitFile, ServiceActive, ServiceEnabled, EnvFile, LoopbackListening, LoopbackHealth, PublicURL, Provider, Claude, GH} {
		contains(t, s, string(k))
	}
	for line := range strings.Lines(s) {
		if strings.HasPrefix(line, "service running") {
			equal(t, strings.Fields(line)[2], "FAIL")
		}
	}
	contains(t, s, "-> `journalctl")
}
