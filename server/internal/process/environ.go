package process

import (
	"os"
	"slices"
	"strings"
)

// ofThisServer names a data directory or a session: another program that read them would act on
// this server's.
var ofThisServer = []string{"CALIN_HOME", "CALIN_SESSION_ID", "CALIN_ARTIFACTS_DIR"}

// Environ is the server's environment without the variables called names.
func Environ(names ...string) []string {
	return slices.DeleteFunc(os.Environ(), func(entry string) bool {
		name, _, _ := strings.Cut(entry, "=")
		return slices.Contains(names, name)
	})
}

// UserEnviron is [Environ] for a command of the user, an agent or a terminal.
func UserEnviron(names ...string) []string {
	return Environ(slices.Concat(names, ofThisServer)...)
}
