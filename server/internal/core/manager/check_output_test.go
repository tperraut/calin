package manager

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"calin/internal/core"
	"calin/internal/git"
	"calin/internal/proto"
)

func captured(t *testing.T, dir, command, session string) (git.CheckRun, *string) {
	t.Helper()
	run, preview, err := runCheck(t.Context(), dir, command, 10*time.Second, session, "check-test")
	check(t, err)
	return run, preview
}

func wantFiles(t *testing.T, dir string, count int) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	check(t, err)
	if len(entries) != count {
		t.Fatalf("%v, not %d files", entries, count)
	}
}

// wantSaid checks what a preview says; words after a `!` must not be there.
func wantSaid(t *testing.T, preview *string, words ...string) string {
	t.Helper()
	if preview == nil {
		t.Fatal("there is no preview")
	}
	for _, word := range words {
		word, absent := strings.CutPrefix(word, "!")
		if strings.Contains(*preview, word) == absent {
			t.Fatalf("%q, absent: %t, in\n%.300s", word, absent, *preview)
		}
	}
	return *preview
}

func wantSuffix(t *testing.T, all, suffix string) {
	t.Helper()
	if !strings.HasSuffix(all, suffix) {
		t.Fatalf("...%q does not end with %.80q", all[max(0, len(all)-80):], suffix)
	}
}

func TestExactlyEightMibCanBeRecovered(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	run, preview := captured(t, dir, "yes x | head -4194304", dir)
	equal(t, run.Passed(), true)
	wantSaid(t, preview, "read_check_output id check-test offset 0", "8385024 of 8388608 bytes omitted")
	path := filepath.Join(dir, "check-test")
	meta, err := os.Stat(path)
	check(t, err)
	equal(t, meta.Size(), int64(8<<20))
	equal(t, meta.Mode().Perm(), os.FileMode(0o600))
	wantFiles(t, dir, 1)
	page, err := readCheckRange(path, 8<<20-2, CheckOutputPage)
	check(t, err)
	wantSuffix(t, page, "\nx\n")
}

func TestAPublicationFailureAtTheLimitLeavesOnlyTheOriginalFile(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	writeFile(t, dir, "check-test", "original")
	run, preview := captured(t, dir, "yes x | head -4194304", dir)
	wantSuffix(t, wantSaid(t, preview, "unavailable", "!8 MiB", "!read_check_output"), run.Output)
	kept, err := os.ReadFile(filepath.Join(dir, "check-test"))
	check(t, err)
	equal(t, string(kept), "original")
	wantFiles(t, dir, 1)
}

func TestOneExtraByteDiscardsTheCaptureAndKeepsTheFailureTail(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	run, preview := captured(t, dir, "yes x | head -4194304; printf '!' >&2; exit 7", dir)
	code, exited := run.Status.Code()
	equal(t, exited && code == 7, true)
	equal(t, run.Bytes, 8<<20+1)
	equal(t, len(run.Output), git.CheckOutputLimit)
	said := wantSaid(t, preview, "exit status 7", "8 MiB", "unavailable", "No file saved", "!read_check_output")
	wantSuffix(t, said, run.Output)
	wantSuffix(t, said, "!")
	wantFiles(t, dir, 0)
}

func TestALingeringDrainNeverGetsAFileToWrite(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	session := filepath.Join(dir, "session")
	check(t, os.Mkdir(session, 0o755))
	run, preview := captured(t, dir, `yes x | head -3000
perl -MPOSIX -e 'POSIX::setsid(); mkdir "ready"; sleep 2; print "late"' &
while [ ! -d ready ]; do sleep 0.01; done
ls -A session
printf done`, session)
	equal(t, run.Passed() && !run.Complete, true)
	// More would mean that a file was visible while the output was read.
	equal(t, run.Bytes, 6004)
	wantSuffix(t, wantSaid(t, preview, "unavailable", "total size unknown", "!read_check_output"), run.Output)
	wantFiles(t, session, 0)
}

func TestNothingIsKeptOnceTheCaptureWasTaken(t *testing.T) {
	kept := &capture{bytes: []byte{}}
	kept.add([]byte("in time"))
	equal(t, string(kept.take()), "in time")
	kept.add([]byte("late"))
	equal(t, kept.take() == nil, true)
}

func TestShortOutputsAreNotSavedAndPartialFilesAreNeverAdvertised(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	run, preview := captured(t, dir, "yes x | head -2048", dir)
	equal(t, len(run.Output), 4096)
	equal(t, preview == nil, true)
	wantFiles(t, dir, 0)
	short := []byte(strings.Repeat("x", 4096))
	run.Bytes, run.Output = 4097, run.Output+"x"
	wantSaid(t, checkPreview(&run, short, dir, "check-test"), "unavailable")
	wantFiles(t, dir, 0)
}

func TestLossyTextDoesNotCountReplacementBytesAsSourceBytes(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	_, preview := captured(t, dir, `yes x | head -2048; printf '\377'`, dir)
	wantSuffix(t, wantSaid(t, preview, "4097 bytes, omitted count unknown"), "�")
}

func TestRangesAdvanceByRawBytesEvenWithInvalidInput(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, "output")
	data := []byte(strings.Repeat("x", 4095))
	data[0] = 0xff
	check(t, os.WriteFile(path, append(data, "🦦"...), 0o600))
	first, err := readCheckRange(path, 0, CheckOutputPage)
	check(t, err)
	wantSaid(t, &first, "next offset 4095 of 4099")
	second, err := readCheckRange(path, 4095, CheckOutputPage)
	check(t, err)
	wantSuffix(t, second, "]\n🦦")
	for _, refusal := range []struct {
		offset uint64
		limit  int
		want   error
	}{
		{4099, CheckOutputPage, errPastTheEnd},
		{1 << 63, CheckOutputPage, errPastTheEnd},
		{4096, CheckOutputPage, errInsideARune},
		{4095, 3, errRuneTooLong},
		{0, 0, errPageLimit},
		{0, CheckOutputPage + 1, errPageLimit},
	} {
		_, err := readCheckRange(path, refusal.offset, refusal.limit)
		equal(t, err, refusal.want)
	}
	_, err = readCheckRange(dir, 0, CheckOutputPage)
	equal(t, err, errNoCheckOutput)
}

func TestAReplacedOutputCannotRedirectTheTool(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	writeFile(t, dir, "private", "secret")
	path := filepath.Join(dir, "output")
	check(t, os.Symlink(filepath.Join(dir, "private"), path))
	_, err := readCheckRange(path, 0, CheckOutputPage)
	equal(t, err, errNoCheckOutput)
}

func TestUnavailableStorageKeepsTheFailureAndTheExistingTail(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	run, preview := captured(t, dir, "yes a | head -10000; printf broken >&2; exit 6", filepath.Join(dir, "missing"))
	said := wantSaid(t, preview, "unavailable", "exit status 6", "3622 of 20006 bytes omitted", "cannot prove absence", "!read_check_output")
	wantSuffix(t, said, run.Output)
	wantSuffix(t, said, "broken")
}

func TestIncompleteDrainsNeverPublishTheFile(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	run := git.CheckRun{End: git.TimedOut}
	wantSaid(t, checkPreview(&run, []byte{}, dir, "check-test"), "timed out", "unavailable")
	wantFiles(t, dir, 0)
}

// TestATailKeepsTheEndAndWholeCharacters is for the output of a check, whose tail is cut again once
// its broken bytes were replaced.
func TestATailKeepsTheEndAndWholeCharacters(t *testing.T) {
	equal(t, tailOf("short", 16), "short")
	equal(t, tailOf("abcdef", 3), "def")
	// Never half a character: the cut moves forward to the next one.
	equal(t, tailOf("aé€b", 4), "€b")
	equal(t, tailOf("aé€b", 3), "b")
}

func TestAnAgentReadsOnlyTheChecksOfItsOwnSessionAndOnlyWhenTheyAreKept(t *testing.T) {
	f := newFixture(t)
	wanted := request("check it", "puppet")
	wanted.TaskPreferences = &proto.TaskPreferences{CheckOutput: new(true)}
	id := f.create(wanted).Session.ID
	f.agent()
	agent := core.AgentRef{SessionID: id, AgentID: "lead"}
	key := f.m.ids.Next()
	writeFile(t, f.m.store.Home().SessionDir(id), "check-"+key, "all of it")

	page, err := f.m.ReadCheckOutput(f.ctx, agent, "check-"+strings.ToLower(key), 4, 5)
	check(t, err)
	equal(t, page, "[Partial check output, next offset 9 of 9 bytes. A range cannot prove absence.]\nof it")

	other := core.AgentRef{SessionID: f.session("another", "puppet"), AgentID: "lead"}
	f.agent()
	equal(t, f.m.CheckOutputEnabled(f.ctx, other), false)
	for _, refusal := range []struct {
		agent core.AgentRef
		id    string
	}{
		{other, "check-" + key},
		{core.AgentRef{SessionID: unknownID}, "check-" + key},
		{agent, key},
		{agent, "check-" + unknownID},
		{agent, "check-../events.ndjson"},
		{agent, "events.ndjson"},
	} {
		_, err := f.m.ReadCheckOutput(f.ctx, refusal.agent, refusal.id, 0, 10)
		equal(t, err, errNoCheckOutput)
	}

	settings := f.m.Settings()
	settings.TaskPreferences = &proto.TaskPreferences{CheckOutput: new(true)}
	f.configure(settings)
	equal(t, f.m.CheckOutputEnabled(f.ctx, other), true)
}
