package install

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// Download is a release's binary for this system.
type Download struct{ URL, SHA256 string }

// ReplaceCommands are what a person runs, in one shell, to put a download in the place of binary.
// The last one restarts the service, or says to restart Calin.
func ReplaceCommands(d Download, binary string) []string {
	return replaceCommands(runtime.GOOS, d, binary, isService(binary))
}

func replaceCommands(goos string, d Download, binary string, service bool) []string {
	check := "sha256sum -c -"
	if goos == "darwin" {
		check = "shasum -a 256 -c -"
	}
	restart := "# then restart Calin"
	if service {
		restart = "sudo systemctl restart " + UnitName
	}
	name := d.URL[strings.LastIndexByte(d.URL, '/')+1:]
	return []string{
		`cd "$(mktemp -d)"`,
		"curl -fL -o " + shellQuote(name) + " " + shellQuote(d.URL),
		"echo " + shellQuote(d.SHA256+"  "+name) + " | " + check + " && sudo install -m 0755 " + shellQuote(name) + " " + shellQuote(binary),
		restart,
	}
}

// isService says whether the installed service runs this binary.
func isService(binary string) bool {
	unit, err := os.ReadFile(UnitPath)
	return err == nil && starts(string(unit), binary)
}

func starts(unit, binary string) bool {
	for _, line := range normalizeUnit(unit) {
		if command, ok := strings.CutPrefix(line, "ExecStart="); ok {
			program, _, _ := strings.Cut(command, " ")
			if real, err := filepath.EvalSymlinks(program); err == nil {
				program = real
			}
			return program == binary
		}
	}
	return false
}
