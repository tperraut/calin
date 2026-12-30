package main

import (
	"bytes"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"calin/internal/testkit"
	"calin/internal/update"
)

const asBinary = "CALIN_TEST_AS_BINARY"

func TestMain(m *testing.M) {
	if os.Getenv(asBinary) == "1" {
		main()
		return
	}
	testkit.Main(m)
}

// environment leaves the test with a fake home folder and only the CALIN_ variables it names.
func environment(t *testing.T, vars ...string) (home string) {
	t.Helper()
	for _, pair := range os.Environ() {
		if name, _, _ := strings.Cut(pair, "="); strings.HasPrefix(name, "CALIN_") && name != testkit.Marker {
			t.Setenv(name, "")
			os.Unsetenv(name)
		}
	}
	home = t.TempDir()
	t.Setenv("HOME", home)
	for _, pair := range vars {
		name, value, _ := strings.Cut(pair, "=")
		t.Setenv(name, value)
	}
	return home
}

type outcome struct {
	code           int
	stdout, stderr string
}

func command(t *testing.T, args ...string) outcome {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := calin(t.Context(), update.Arrive(version, update.Running()), args, &stdout, &stderr)
	return outcome{code, stdout.String(), stderr.String()}
}

func asCalin(t *testing.T, home string, vars []string, args ...string) *exec.Cmd {
	t.Helper()
	self, err := os.Executable()
	must(t, err)
	cmd := exec.CommandContext(t.Context(), self, args...)
	cmd.Env = []string{asBinary + "=1", "HOME=" + home}
	for _, name := range []string{"PATH", "TMPDIR", testkit.Marker} {
		cmd.Env = append(cmd.Env, name+"="+os.Getenv(name))
	}
	cmd.Env = append(cmd.Env, vars...)
	cmd.Dir = home
	return cmd
}

func binary(t *testing.T, home string, vars []string, args ...string) outcome {
	t.Helper()
	cmd := asCalin(t, home, vars, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	if _, exited := err.(*exec.ExitError); err != nil && !exited {
		t.Fatal(err)
	}
	return outcome{cmd.ProcessState.ExitCode(), stdout.String(), stderr.String()}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func contains(t *testing.T, text string, wanted ...string) {
	t.Helper()
	for _, w := range wanted {
		if !strings.Contains(text, w) {
			t.Errorf("%q is not in:\n%s", w, text)
		}
	}
}

func tree(t *testing.T, root string) []string {
	t.Helper()
	var out []string
	must(t, filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		out = append(out, path+" "+info.Mode().String()+" "+info.ModTime().String())
		return nil
	}))
	return out
}

func unchanged(t *testing.T, root string, before []string) {
	t.Helper()
	if after := tree(t, root); !slices.Equal(before, after) {
		t.Errorf("%s changed:\n%s\nwas\n%s", root, strings.Join(after, "\n"), strings.Join(before, "\n"))
	}
}

func TestTheBinaryHoldsNoTestCode(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", ".").Output()
	must(t, err)
	if !strings.Contains(string(out), "calin/internal/auth\n") || strings.Contains(string(out), "calin/internal/testkit") {
		t.Errorf("not the packages a server is made of:\n%s", out)
	}
}
