package git

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"calin/internal/proto"
)

// fakeGh logs its arguments, its standard input and what it was started with, then answers with
// what the test left for the command next to it.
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

	// work is where `gh` is run: any directory will do for a fake.
	work string
}

func newFakeGitHub(t *testing.T) fakeGitHub {
	t.Helper()
	s := newSandbox(t)
	bin := s.dir("bin")
	writeExecutable(t, bin+"/gh", fakeGh)
	return fakeGitHub{NewGitHub(bin + "/gh").WithTimeout(30 * time.Second), t, s, bin, s.dir("work")}
}

// newFakeClone is a fake whose work is a clone of a repository on GitHub.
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

// with is base with the fields of overrides.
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

func aPullRequest(overrides object) object {
	return with(object{
		"number":            12,
		"url":               "https://github.com/acme/api/pull/12",
		"title":             "Add the thing",
		"state":             "OPEN",
		"isDraft":           true,
		"statusCheckRollup": []any{},
		"reviewDecision":    "",
		"body":              "What it does.",
		"headRefName":       "calin/add-the-thing-abc123",
		"isCrossRepository": false,
		"somethingNew":      object{"ignored": true},
	}, overrides)
}

func infoOf(t *testing.T, raw object) PullRequestInfo {
	t.Helper()
	return must(decodeAnswer[rawPullRequest](toJSON(t, raw)))(t).info()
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

	// Present but not something that runs.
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

func TestTheOpenPullRequestOfABranchIsFoundAmongWhatGhLists(t *testing.T) {
	t.Parallel()
	f := newFakeGitHub(t)
	const branch = "calin/add-the-thing-abc123"
	f.answer("pr-list", []any{
		aPullRequest(object{"number": 7, "isCrossRepository": true}),
		aPullRequest(object{"number": 8, "headRefName": branch + "-2"}),
		aPullRequest(object{"reviewDecision": "APPROVED", "isDraft": false}),
	})
	equal(t, must(f.FindOpenPullRequest(t.Context(), f.work, branch))(t), &PullRequestInfo{
		Number: 12,
		URL:    "https://github.com/acme/api/pull/12",
		Title:  "Add the thing",
		State:  proto.PullRequestStateOpen,
		Checks: proto.CheckStateNone,
		Review: proto.ReviewStateApproved,
		Body:   "What it does.",
	})
	equal(t, f.args("pr-list"), []string{
		"pr", "list", "--head=calin/add-the-thing-abc123", "--state=open", "--limit=20", "--json=" + pullRequestFields,
	})
	// No prompts, no update notice, and run in the repository.
	equal(t, f.read("env-pr-list"), "1|1|"+f.work+"\n")

	f.set("out-pr-list", "[]")
	equal(t, must(f.FindOpenPullRequest(t.Context(), f.work, branch))(t), nil)
}

func TestPullRequestIsCreatedWithItsBodyOnStdinAndThenLookedUp(t *testing.T) {
	t.Parallel()
	f := newFakeGitHub(t)
	const url = "https://github.com/acme/api/pull/12"
	f.set("out-pr-create", "Creating pull request...\n"+url+"\n")
	f.answer("pr-view", aPullRequest(nil))
	const body = "First line.\n\n- \"quoted\" and `code`\n"
	wanted := NewPullRequest{Base: "main", Head: "calin/x", Title: "--fix: the thing", Body: body, Draft: true}
	created := must(f.CreatePullRequest(t.Context(), f.work, wanted))(t)
	equal(t, created.Number, 12)
	equal(t, created.State, proto.PullRequestStateDraft)
	equal(t, f.args("pr-create"), []string{
		"pr", "create", "--base=main", "--head=calin/x", "--title=--fix: the thing", "--body-file=-", "--draft",
	})
	equal(t, f.read("stdin-pr-create"), body)
	equal(t, f.args("pr-view"), []string{"pr", "view", url, "--json=" + pullRequestFields})
	equal(t, f.log(), []string{"pr-create", "pr-view"})

	// Not a draft: no flag.
	f.forget("pr-create")
	wanted.Draft = false
	must(f.CreatePullRequest(t.Context(), f.work, wanted))(t)
	isTrue(t, !slices.Contains(f.args("pr-create"), "--draft"))

	// Anything but a URL is not a created pull request.
	f.set("out-pr-create", "done\n")
	err := fails[*CommandError](t, second(f.CreatePullRequest(t.Context(), f.work, wanted)))
	equal(t, *err, CommandError{"gh pr create", `expected the pull request's URL, got "done\n"`})
}

func TestDescriptionIsReplacedAndAPullRequestViewedByNumber(t *testing.T) {
	t.Parallel()
	f := newFakeGitHub(t)
	check(t, f.EditBody(t.Context(), f.work, 12, "new\nbody"))
	equal(t, f.args("pr-edit"), []string{"pr", "edit", "12", "--body-file=-"})
	equal(t, f.read("stdin-pr-edit"), "new\nbody")

	f.answer("pr-view", aPullRequest(object{"state": "MERGED", "isDraft": false, "body": nil}))
	viewed := must(f.View(t.Context(), f.work, 12))(t)
	equal(t, viewed.State, proto.PullRequestStateMerged)
	equal(t, viewed.Body, "")
	equal(t, f.args("pr-view"), []string{"pr", "view", "12", "--json=" + pullRequestFields})
}

func TestFailingGhIsAnErrorWithWhatItSaid(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	f := newFakeGitHub(t)
	f.failWith("pr-view", "GraphQL: Could not resolve to a PullRequest\n")
	equal(t, *fails[*CommandError](t, second(f.View(ctx, f.work, 99))),
		CommandError{f.bin + "/gh pr view", "GraphQL: Could not resolve to a PullRequest"})

	// Silent failures still say how they ended.
	f.set("code-pr-edit", "4")
	equal(t, fails[*CommandError](t, f.EditBody(ctx, f.work, 1, "b")).Stderr, "exit status: 4")
	f.set("code-pr-list", "1")
	fails[*CommandError](t, second(f.FindOpenPullRequest(ctx, f.work, "b")))
	f.failWith("pr-create", "pull request create failed: No commits between main and x")
	views := func() int {
		return len(slices.DeleteFunc(f.log(), func(key string) bool { return key != "pr-view" }))
	}
	before := views()
	err := second(f.CreatePullRequest(ctx, f.work, NewPullRequest{Base: "main", Head: "x", Title: "t", Body: "b"}))
	contains(t, fails[*CommandError](t, err).Error(), "No commits between")
	// Nothing was looked up after the failed creation.
	equal(t, views(), before)

	fails[*IOError](t, second(NewGitHub(f.sandbox.path("nope/gh")).View(ctx, f.work, 1)))
	fails[*NotFoundError](t, second(f.View(ctx, f.work+"/gone", 1)))
}

func TestOutputThatIsNotTheJSONAskedForIsAnError(t *testing.T) {
	t.Parallel()
	f := newFakeGitHub(t)
	outputs := []string{"", "not json", `{"number": 12`, "[]", "null", toJSON(t, aPullRequest(nil)) + "x"}
	for _, wrong := range []object{
		without(aPullRequest(nil), "state"),
		without(aPullRequest(nil), "isDraft"),
		aPullRequest(object{"title": nil}),
		aPullRequest(object{"state": "LOCKED"}),
		aPullRequest(object{"number": "12"}),
		aPullRequest(object{"number": -1}),
		aPullRequest(object{"isDraft": "no"}),
		aPullRequest(object{"statusCheckRollup": object{"state": "SUCCESS"}}),
		aPullRequest(object{"statusCheckRollup": []any{nil}}),
	} {
		outputs = append(outputs, toJSON(t, wrong))
	}
	for _, output := range outputs {
		f.set("out-pr-view", output)
		err := fails[*CommandError](t, second(f.View(t.Context(), f.work, 12)), output)
		isTrue(t, strings.HasPrefix(err.Error(), "`gh pr view` failed: its output is not what was asked for: "), err)
	}
	f.answer("pr-list", aPullRequest(nil))
	fails[*CommandError](t, second(f.FindOpenPullRequest(t.Context(), f.work, "b")))
}

func TestGhThatHangsIsKilledAtTheLimit(t *testing.T) {
	t.Parallel()
	f := newFakeGitHub(t)
	f.set("sleep-pr-view", "30")
	started := time.Now()
	err := second(f.WithTimeout(200*time.Millisecond).View(t.Context(), f.work, 12))
	equal(t, *fails[*CommandError](t, err), CommandError{f.bin + "/gh pr view", "no answer within 0 seconds"})
	isTrue(t, time.Since(started) < 10*time.Second)
}

func TestGhIsNotRunForACancelledCaller(t *testing.T) {
	t.Parallel()
	f := newFakeGitHub(t)
	fails[*IOError](t, second(f.View(cancelled(t), f.work, 12)))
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
		// A draft that was closed is closed.
		{"CLOSED", true, proto.PullRequestStateClosed},
	} {
		equal(t, infoOf(t, aPullRequest(object{"state": c.state, "isDraft": c.draft})).State, c.want, c)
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
		equal(t, infoOf(t, aPullRequest(object{"reviewDecision": decision})).Review, want, decision)
	}
	equal(t, infoOf(t, without(aPullRequest(nil), "reviewDecision")).Review, proto.ReviewStateNone)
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
		equal(t, infoOf(t, aPullRequest(object{"statusCheckRollup": rollup})).Checks, want, rollup)
	}
	passed := run("COMPLETED", "SUCCESS")

	// No checks at all: an empty list, null, and no field.
	expect(proto.CheckStateNone, []any{}...)
	equal(t, infoOf(t, aPullRequest(object{"statusCheckRollup": nil})).Checks, proto.CheckStateNone)
	equal(t, infoOf(t, without(aPullRequest(nil), "statusCheckRollup")).Checks, proto.CheckStateNone)

	// Everything over and nothing failed.
	for _, conclusion := range []string{"SUCCESS", "NEUTRAL", "SKIPPED"} {
		expect(proto.CheckStatePassing, run("COMPLETED", conclusion), passed)
	}
	expect(proto.CheckStatePassing, status("SUCCESS"))

	// Something is still to finish.
	for _, waiting := range []string{"QUEUED", "IN_PROGRESS", "PENDING", "WAITING", "REQUESTED"} {
		expect(proto.CheckStatePending, passed, run(waiting, ""))
		expect(proto.CheckStatePending, run(waiting, ""), passed)
	}
	for _, waiting := range []string{"PENDING", "EXPECTED"} {
		expect(proto.CheckStatePending, status(waiting), passed)
	}
	// A conclusion nobody knows is not a pass.
	expect(proto.CheckStatePending, run("COMPLETED", "SOMETHING_NEW"))
	expect(proto.CheckStatePending, object{"name": "bare"})

	// One failure decides, whatever else is running or passed.
	for _, conclusion := range []string{"FAILURE", "CANCELLED", "TIMED_OUT", "ACTION_REQUIRED", "STARTUP_FAILURE"} {
		failed := run("COMPLETED", conclusion)
		expect(proto.CheckStateFailing, passed, run("IN_PROGRESS", ""), failed, passed)
		expect(proto.CheckStateFailing, failed, run("QUEUED", ""))
	}
	for _, state := range []string{"FAILURE", "ERROR"} {
		expect(proto.CheckStateFailing, passed, status("PENDING"), status(state))
	}
}
