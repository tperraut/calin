package git

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"calin/internal/proto"
)

const fakeGh = `#!/bin/sh
dir=$(dirname "$0")
key="$1-$2"
for arg in "$@"; do printf '%s\n' "$arg"; done >> "$dir/args-$key"
printf '%s\n' "$key" >> "$dir/log"
printf '%s|%s|%s\n' "$GH_PROMPT_DISABLED" "$GH_NO_UPDATE_NOTIFIER" "$(pwd)" > "$dir/env-$key"
case "$*" in *--body-file=-*) cat > "$dir/stdin-$key" ;; esac
if [ -f "$dir/sleep-$key" ]; then sleep "$(cat "$dir/sleep-$key")"; fi
if [ -f "$dir/err-$key" ]; then cat "$dir/err-$key" >&2; fi
if [ -f "$dir/out-$key" ]; then cat "$dir/out-$key"; fi
if [ -f "$dir/code-$key" ]; then exit "$(cat "$dir/code-$key")"; fi
exit 0
`

type fakeGitHub struct {
	GitHub
	t       *testing.T
	sandbox sandbox
	bin     string

	work string
}

func newFakeGitHub(t *testing.T) fakeGitHub {
	t.Helper()
	s := newSandbox(t)
	bin := s.dir("bin")
	writeExecutable(t, bin+"/gh", fakeGh)
	return fakeGitHub{NewGitHub(bin + "/gh").WithTimeout(30 * time.Second), t, s, bin, s.dir("work")}
}

func newFakeClone(t *testing.T) fakeGitHub {
	t.Helper()
	return newFakeCloneOf(t, "https://github.com/acme/api.git")
}

func newFakeCloneOf(t *testing.T, remote string) fakeGitHub {
	t.Helper()
	f := newFakeGitHub(t)
	f.work = f.sandbox.repo("api")
	if remote != "" {
		git(t, f.work, "remote", "add", "origin", remote)
	}
	return f
}

func (f fakeGitHub) set(file, content string) {
	f.t.Helper()
	write(f.t, f.bin, file, content)
}

func (f fakeGitHub) answer(key string, value any) {
	f.t.Helper()
	f.set("out-"+key, toJSON(f.t, value))
}

func (f fakeGitHub) failWith(key, stderr string) {
	f.t.Helper()
	f.set("code-"+key, "1")
	f.set("err-"+key, stderr)
}

func (f fakeGitHub) read(file string) string {
	content, _ := os.ReadFile(filepath.Join(f.bin, file))
	return string(content)
}

func (f fakeGitHub) args(key string) []string { return lines(f.read("args-" + key)) }

func (f fakeGitHub) forget(key string) {
	f.t.Helper()
	remove(f.t, f.bin, "args-"+key)
}

func (f fakeGitHub) log() []string { return lines(f.read("log")) }

func toJSON(t *testing.T, value any) string {
	t.Helper()
	return string(must(json.Marshal(value))(t))
}

type object = map[string]any

func with(base, overrides object) object {
	base = maps.Clone(base)
	maps.Copy(base, overrides)
	return base
}

func without(base object, field string) object {
	base = maps.Clone(base)
	delete(base, field)
	return base
}

func listed(t *testing.T, raw object) proto.WorkPullRequest {
	t.Helper()
	return must(must(decodeAnswer[rawWorkPullRequest](toJSON(t, raw)))(t).work("pr list"))(t)
}

func TestAttachmentRejectsAnOversizedDownloadWithoutTruncatingIt(t *testing.T) {
	t.Parallel()
	f := newFakeGitHub(t)
	id, ok := ParseAttachmentID("AB12cdef-1234-4321-9012-abcdef123456")
	isTrue(t, ok)
	reply := "HTTP/2.0 200 OK\r\nContent-Type: image/gif\r\n\r\nGIF89a" + strings.Repeat("\x00", 10*mib-6)
	f.set("out-api---include", reply)
	body, ok := f.Attachment(t.Context(), id)
	isTrue(t, ok && len(body) == 10*mib, ok, len(body))
	equal(t, f.args("api---include"),
		[]string{"api", "--include", "https://github.com/user-attachments/assets/ab12cdef-1234-4321-9012-abcdef123456"})
	for _, excess := range []int{1, 128 * 1024} {
		f.set("out-api---include", reply+strings.Repeat("\x00", excess))
		_, ok = f.Attachment(t.Context(), id)
		isTrue(t, !ok, excess)
	}
}

func TestAttachmentIsOnlyReadFromAnAnswerThatHasIt(t *testing.T) {
	for _, id := range []string{"", "ab12cdef-1234-4321-9012-abcdef12345", "ab12cdef-1234-4321-9012-abcdef12345g", "ab12cdef01234-4321-9012-abcdef123456"} {
		_, ok := ParseAttachmentID(id)
		isTrue(t, !ok, id)
	}
	for _, answer := range []string{"", "GIF89a", "HTTP/2.0 404 Not Found\r\n\r\nx", "HTTP/2.0 200 OK\r\n", "x\r\n\r\nHTTP/2.0 200 OK\r\n\r\n"} {
		_, ok := attachmentBody([]byte(answer))
		isTrue(t, !ok, answer)
	}
}

func TestStatusTellsAUsableGhFromAMissingOneAndFromNoLogin(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	f := newFakeGitHub(t)
	equal(t, f.Status(ctx), "")
	equal(t, f.args("auth-status"), []string{"auth", "status", "--active"})
	isTrue(t, strings.HasPrefix(f.read("env-auth-status"), "1|"))

	f.failWith("auth-status", "You are not logged into any GitHub hosts.")
	equal(t, f.Status(ctx), "the GitHub CLI is not signed in: run `"+f.bin+"/gh auth login` on this machine")

	missing := f.sandbox.path("nope/gh")
	equal(t, NewGitHub(missing).Status(ctx), "the GitHub CLI (`"+missing+"`) was not found on this machine")

	write(t, f.sandbox.root, "plain", "not a program")
	plain := f.sandbox.path("plain")
	equal(t, NewGitHub(plain).Status(ctx),
		"the GitHub CLI (`"+plain+"`) cannot be run: Permission denied (os error 13)")

	f.set("code-auth-status", "0")
	f.set("sleep-auth-status", "30")
	equal(t, f.WithTimeout(200*time.Millisecond).Status(ctx),
		"`"+f.bin+"/gh auth status` did not answer within 0 seconds")
}

func TestTheViewerIsTheLoginGhPrints(t *testing.T) {
	t.Parallel()
	f := newFakeGitHub(t)
	f.set("out-api-user", "octocat\n")
	equal(t, must(f.Viewer(t.Context()))(t), "octocat")
	equal(t, f.args("api-user"), []string{"api", "user", "--jq=.login"})
}

func TestOldGhWithoutTheActiveFlagIsAskedAgainWithoutIt(t *testing.T) {
	t.Parallel()
	bin := newSandbox(t).path("gh")
	writeExecutable(t, bin,
		"#!/bin/sh\ncase \"$*\" in *--active*) echo 'unknown flag: --active' >&2; exit 1;; esac\n")
	equal(t, NewGitHub(bin).Status(t.Context()), "")
}

func TestFailingGhIsAnErrorWithWhatItSaid(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	f := newFakeClone(t)
	f.failWith("pr-view", "HTTP 502: Bad Gateway\n")
	equal(t, *fails[*CommandError](t, second(f.PullRequestDetail(ctx, f.work, 99))),
		CommandError{f.bin + "/gh pr view", "HTTP 502: Bad Gateway"})
	f.set("code-pr-list", "4")
	equal(t, fails[*CommandError](t, second(f.ListPullRequests(ctx, f.work, OpenPullRequests, 30))).Stderr, "exit status: 4")

	fails[*IOError](t, second(NewGitHub(f.sandbox.path("nope/gh")).PullRequestDetail(ctx, f.work, 1)))
	fails[*NotFoundError](t, second(f.PullRequestDetail(ctx, f.work+"/gone", 1)))
}

func TestOutputThatIsNotTheJSONAskedForIsAnError(t *testing.T) {
	t.Parallel()
	f := newFakeClone(t)
	outputs := []string{"", "not json", `{"number": 12`, "[]", "null", toJSON(t, rawPull(nil)) + "x"}
	for _, wrong := range []object{
		without(rawPull(nil), "state"),
		without(rawPull(nil), "isDraft"),
		rawPull(object{"title": nil}),
		rawPull(object{"state": "LOCKED"}),
		rawPull(object{"number": "12"}),
		rawPull(object{"number": -1}),
		rawPull(object{"isDraft": "no"}),
		rawPull(object{"statusCheckRollup": object{"state": "SUCCESS"}}),
		rawPull(object{"statusCheckRollup": []any{nil}}),
	} {
		outputs = append(outputs, toJSON(t, wrong))
	}
	for _, output := range outputs {
		f.set("out-pr-view", output)
		err := fails[*CommandError](t, second(f.PullRequestDetail(t.Context(), f.work, 12)), output)
		isTrue(t, strings.HasPrefix(err.Error(), "`gh pr view` failed: its output is not what was asked for: "), err)
	}
	f.answer("pr-list", rawPull(nil))
	fails[*CommandError](t, second(f.ListPullRequests(t.Context(), f.work, OpenPullRequests, 30)))
}

func TestGhThatHangsIsKilledAtTheLimit(t *testing.T) {
	t.Parallel()
	f := newFakeClone(t)
	f.set("sleep-pr-view", "30")
	started := time.Now()
	err := second(f.WithTimeout(200*time.Millisecond).PullRequestDetail(t.Context(), f.work, 12))
	equal(t, *fails[*CommandError](t, err), CommandError{f.bin + "/gh pr view", "no answer within 0 seconds"})
	isTrue(t, time.Since(started) < 10*time.Second)
}

func TestGhIsNotRunForACancelledCaller(t *testing.T) {
	t.Parallel()
	f := newFakeClone(t)
	fails[*IOError](t, second(f.PullRequestDetail(cancelled(t), f.work, 12)))
	equal(t, len(f.log()), 0)
}

func TestStateComesFromTheStateAndTheDraftFlag(t *testing.T) {
	for _, c := range []struct {
		state string
		draft bool
		want  proto.PullRequestState
	}{
		{"OPEN", true, proto.PullRequestStateDraft},
		{"OPEN", false, proto.PullRequestStateOpen},
		{"MERGED", false, proto.PullRequestStateMerged},
		{"MERGED", true, proto.PullRequestStateMerged},
		{"CLOSED", false, proto.PullRequestStateClosed},
		{"CLOSED", true, proto.PullRequestStateClosed},
	} {
		equal(t, listed(t, rawPull(object{"state": c.state, "isDraft": c.draft})).State, c.want, c)
	}
}

func TestReviewComesFromTheReviewDecision(t *testing.T) {
	for decision, want := range map[any]proto.ReviewState{
		"APPROVED":          proto.ReviewStateApproved,
		"CHANGES_REQUESTED": proto.ReviewStateChangesRequested,
		"REVIEW_REQUIRED":   proto.ReviewStateNone,
		"":                  proto.ReviewStateNone,
		nil:                 proto.ReviewStateNone,
	} {
		equal(t, listed(t, rawPull(object{"reviewDecision": decision})).Review, want, decision)
	}
	equal(t, listed(t, without(rawPull(nil), "reviewDecision")).Review, proto.ReviewStateNone)
}

func TestChecksComeFromTheStatusCheckRollup(t *testing.T) {
	run := func(status, conclusion string) object {
		return object{"__typename": "CheckRun", "name": "ci", "status": status, "conclusion": conclusion}
	}
	status := func(state string) object {
		return object{"__typename": "StatusContext", "context": "ci", "state": state}
	}
	expect := func(want proto.CheckState, rollup ...any) {
		t.Helper()
		equal(t, listed(t, rawPull(object{"statusCheckRollup": rollup})).Checks, want, rollup)
	}
	passed := run("COMPLETED", "SUCCESS")

	expect(proto.CheckStateNone, []any{}...)
	equal(t, listed(t, rawPull(object{"statusCheckRollup": nil})).Checks, proto.CheckStateNone)
	equal(t, listed(t, without(rawPull(nil), "statusCheckRollup")).Checks, proto.CheckStateNone)

	for _, conclusion := range []string{"SUCCESS", "NEUTRAL", "SKIPPED"} {
		expect(proto.CheckStatePassing, run("COMPLETED", conclusion), passed)
	}
	expect(proto.CheckStatePassing, status("SUCCESS"))

	for _, waiting := range []string{"QUEUED", "IN_PROGRESS", "PENDING", "WAITING", "REQUESTED"} {
		expect(proto.CheckStatePending, passed, run(waiting, ""))
		expect(proto.CheckStatePending, run(waiting, ""), passed)
	}
	for _, waiting := range []string{"PENDING", "EXPECTED"} {
		expect(proto.CheckStatePending, status(waiting), passed)
	}
	expect(proto.CheckStatePending, run("COMPLETED", "SOMETHING_NEW"))
	expect(proto.CheckStatePending, object{"name": "bare"})

	for _, conclusion := range []string{"FAILURE", "CANCELLED", "TIMED_OUT", "ACTION_REQUIRED", "STARTUP_FAILURE"} {
		failed := run("COMPLETED", conclusion)
		expect(proto.CheckStateFailing, passed, run("IN_PROGRESS", ""), failed, passed)
		expect(proto.CheckStateFailing, failed, run("QUEUED", ""))
	}
	for _, state := range []string{"FAILURE", "ERROR"} {
		expect(proto.CheckStateFailing, passed, status("PENDING"), status(state))
	}
}

func TestTheFirstFailingCheckIsNamed(t *testing.T) {
	t.Parallel()
	pull := object{"number": 1, "title": "One", "state": "OPEN", "isDraft": false, "updatedAt": "2026-11-20T08:30:00Z",
		"url": "https://github.com/acme/api/pull/1", "headRefName": "one", "isCrossRepository": false}
	rollup := func(checks ...any) object { return with(pull, object{"statusCheckRollup": checks}) }
	passed := object{"name": "build", "status": "COMPLETED", "conclusion": "SUCCESS"}
	equal(t, listed(t, rollup(passed, object{"name": "lint", "status": "COMPLETED", "conclusion": "FAILURE"})).Failing, new("lint"))
	equal(t, listed(t, rollup(object{"context": "ci/deploy", "state": "ERROR"})).Failing, new("ci/deploy"))
	equal(t, listed(t, rollup(passed)).Failing, nil)
}
