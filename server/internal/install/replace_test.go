package install

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestReplaceCommands(t *testing.T) {
	d := Download{URL: "https://github.com/tperraut/calin/releases/download/v1.2.3/calin-linux-amd64", SHA256: "abc"}
	got := replaceCommands("linux", d, "/usr/local/bin/calin", true)
	want := []string{
		`cd "$(mktemp -d)"`,
		"curl -fL -o calin-linux-amd64 https://github.com/tperraut/calin/releases/download/v1.2.3/calin-linux-amd64",
		"echo 'abc  calin-linux-amd64' | sha256sum -c - && sudo install -m 0755 calin-linux-amd64 /usr/local/bin/calin",
		"sudo systemctl restart calin.service",
	}
	if !slices.Equal(got, want) {
		t.Errorf("%q", got)
	}
	d.URL += "/$(id)"
	got = replaceCommands("darwin", d, "/opt/it's mine/calin", false)
	want = []string{
		want[0],
		"curl -fL -o '$(id)' '" + d.URL + "'",
		`echo 'abc  $(id)' | shasum -a 256 -c - && sudo install -m 0755 '$(id)' '/opt/it'\''s mine/calin'`,
		"# then restart Calin",
	}
	if !slices.Equal(got, want) {
		t.Errorf("%q", got)
	}
}

func TestTheUnitStartsTheBinary(t *testing.T) {
	real := filepath.Join(t.TempDir(), "calin-1")
	link := filepath.Join(filepath.Dir(real), "calin")
	if err := os.WriteFile(real, nil, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		unit, binary string
		want         bool
	}{
		{RenderUnit(ServiceLayout{Binary: "/usr/local/bin/calin"}), "/usr/local/bin/calin", true},
		{RenderUnit(ServiceLayout{Binary: link}), real, true},
		{RenderUnit(ServiceLayout{Binary: "/usr/local/bin/calin"}), real, false},
		{"[Service]\nUser=calin\n", real, false},
	} {
		if got := starts(c.unit, c.binary); got != c.want {
			t.Errorf("%s: %v\n%s", c.binary, got, c.unit)
		}
	}
}
