package main

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// envRustBinary names a built Rust `calin` to compare with:
// CALIN_PARITY_BIN=$PWD/../target/debug/calin go test -run Rust ./cmd/calin
const envRustBinary = "CALIN_PARITY_BIN"

var parityCases = []string{
	"--help", "-h", "help", "-V", "--version", "-hV", "-Vh", "help help",
	"serve --help", "serve -hx", "help serve", "serve --bind 1 --help", "serve --nope --help",
	"server", "server --help", "server help", "help server install", "server install --help",
	"server check --help", "server uninstall -h", "home", "home --help", "home init --help",
	"--nope", "nope", "servee", "serv", "--bind x", "--hel", "--versio", "-x", "-- serve", "-- x",
	"server -- install", "server -V", "server nope", "home int", "help nope", "server help nope", "help serve extra",
	"serve --version", "serve -x", "serve -xh", "serve extra", "serve -", "serve -- x",
	"serve --bind", "serve --bind --", "serve --bind -h", "serve --bind --home", "serve --bind -x", "serve --bind --nope",
	"serve --home=", "serve --bind=a --bind b", "serve --home h --bind a --bind b", "serve --help=x",
	"serve --hom x", "serve --hom=x", "serve --bin", "serve --Bind x", "serve --bind a --nope", "serve --bind a --version",
	"serve --bind -", "serve --bind=", "serve --bind bad", "serve --bind localhost:x", "serve --bind localhost:",
	"serve --bind localhost:70000", "serve --bind 0.0.0.0:1", "serve --bind [::]:1", "serve --bind [::ffff:127.0.0.1]:1",
	"serve --bind [::1%eth0]:1", "serve --home - --bind 10.0.0.1:1",
	"server check", "server check --domain d", "server check --domain d --user u", "server check --port 1 --domain=d",
	"server check --domain d --nope", "server check --domain d --domain e", "server check --domain d --issuer u --port 80",
	"server install --issuer i", "server install --allow a", "server install --domai d", "server install --domain d --isuer x",
	"server install --allow -x", "server install --domain d --issuer i --client-id c --allow a",
	"server install --domain calin.example.com --issuer https://i.example.com --client-id c --allow a@b.co --client-secret-file nowhere",
	"server install --domain calin.example.com --issuer https://i.example.com --client-id c --allow a@b.co --repos-dir /srv/r",
	"server uninstall", "server uninstall --user agents --port +4999 --repos-dir /a --repos-dir /b",
	"server uninstall --port -1", "server uninstall --port 70000", "server uninstall --port x", "server uninstall --port=",
	"server uninstall --port x --help", "server uninstall --port 5 --port x", "server uninstall --user=",
	"server uninstall --repos", "server uninstall --user u extra",
	"home init --nope", "home init -x", "home init --sca x", "home init --scan a --sca", "home init d --nope",
	"home init a b", "home init --scan=", "home init --scan a b c",
	"serve --bind a --bind", "serve --home x --home=", "server uninstall --port 5 --port", "server uninstall --port=5 --port=6",
	"-- --help", "-- --", "server --", "home --", "server --help=1", "--version=1", "--help=1", "-hx", "-V=1", "-h=1", "-", "server -",
	"--x=1", "serve --bin=1", "serve -=", "home init a -- b", "home init -- a -- b", "server uninstall --user -h", "server uninstall --user --help",
	"server uninstall --user -V", "server uninstall --user - --port 1", "home init --scan -", "home init -", "serve --bind a --hom",
	"server check -x", "server uninstall --he", "server uninstall --nope=1", "home init --dir x", "help --nope", "help -h", "help server --help",
	"help -- serve", "serve help", "home help init", "server help help",
	"home init made --scan .", "home init -- -dir", "home init . --scan missing",
}

var parityEnvironments = []string{
	"CALIN_PUBLIC_URL=https://calin.example.com",
	"CALIN_ALLOWED_USERS=alice@example.com",
	"CALIN_PUBLIC_URL=",
	"CALIN_PUBLIC_URL=ftp://x CALIN_UNSAFE_DEV_ALLOW_HTTP_LOOPBACK=yes",
	"CALIN_PUBLIC_URL=https://c.example.com/app CALIN_OIDC_ISSUER=http://i.example.com CALIN_OIDC_CLIENT_ID=c CALIN_ALLOWED_USERS=nobody",
	"CALIN_PUBLIC_URL=http://localhost:4680 CALIN_OIDC_ISSUER=http://127.0.0.1:9 CALIN_OIDC_CLIENT_ID=c CALIN_ALLOWED_USERS=a@b.co",
	"CALIN_PRIVATE_URLS=http://0.0.0.0:4680",
	"CALIN_PRIVATE_URLS=http://192.168.1.10:4680,ftp://x",
	"CALIN_PRIVATE_URLS=http://100.64.0.5:1 CALIN_PUBLIC_URL=https://c.example.com",
}

func TestTheRustBinaryAnswersTheSame(t *testing.T) {
	rust := os.Getenv(envRustBinary)
	if rust == "" {
		t.Skip(envRustBinary + " is not set")
	}
	self, err := os.Executable()
	must(t, err)
	type entry struct{ args, vars string }
	var cases []entry
	for _, args := range parityCases {
		cases = append(cases, entry{args: args})
	}
	for _, vars := range parityEnvironments {
		cases = append(cases, entry{args: "serve --home data", vars: vars})
	}
	run := func(binary string, c entry) (outcome, string) {
		home := t.TempDir()
		ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, binary, strings.Fields(c.args)...)
		cmd.Dir = home
		cmd.Env = append([]string{asBinary + "=1", "PATH=" + os.Getenv("PATH"), "HOME=" + home,
			"CALIN_DRY_RUN=1", "CALIN_LOG=off", "GIT_CONFIG_NOSYSTEM=1"}, strings.Fields(c.vars)...)
		var stdout, stderr strings.Builder
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		_ = cmd.Run()
		if ctx.Err() != nil {
			t.Fatalf("%s %q did not stop", binary, c.args)
		}
		normal := func(s string) string { return strings.ReplaceAll(s, home, "$HOME") }
		return outcome{cmd.ProcessState.ExitCode(), normal(stdout.String()), normal(stderr.String())}, normal(written(t, home))
	}
	for _, c := range cases {
		want, wantFiles := run(rust, c)
		got, gotFiles := run(self, c)
		// The one command Rust does not have.
		for _, line := range []string{"  import  Copy the data directory of the Rust server into this one\n"} {
			got.stdout = strings.Replace(got.stdout, line, "", 1)
			got.stderr = strings.Replace(got.stderr, line, "", 1)
		}
		if got != want {
			t.Errorf("%q %q:\n go   %+v\n rust %+v", c.args, c.vars, got, want)
		}
		if gotFiles != wantFiles {
			t.Errorf("%q %q wrote:\n go   %s\n rust %s", c.args, c.vars, gotFiles, wantFiles)
		}
	}
	t.Logf("%d cases", len(cases))
}

// written is every file a run left in its home, git's own folders aside.
func written(t *testing.T, home string) string {
	t.Helper()
	var out strings.Builder
	must(t, filepath.WalkDir(home, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.Name() == ".git" {
			return filepath.SkipDir
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		fmt.Fprintf(&out, "%s %s\n", path, info.Mode())
		if d.Type().IsRegular() {
			data, err := os.ReadFile(path)
			out.Write(data)
			return err
		}
		return nil
	}))
	return out.String()
}
