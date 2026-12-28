package main

import (
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func settingsFor(t *testing.T, args []string, vars ...string) (config, error) {
	t.Helper()
	user := environment(t, vars...)
	args = append([]string{"serve", "--home", filepath.Join(user, "data")}, args...)
	got, stop := parse(args)
	if stop != nil {
		t.Fatal(stop.stderr)
	}
	defaults, err := instanceDefaults()
	if err != nil {
		return config{}, err
	}
	return readSettings(got, defaults)
}

func TestLoopbackAddressesAreAccepted(t *testing.T) {
	for _, bind := range []string{"127.0.0.1:4680", "127.0.0.1:0", "127.9.9.9:80", "[::1]:4680", "localhost:8080", "localhost:+80", "127.0.0.1:0080", "[::1%3]:1"} {
		addr, err := parseBind(bind, "127.0.0.1:4680")
		if err != nil || !addr.Addr().IsLoopback() {
			t.Errorf("%s: %v %v", bind, addr, err)
		}
	}
}

func TestOtherAddressesAreRefusedWithTheReason(t *testing.T) {
	for _, bind := range []string{"0.0.0.0:4680", "192.168.1.10:4680", "[::]:4680", "[::ffff:127.0.0.1]:1"} {
		_, err := parseBind(bind, "127.0.0.1:4680")
		if err == nil || !strings.HasPrefix(err.Error(), "refusing to listen on "+bind+": Calin only binds loopback addresses (for example 127.0.0.1:4680)") {
			t.Errorf("%s: %v", bind, err)
		}
	}
	for bind, want := range map[string]string{
		"":                "invalid --bind : expected <addr:port>, for example 127.0.0.1:4680\n\nCaused by:\n    invalid socket address syntax",
		"4680":            "invalid socket address syntax",
		"localhost":       "invalid socket address syntax",
		"example.com:80":  "invalid socket address syntax",
		"[::1%eth0]:1":    "invalid socket address syntax",
		"localhost:http":  "invalid port in --bind localhost:http\n\nCaused by:\n    invalid digit found in string",
		"localhost:":      "cannot parse integer from empty string",
		"localhost:+":     "invalid digit found in string",
		"localhost:65536": "number too large to fit in target type",
	} {
		_, err := parseBind(bind, "127.0.0.1:4680")
		if err == nil {
			t.Errorf("%q was accepted", bind)
			continue
		}
		contains(t, describe(err), want)
	}
}

func TestTheInstanceVariableSetsTheDefaults(t *testing.T) {
	user := environment(t, "CALIN_INSTANCE=go")
	for args, want := range map[string][2]string{
		"serve":                         {"127.0.0.1:4690", filepath.Join(user, ".calin-go")},
		"serve --bind 127.0.0.1:4680":   {"127.0.0.1:4680", filepath.Join(user, ".calin-go")},
		"serve --home " + user + "/own": {"127.0.0.1:4690", user + "/own"},
	} {
		got, stop := parse(strings.Fields(args))
		if stop != nil {
			t.Fatal(stop.stderr)
		}
		defaults, err := instanceDefaults()
		must(t, err)
		cfg, err := readSettings(got, defaults)
		must(t, err)
		if cfg.addr != netip.MustParseAddrPort(want[0]) || cfg.home.Root() != want[1] {
			t.Errorf("%s: %v %s", args, cfg.addr, cfg.home.Root())
		}
	}
	t.Setenv("CALIN_HOME", user+"/named")
	defaults, err := instanceDefaults()
	must(t, err)
	cfg, err := readSettings(invocation{command: serveCommand}, defaults)
	must(t, err)
	if cfg.home.Root() != user+"/named" {
		t.Error(cfg.home.Root())
	}
}

func TestAnyOtherInstanceIsRefused(t *testing.T) {
	for _, value := range []string{"rust", "Go", " go", "1"} {
		environment(t, "CALIN_INSTANCE="+value)
		got := command(t, "serve")
		want := "Error: CALIN_INSTANCE must be go or not set, not \"" + value + "\"\n"
		if got.code != 1 || got.stderr != want {
			t.Errorf("%+v", got)
		}
	}
}

func TestNoSignInVariableIsLocalModeAndACompleteSetIsPublicMode(t *testing.T) {
	for _, vars := range [][]string{nil, {"CALIN_UNSAFE_DEV_ALLOW_HTTP_LOOPBACK=1"}, {"CALIN_UNSAFE_DEV_ALLOW_HTTP_LOOPBACK="}} {
		cfg, err := settingsFor(t, nil, vars...)
		if err != nil || cfg.mode.Public != nil || cfg.mode.Private != nil {
			t.Errorf("%q: %+v %v", vars, cfg.mode, err)
		}
	}
	cfg, err := settingsFor(t, nil, public...)
	if err != nil || cfg.mode.Public == nil || cfg.mode.Public.Origin != "https://calin.example.com" || cfg.devHTTP {
		t.Errorf("%+v %v", cfg.mode, err)
	}
}

var public = []string{
	"CALIN_PUBLIC_URL=https://calin.example.com", "CALIN_OIDC_ISSUER=https://issuer.example.com/",
	"CALIN_OIDC_CLIENT_ID=calin", "CALIN_ALLOWED_USERS=alice@example.com",
}

func TestEveryProblemOfTheModeIsOnItsOwnLine(t *testing.T) {
	_, err := settingsFor(t, nil, "CALIN_PUBLIC_URL=ftp://x", "CALIN_UNSAFE_DEV_ALLOW_HTTP_LOOPBACK=yes")
	if err == nil {
		t.Fatal("accepted")
	}
	contains(t, err.Error(),
		"the mode is not configured correctly, so the server did not start:\n  - CALIN_UNSAFE_DEV_ALLOW_HTTP_LOOPBACK must be 1 or not set\n  - CALIN_PUBLIC_URL must be an https URL\n",
		"\n  - CALIN_OIDC_ISSUER is not set\n  - CALIN_OIDC_CLIENT_ID is not set\n  - CALIN_ALLOWED_USERS")
}

func TestTheDevelopmentSwitchAllowsPlainHTTPOnLoopback(t *testing.T) {
	dev := []string{
		"CALIN_PUBLIC_URL=http://localhost:4680", "CALIN_OIDC_ISSUER=http://127.0.0.1:9000",
		"CALIN_OIDC_CLIENT_ID=calin", "CALIN_ALLOWED_USERS=alice@example.com",
	}
	for _, value := range []string{"", "0", "true", " 1"} {
		if _, err := settingsFor(t, nil, append([]string{"CALIN_UNSAFE_DEV_ALLOW_HTTP_LOOPBACK=" + value}, dev...)...); err == nil {
			t.Errorf("%q was accepted", value)
		}
	}
	cfg, err := settingsFor(t, nil, append([]string{"CALIN_UNSAFE_DEV_ALLOW_HTTP_LOOPBACK=1"}, dev...)...)
	if err != nil || !cfg.devHTTP || !cfg.mode.Public.LoopbackHTTP {
		t.Errorf("%+v %v", cfg, err)
	}
}

func TestPrivateURLsSelectPrivateNetworkModeAndNeverWidenTheBind(t *testing.T) {
	cfg, err := settingsFor(t, nil, "CALIN_PRIVATE_URLS=http://calin.tail.example:4680,http://100.64.0.5:4680")
	must(t, err)
	if cfg.mode.Private == nil || cfg.mode.Private.ListenAddrs()[0] != netip.MustParseAddrPort("100.64.0.5:4680") {
		t.Errorf("%+v", cfg.mode)
	}
	_, err = settingsFor(t, []string{"--bind", "100.64.0.5:4680"})
	if err == nil {
		t.Fatal("accepted")
	}
	contains(t, err.Error(), "CALIN_PRIVATE_URLS")
}

func TestAPushContactThatIsNotAMailtoStopsPublicMode(t *testing.T) {
	_, err := settingsFor(t, nil, append([]string{"CALIN_PUSH_CONTACT=ops@example.com"}, public...)...)
	if err == nil {
		t.Fatal("accepted")
	}
	contains(t, err.Error(), `CALIN_PUSH_CONTACT: "ops@example.com" is not a mailto: URI`)
	for _, vars := range [][]string{{"CALIN_PUSH_CONTACT=mailto:ops@example.com"}, {"CALIN_PUSH_CONTACT="}} {
		_, err = settingsFor(t, nil, append(vars, public...)...)
		must(t, err)
	}
	_, err = settingsFor(t, nil, "CALIN_PUSH_CONTACT=nonsense")
	must(t, err)
}

func TestTheSettingsOfTheSessionManager(t *testing.T) {
	cfg, err := settingsFor(t, nil)
	must(t, err)
	if cfg.ghBin != "" || cfg.gcloudBin != "" || cfg.shortResume || cfg.checkOutput || cfg.handoff != nil || cfg.agents.DryRun {
		t.Errorf("%+v", cfg)
	}
	if !strings.HasSuffix(cfg.claudeDir, ".claude") {
		t.Error(cfg.claudeDir)
	}
	cfg, err = settingsFor(t, nil, "CALIN_GH_BIN=/opt/gh", "CALIN_GCLOUD_BIN=/opt/gcloud", "CALIN_DRY_RUN= 1 ",
		"CALIN_MOCK_LIMIT_RESET_MS=2000", "CALIN_CHECK_OUTPUT=1", "CALIN_IDLE_HANDOFF=observe")
	must(t, err)
	if cfg.ghBin != "/opt/gh" || cfg.gcloudBin != "/opt/gcloud" || !cfg.shortResume || !cfg.checkOutput || !cfg.agents.DryRun {
		t.Errorf("%+v", cfg)
	}
	if cfg.handoff == nil || *cfg.handoff != (handoff{observeOnly: true}) {
		t.Errorf("%+v", cfg.handoff)
	}
}

func TestTheIdleHandoff(t *testing.T) {
	for _, c := range []struct {
		value, dry string
		want       *handoff
	}{
		{"observe", "", &handoff{observeOnly: true}},
		{"fresh", "", &handoff{}},
		{"mock", "1", &handoff{atOnce: true}},
		{"mock", "", nil},
		{"Fresh", "1", nil},
		{"", "1", nil},
	} {
		cfg, err := settingsFor(t, nil, "CALIN_IDLE_HANDOFF="+c.value, "CALIN_DRY_RUN="+c.dry)
		must(t, err)
		if (cfg.handoff == nil) != (c.want == nil) || c.want != nil && *cfg.handoff != *c.want {
			t.Errorf("%q dry=%q: %+v", c.value, c.dry, cfg.handoff)
		}
	}
}

func TestServeStopsAtTheAssemblyAndCreatesNothing(t *testing.T) {
	user := environment(t, "CALIN_INSTANCE=go", "CALIN_DRY_RUN=1")
	before := tree(t, user)
	got := binary(t, user, []string{"CALIN_INSTANCE=go", "CALIN_DRY_RUN=1"}, "serve", "--bind", "127.0.0.1:0")
	if got.code != 1 || got.stdout != "" {
		t.Errorf("%+v", got)
	}
	contains(t, got.stderr, "Error: the server is not assembled yet\n")
	unchanged(t, user, before)
}

// The start-up checks of tests/startup.rs that need no listening server.
func TestAConfigurationErrorPrintsEveryProblemAndNothingListens(t *testing.T) {
	user := environment(t)
	before := tree(t, user)
	for _, c := range []struct {
		vars, expected []string
	}{
		{[]string{"CALIN_PUBLIC_URL=https://calin.example.com"}, []string{"CALIN_OIDC_ISSUER is not set", "CALIN_OIDC_CLIENT_ID is not set", "CALIN_ALLOWED_USERS"}},
		{[]string{"CALIN_ALLOWED_USERS=alice@example.com"}, []string{"CALIN_PUBLIC_URL is not set although CALIN_ALLOWED_USERS is set"}},
		{[]string{"CALIN_PUBLIC_URL="}, []string{"CALIN_PUBLIC_URL is empty"}},
	} {
		got := binary(t, user, c.vars, "serve", "--bind", "127.0.0.1:0", "--home", user+"/data")
		if got.code != 1 || got.stdout != "" {
			t.Errorf("%+v", got)
		}
		contains(t, got.stderr, c.expected...)
	}
	got := binary(t, user, nil, "serve", "--bind", "0.0.0.0:0", "--home", user+"/data")
	if got.code != 1 || got.stdout != "" {
		t.Errorf("%+v", got)
	}
	contains(t, got.stderr, "only binds loopback addresses")
	unchanged(t, user, before)
}

func TestNoCommandUsesTheRustDataDirectory(t *testing.T) {
	user := environment(t)
	live := filepath.Join(user, ".calin")
	must(t, os.MkdirAll(live+"/sessions", 0o700))
	must(t, os.WriteFile(live+"/settings.json", []byte("{}"), 0o600))
	source := filepath.Join(t.TempDir(), "source")
	must(t, os.MkdirAll(source+"/sessions", 0o700))
	links := t.TempDir()
	must(t, os.Symlink(live, links+"/live"))
	before := tree(t, user)
	for _, c := range []struct {
		vars []string
		args []string
	}{
		{nil, []string{"serve"}},
		{nil, nil},
		{[]string{"CALIN_HOME=" + live}, []string{"serve"}},
		{[]string{"CALIN_INSTANCE=go"}, []string{"serve", "--home", live}},
		{[]string{"CALIN_INSTANCE=go", "CALIN_HOME=" + links + "/live"}, []string{"serve"}},
		{nil, []string{"serve", "--home", ".calin/"}},
		{nil, []string{"serve", "--home", user}},
		{nil, []string{"serve", "--home", live + "/sessions/new"}},
		{nil, []string{"serve", "--home", links + "/live/sessions/.."}},
		{nil, []string{"import", "--from", source}},
		{[]string{"CALIN_HOME=" + user}, []string{"import", "--from", source}},
		{[]string{"CALIN_INSTANCE=go"}, []string{"import", "--from", source, "--home", links + "/live"}},
		{[]string{"CALIN_INSTANCE=go"}, []string{"import", "--from", live, "--home", live}},
	} {
		got := binary(t, user, append([]string{"CALIN_DRY_RUN=1"}, c.vars...), c.args...)
		if got.code != 1 || got.stdout != "" || !strings.Contains(got.stderr, "belongs to the Rust server") {
			t.Errorf("%q %q: %+v", c.vars, c.args, got)
		}
		unchanged(t, user, before)
	}
}
