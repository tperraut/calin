package git

import (
	"os"
	"os/exec"
	"testing"
)

func stateOf(t *testing.T, dir, path string) FileState {
	t.Helper()
	return must(FileStates(dir, []string{path}))(t)[0]
}

func TestFileIsKnownByItsContentAndItsExecutableBit(t *testing.T) {
	t.Parallel()
	dir := newSandbox(t).dir("d")
	write(t, dir, "a.txt", "one\n")
	first := stateOf(t, dir, "a.txt")
	// SHA-256 of "one\n".
	const sum = "2c8b08da5ce60398e1f19af0e5dccc744df274b826abe585eaba68c525434806"
	equal[FileState](t, first, FileRegular{SHA256: sum})
	// Same length, same line count, other bytes.
	write(t, dir, "a.txt", "two\n")
	isTrue(t, stateOf(t, dir, "a.txt") != first)
	write(t, dir, "a.txt", "one\n")
	equal(t, stateOf(t, dir, "a.txt"), first)
	check(t, os.Chmod(dir+"/a.txt", 0o755))
	equal[FileState](t, stateOf(t, dir, "a.txt"), FileRegular{SHA256: sum, Executable: true})
}

func TestLinksPipesAndDirectoriesAreNeverOpened(t *testing.T) {
	t.Parallel()
	dir := newSandbox(t).dir("d")
	symlink(t, "/dev/zero", dir, "zero")
	mkdir(t, dir+"/sub")
	check(t, exec.Command("mkfifo", dir+"/pipe").Run())
	states := must(FileStates(dir, []string{"zero", "sub", "pipe", "missing", "sub/missing", "../x"}))(t)
	equal(t, states, []FileState{
		FileLink{"/dev/zero"}, FileOther{}, FileOther{}, FileAbsent{}, FileAbsent{}, FileOther{},
	})
}

func TestFileInAnUnreadableDirectoryIsOther(t *testing.T) {
	t.Parallel()
	dir := newSandbox(t).dir("d")
	write(t, dir, "locked/f.txt", "f\n")
	lock(t, dir+"/locked")
	equal[FileState](t, stateOf(t, dir, "locked/f.txt"), FileOther{})
}

func TestDirectoryThatIsGoneFailsTheCall(t *testing.T) {
	t.Parallel()
	isTrue(t, second(FileStates(newSandbox(t).path("gone"), []string{"a"})) != nil)
}
