package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"calin/internal/install"
)

func mode(t *testing.T, path string) os.FileMode {
	t.Helper()
	info, err := os.Stat(path)
	must(t, err)
	return info.Mode().Perm()
}

func read(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	must(t, err)
	return string(data)
}

func TestInstallStagesTheFilesWithTheLayoutAndTheSecretKeptPrivate(t *testing.T) {
	environment(t)
	dir := t.TempDir()
	must(t, os.WriteFile(dir+"/secret", []byte("s3cret\r\n"), 0o600))
	staging := dir + "/staging"
	got := command(t, "server", "install", "--domain", "calin.example.com", "--issuer", "https://issuer.example.com/",
		"--client-id", "calin", "--client-secret-file", dir+"/secret", "--allow", "alice@example.com",
		"--user", "agents", "--data-dir", "/srv/calin", "--binary", "/opt/calin/calin", "--port", "4999",
		"--repos-dir", "/srv/repos", "--staging", staging)
	if got.code != 0 {
		t.Fatal(got.stderr)
	}
	contains(t, got.stdout, "Wrote 3 files to "+staging+":\n  calin.service  ->  /etc/systemd/system/calin.service\n",
		"\nNothing on this machine was changed. To install, run these in order:\n\n",
		"\nThen verify with: calin server check --domain calin.example.com --issuer https://issuer.example.com/\n")
	if mode(t, staging) != 0o700 || mode(t, staging+"/calin.env") != 0o600 || mode(t, staging+"/calin.service") != 0o644 || mode(t, staging+"/calin.caddy") != 0o644 {
		t.Error("wrong modes")
	}
	env := read(t, staging+"/calin.env")
	contains(t, env, "s3cret\n")
	if strings.Contains(env, "\r") || strings.Contains(got.stdout+got.stderr, "s3cret") {
		t.Error("the secret is not kept as it should be")
	}
	contains(t, read(t, staging+"/calin.service"), "\nUser=agents\n",
		"\nExecStart=/opt/calin/calin serve --bind 127.0.0.1:4999 --home /srv/calin\n", "/srv/repos")
	contains(t, read(t, staging+"/calin.caddy"), "calin.example.com")
}

func TestInstallStagesUnderTheCurrentFolderByDefault(t *testing.T) {
	environment(t)
	dir, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	t.Chdir(dir)
	got := command(t, "server", "install", "--domain", "calin.example.com", "--issuer", "https://issuer.example.com/",
		"--client-id", "calin", "--allow", "alice@example.com")
	if got.code != 0 {
		t.Fatal(got.stderr)
	}
	contains(t, got.stdout, "Wrote 3 files to "+dir+"/calin-install:\n")
}

func TestInstallRefusesBeforeWritingAnything(t *testing.T) {
	environment(t)
	dir := t.TempDir()
	staging := dir + "/staging"
	install := func(extra ...string) outcome {
		return command(t, append([]string{"server", "install", "--domain", "calin.example.com", "--client-id", "calin",
			"--allow", "alice@example.com", "--staging", staging}, extra...)...)
	}
	got := install("--issuer", "https://issuer.example.com/", "--client-secret-file", dir+"/no-secret")
	if got.code != 1 || got.stderr != "Error: cannot read the client secret from "+dir+"/no-secret\n\nCaused by:\n    No such file or directory (os error 2)\n" {
		t.Errorf("%+v", got)
	}
	must(t, os.WriteFile(dir+"/binary-secret", []byte{0xff}, 0o600))
	got = install("--issuer", "https://issuer.example.com/", "--client-secret-file", dir+"/binary-secret")
	contains(t, got.stderr, "stream did not contain valid UTF-8")
	got = install("--issuer", "http://issuer.example.com/", "--port", "80")
	if got.code != 1 || !strings.HasPrefix(got.stderr, "Error: the installation cannot be planned:\n") {
		t.Errorf("%+v", got)
	}
	if _, err := os.Lstat(staging); err == nil {
		t.Error("the staging folder was created")
	}
}

func checkArgs(t *testing.T, extra ...string) invocation {
	t.Helper()
	got, stop := parse(append([]string{"server", "check", "--domain", "calin.example.com", "--issuer", "https://issuer.example.com/"}, extra...))
	if stop != nil {
		t.Fatal(stop.stderr)
	}
	return got
}

func TestCheckFailsOnlyWhenAnEssentialCheckFails(t *testing.T) {
	for status, c := range map[install.Status]struct {
		usable bool
		says   string
	}{
		install.Pass:          {true, "Usable: "},
		install.CouldNotCheck: {true, "\nSome checks could not run from here; nothing that ran failed.\n"},
		install.Fail:          {false, "Usable: "},
	} {
		var out bytes.Buffer
		err := checkWith(t.Context(), checkArgs(t, "--port", "4999"), &out, func(_ context.Context, target install.CheckTarget) install.CheckReport {
			if target.Domain() != "calin.example.com" || target.Issuer() != "https://issuer.example.com/" || target.Layout().Port != 4999 {
				t.Errorf("%+v", target)
			}
			return install.CheckReport{Results: []install.CheckResult{{Check: install.PublicURL, Status: status, Reason: "reason"}}}
		})
		if (err == nil) != c.usable || err != nil && err.Error() != "the installation is not usable yet" {
			t.Errorf("%v: %v", status, err)
		}
		contains(t, out.String(), "reason", c.says)
	}
}

func TestCheckRefusesABadLayout(t *testing.T) {
	err := checkWith(t.Context(), checkArgs(t, "--port", "80"), &bytes.Buffer{}, func(context.Context, install.CheckTarget) install.CheckReport {
		t.Error("checked a layout that is not valid")
		return install.CheckReport{}
	})
	if err == nil || !strings.HasPrefix(err.Error(), "the installation cannot be checked:\n") {
		t.Error(err)
	}
}

func TestUninstallNeedsAValidLayoutOnly(t *testing.T) {
	environment(t)
	for _, args := range [][]string{{"server", "uninstall"}, {"server", "uninstall", "--user", "agents", "--port", "4999"}} {
		got := command(t, args...)
		if got.code != 0 {
			t.Fatal(got.stderr)
		}
		contains(t, got.stdout, "Nothing is removed for you. To uninstall, run:\n\n")
	}
	got := command(t, "server", "uninstall", "--port", "80")
	if got.code != 1 || !strings.HasPrefix(got.stderr, "Error: the layout is not valid:\n") {
		t.Errorf("%+v", got)
	}
}
