package git

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"testing"
	"time"
)

func setup(t *testing.T, dir, command string) SetupRun {
	t.Helper()
	return must(RunSetup(t.Context(), dir, command, ampleLimit, nil))(t)
}

func failedWith(t *testing.T, ran SetupRun, status string) {
	t.Helper()
	isTrue(t, ran.End == Exited && !ran.Succeeded(), ran)
	equal(t, ran.Status.String(), status)
}

func TestLiveOutputHearsWhatTheCommandWritesWhileItRuns(t *testing.T) {
	t.Parallel()
	dir := newSandbox(t).dir("work")
	var heard bytes.Buffer
	first := time.Time{}
	live := func(chunk []byte) {
		if heard.Len() == 0 {
			first = time.Now()
		}
		heard.Write(chunk)
	}
	ran := must(RunSetup(t.Context(), dir, "echo first; sleep 0.3; echo second >&2; exit 3", ampleLimit, live))(t)
	failedWith(t, ran, "exit status: 3")
	equal(t, ran.Output, "first\nsecond\n")
	equal(t, heard.String(), "first\nsecond\n")
	isTrue(t, time.Since(first) >= 250*time.Millisecond, time.Since(first))
}

func TestCommandRunsInTheDirectoryAndBothStreamsAreKeptInOrder(t *testing.T) {
	t.Parallel()
	dir := newSandbox(t).dir("work")
	ran := setup(t, dir, "echo one; echo two >&2; echo three; pwd; touch made.txt")
	isTrue(t, ran.Succeeded(), ran)
	equal(t, ran.Output, "one\ntwo\nthree\n"+dir+"\n")
	isTrue(t, exists(dir, "made.txt"))
	// No input: a command that reads sees the end at once.
	equal(t, setup(t, dir, "cat; echo done").Output, "done\n")
}

func TestFailingCommandReportsItsStatusAndWhatItSaid(t *testing.T) {
	t.Parallel()
	dir := newSandbox(t).dir("work")
	ran := setup(t, dir, "echo broken >&2; exit 3")
	failedWith(t, ran, "exit status: 3")
	equal(t, ran.Output, "broken\n")
	// A command the shell cannot even parse fails like any other.
	ran = setup(t, dir, "if then")
	isTrue(t, ran.End == Exited && !ran.Succeeded() && ran.Output != "", ran)

	fails[*NotFoundError](t, second(RunSetup(t.Context(), dir+"/gone", "true", ampleLimit, nil)))
}

func TestCommandOverTheLimitIsKilledWithWhatItStarted(t *testing.T) {
	t.Parallel()
	dir := newSandbox(t).dir("work")
	started := time.Now()
	ran := must(RunSetup(t.Context(), dir, "echo begun; sleep 60 & sleep 60; echo never", 200*time.Millisecond, nil))(t)
	equal(t, ran.End, TimedOut)
	equal(t, ran.Output, "begun\n")
	isTrue(t, time.Since(started) < 10*time.Second)
}

func cancelled(t *testing.T) context.Context {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	return ctx
}

func TestCancelledCommandIsKilled(t *testing.T) {
	t.Parallel()
	dir := newSandbox(t).dir("work")
	started := time.Now()
	equal(t, must(RunSetup(cancelled(t), dir, "sleep 60", ampleLimit, nil))(t).End, Cancelled)
	isTrue(t, time.Since(started) < 10*time.Second)
}

func TestBackgroundJobThatOutlivesTheCommandDoesNotHoldItUp(t *testing.T) {
	t.Parallel()
	dir := newSandbox(t).dir("work")
	started := time.Now()
	ran := setup(t, dir, "sleep 60 & echo started")
	isTrue(t, ran.Succeeded(), ran)
	equal(t, ran.Output, "started\n")
	isTrue(t, time.Since(started) < 10*time.Second)
}

func TestLongOutputKeepsItsEnd(t *testing.T) {
	t.Parallel()
	dir := newSandbox(t).dir("work")
	ran := setup(t, dir, "i=0; while [ $i -lt 30000 ]; do echo line-$i; i=$((i+1)); done")
	isTrue(t, ran.Succeeded())
	note, kept, _ := strings.Cut(ran.Output, "\n")
	contains(t, note, "[output truncated: last 65536 of ")
	equal(t, len(kept), setupOutputLimit)
	isTrue(t, strings.HasSuffix(kept, "line-29999\n"))
	equal(t, setup(t, dir, "printf short").Output, "short")
}

func TestTheNoteSaysWhatWasKeptOfHowMuchAndOnlyWhenSomethingWasCut(t *testing.T) {
	t.Parallel()
	dir := newSandbox(t).dir("work")
	printed := func(n int) string {
		return setup(t, dir, fmt.Sprintf("head -c %d /dev/zero | tr '\\0' a", n)).Output
	}
	whole := strings.Repeat("a", setupOutputLimit)
	isTrue(t, printed(setupOutputLimit) == whole)
	isTrue(t, printed(setupOutputLimit+5) == "[output truncated: last 65536 of 65541 bytes]\n"+whole)
}

func TestCheckReportsItsExitCodeAndTheLast16KiBOfItsOutput(t *testing.T) {
	t.Parallel()
	dir := newSandbox(t).dir("work")
	run := func(command string) CheckRun {
		t.Helper()
		return must(RunCheck(t.Context(), dir, command, ampleLimit, nil))(t)
	}
	ran := run("echo fine; pwd")
	isTrue(t, ran.Passed() && ran.Complete, ran)
	equal(t, ran.Output, "fine\n"+dir+"\n")
	equal(t, ran.Bytes, len(ran.Output))

	exitedWith := func(ran CheckRun, code int) {
		t.Helper()
		got, exited := ran.Status.Code()
		isTrue(t, ran.End == Exited && !ran.Passed() && exited && got == code, ran)
	}
	ran = run("echo broken >&2; exit 7")
	exitedWith(ran, 7)
	equal(t, ran.Output, "broken\n")

	// The end of a long output, cut without a note: templates quote it.
	ran = run("i=0; while [ $i -lt 9000 ]; do echo line-$i; i=$((i+1)); done; exit 1")
	exitedWith(ran, 1)
	equal(t, len(ran.Output), CheckOutputLimit)
	isTrue(t, strings.HasSuffix(ran.Output, "line-8999\n"))

	slow := must(RunCheck(t.Context(), dir, "echo begun; sleep 60", 200*time.Millisecond, nil))(t)
	equal(t, slow.End, TimedOut)
	equal(t, slow.Output, "begun\n")
	equal(t, must(RunCheck(cancelled(t), dir, "sleep 60", ampleLimit, nil))(t).End, Cancelled)
	// A signal leaves no code.
	killed := run("kill -9 $$")
	_, exited := killed.Status.Code()
	isTrue(t, killed.End == Exited && !exited && !killed.Passed(), killed)
}
