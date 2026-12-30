#!/usr/bin/env bash
# Tests scripts/release.sh against throwaway repositories, with a stand-in for gh. No network.
# Usage: scripts/release_test.sh [name of one test]
# shellcheck disable=SC2016 # commit text and code for later, single-quoted on purpose
set -euo pipefail

RELEASE="$(cd "$(dirname "$0")" && pwd)/release.sh"
REAL_GIT="$(command -v git)"
ROOT="$(mktemp -d)"
trap 'rm -rf "$ROOT"' EXIT

export REAL_GIT
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null
export GIT_AUTHOR_NAME=dev GIT_AUTHOR_EMAIL=dev@example.com
export GIT_COMMITTER_NAME=dev GIT_COMMITTER_EMAIL=dev@example.com
export GITHUB_SERVER_URL=https://github.example GITHUB_REPOSITORY=me/calin
export RELEASE_RETRY_SECONDS=0

fail() {
  printf '  %s\n' "$@" >&2
  exit 1
}

equal() {
  [ "$2" = "$3" ] || fail "$1" "want: $2" "got:  $3"
}

contains() {
  case "$2" in *"$3"*) ;; *) fail "$1" "want in it: $3" "got: $2" ;; esac
}

lacks() {
  case "$2" in *"$3"*) fail "$1" "must not hold: $3" "got: $2" ;; esac
}

write_stand_ins() {
  mkdir -p bin releases
  cat >bin/gh <<'EOF'
#!/usr/bin/env bash
set -euo pipefail
echo "$*" >>"$CASE/gh.log"
command="$1 $2"
[ "$1" != api ] || command="$1 $3"
if [ "${GH_DOWN:-}" = "$command" ]; then
  eval "${WHILE_DOWN:-}" || true
  echo "gh: HTTP 502" >&2
  exit 1
fi
if [ "${GH_FLAKY:-}" = "$command" ] && [ ! -e "$CASE/flaked" ]; then
  touch "$CASE/flaked"
  echo "gh: HTTP 502" >&2
  exit 1
fi
cd "$CASE/releases"
case "$command" in
  "api GET")
    for id in *; do
      [ -e "$id/tag" ] || continue
      draft=true
      [ "$(cat "$id/state")" = draft ] || draft=false
      printf '%s\t%s\t%s\t%s\n' "$id" "$draft" "$(cat "$id/tag")" "$(sed -n 1p "$id/notes")"
    done
    ;;
  "release create")
    id=$((100 + $(ls | wc -l)))
    mkdir "$id"
    echo "$3" >"$id/tag"
    echo public >"$id/state"
    shift 3
    while [ $# -gt 0 ]; do
      case "$1" in
        --draft) echo draft >"$id/state" ;;
        --title) shift; echo "$1" >"$id/title" ;;
        --notes-file) shift; cp "$1" "$id/notes" ;;
        --target) shift ;;
        -*) echo "gh stand-in: unknown $1" >&2; exit 2 ;;
        *) cp "$1" "$id/" ;;
      esac
      shift
    done
    ;;
  "api PATCH")
    id="${4##*/}"
    [ -e "$id" ] || { echo "gh: Not Found (HTTP 404)" >&2; exit 1; }
    for field in "$@"; do
      case "$field" in
        draft=false) echo public >"$id/state" ;;
        body=@*) cp "${field#body=@}" "$id/notes" ;;
      esac
    done
    ;;
  "api DELETE")
    id="${4##*/}"
    [ -e "$id" ] || { echo "gh: Not Found (HTTP 404)" >&2; exit 1; }
    rm -r "$id"
    ;;
  *) echo "gh stand-in: unknown $*" >&2; exit 2 ;;
esac
if [ "${THEN_COMMAND:-}" = "$command" ]; then eval "$THEN"; fi
EOF
  cat >bin/git <<'EOF'
#!/usr/bin/env bash
set -euo pipefail
if [ "$1" = push ] && [ -n "${PUSH_FAULT:-}" ] && [ ! -e "$CASE/pushed" ]; then
  touch "$CASE/pushed"
  [ "$PUSH_FAULT" = refused ] || "$REAL_GIT" "$@"
  [ "$PUSH_FAULT" != killed ] || kill -KILL "$PPID"
  echo "fatal: the remote end hung up unexpectedly" >&2
  exit 1
fi
exec "$REAL_GIT" "$@"
EOF
  chmod +x bin/gh bin/git
}

commit() {
  git -C "$CASE/work" commit -q --allow-empty -m "$1" ${2:+-m "$2"}
}

new_case() {
  CASE="$ROOT/$1"
  export CASE
  mkdir "$CASE"
  cd "$CASE"
  write_stand_ins
  export PATH="$CASE/bin:$PATH"
  git init -q --bare -b main origin
  git clone -q origin work 2>/dev/null
  git -C work checkout -q -B main
  echo '# Changelog' >work/CHANGELOG.md
  git -C work add CHANGELOG.md
  commit 'chore: start'
  mkdir assets
  echo linux >assets/calin-linux-amd64
  echo mac >assets/calin-darwin-arm64
}

tag() {
  git -C "$CASE/work" tag "$1"
}

send() {
  git -C "$CASE/work" push -q origin main --tags
}

release() {
  (cd "$CASE/work" && "$RELEASE" "$@")
}

publish() {
  release publish "$1" "$CASE/assets" >"$CASE/out" 2>&1
}

released() {
  cat "$CASE/releases/$(cd "$CASE/releases" && grep -lxF -- "$1" ./*/tag | sed 's#/tag##')/$2"
}

someone_drafts() {
  echo 'mkdir "$CASE/releases/900"; cd "$CASE/releases/900"; echo v0.1.1 >tag; echo draft >state; echo theirs >notes'
}

publish_fails() {
  ! publish "$1" || fail "must fail: $2" "$(cat "$CASE/out")"
  contains 'the reason' "$(cat "$CASE/out")" "$2"
}

origin_main() {
  git -C "$CASE/origin" rev-parse main
}

published_state() {
  git -C "$CASE/origin" show-ref
  (cd "$CASE/releases" && find . -type f -exec grep -H '' {} + | sort)
}

someone_pushes() {
  cat <<'EOF'
"$REAL_GIT" clone -q "$CASE/origin" "$CASE/colleague" &&
"$REAL_GIT" -C "$CASE/colleague" commit -q --allow-empty -m "fix: later work" &&
"$REAL_GIT" -C "$CASE/colleague" push -q origin main
EOF
}

next_version() {
  new_case "$1"
  tag "$2"
  commit 'docs: before'
  commit "$3" "${4:-}"
  commit 'chore: after'
  equal "after $2, '$3'" "version=$5" "$(release plan 2>/dev/null)"
}

test_version_table() {
  next_version a v1.2.3 'feat!: x' '' 2.0.0
  next_version b v1.2.3 'refactor(server)!: x' '' 2.0.0
  next_version c v1.2.3 'fix: x' 'BREAKING CHANGE: y' 2.0.0
  next_version d v0.2.3 'fix(app)!: x' '' 0.3.0
  next_version e v0.2.3 'chore: x' $'Why.\n\nBREAKING CHANGE: y' 0.3.0
  next_version f v1.2.3 'feat: x' '' 1.3.0
  next_version g v1.2.3 'feat(app): x' '' 1.3.0
  next_version h v1.2.3 'fix: x' '' 1.2.4
  next_version i v1.2.3 'perf(store): x' '' 1.2.4
  next_version j v0.9.9 'feat: x' '' 0.10.0
  next_version k v1.2.3 'refactor: x' '' ''
  next_version l v1.2.3 'feature: x' '' ''
  next_version m v1.2.3 'Merge the feat: x' 'No BREAKING CHANGE: here' ''
}

test_strongest_commit_wins() {
  new_case strongest
  tag v1.2.3
  commit 'feat: one'
  commit 'fix: two'
  equal 'feat then fix' version=1.3.0 "$(release plan 2>/dev/null)"
}

test_last_tag_is_the_highest_release_on_main() {
  new_case last-tag
  tag v0.9.0
  commit 'feat: a'
  tag v0.10.0
  tag v2.0.0-rc.1
  tag vnext
  git -C work checkout -q -b side
  commit 'feat: on a branch'
  tag v7.0.0
  git -C work checkout -q main
  commit 'fix: b'
  equal 'other tags' version=0.10.1 "$(release plan 2>/dev/null)"
}

test_nothing_new_since_the_tag() {
  new_case nothing
  tag v0.1.0
  equal 'no commit' version= "$(release plan 2>/dev/null)"
}

test_first_release() {
  new_case first
  commit 'feat: x'
  send
  equal plan version=0.1.0 "$(release plan 2>/dev/null)"
  publish 0.1.0 || fail "$(cat out)"
  equal notes 'First release.' "$(released v0.1.0 notes)"
  equal changelog $'# Changelog\n\n## v0.1.0 (DATE)\n\nFirst release.' \
    "$(git -C origin show main:CHANGELOG.md | sed -E 's/[0-9]{4}-[0-9]{2}-[0-9]{2}/DATE/')"
}

test_publish() {
  new_case publish
  printf '# Changelog\n\n## v0.1.0 (2026-01-01)\n\nFirst release.\n' >work/CHANGELOG.md
  git -C work commit -qam 'chore: notes'
  tag v0.1.0
  commit 'feat(app): add <b>, [x](y) and @someone'
  commit 'fix: mend $(touch hacked) `touch hacked` ${{ x }}'
  commit 'perf(store): speed'
  commit 'refactor!: drop'
  commit 'docs: quiet'
  send
  local before; before="$(origin_main)"
  publish 0.2.0 || fail "$(cat out)"
  equal 'tag is on main' "$(origin_main)" "$(git -C origin rev-parse refs/tags/v0.2.0)"
  equal 'one commit more' "$before" "$(git -C origin rev-parse main~1)"
  equal 'only the changelog' CHANGELOG.md "$(git -C origin diff --name-only main~1 main)"
  equal state public "$(released v0.2.0 state)"
  equal title v0.2.0 "$(released v0.2.0 title)"
  equal linux linux "$(released v0.2.0 calin-linux-amd64)"
  equal mac mac "$(released v0.2.0 calin-darwin-arm64)"
  local notes changelog; notes="$(released v0.2.0 notes)"
  changelog="$(git -C origin show main:CHANGELOG.md)"
  local drop; drop="$(git -C work log --format=%H --grep='refactor!: drop')"
  contains breaking "$notes" "### Breaking changes

- drop ([${drop:0:7}](https://github.example/me/calin/commit/$drop))

### Features

- **app:** add &lt;b>, \\[x\\](y) and @"
  lacks 'no mention' "$notes" '@someone'
  contains fixes "$notes" $'### Fixes\n\n- mend $(touch hacked) `touch hacked` ${{ x }} (['
  contains perf "$notes" $'### Performance\n\n- **store:** speed (['
  lacks quiet "$notes" quiet
  [ ! -e work/hacked ] || fail 'commit text was run'
  contains 'changelog holds the notes' "$changelog" "$notes"
  contains 'newest first' "$changelog" $'\n\n## v0.1.0 (2026-01-01)\n\nFirst release.'
  equal 'one release has nothing left' version= "$(cd work && git pull -q --tags origin main && "$RELEASE" plan 2>/dev/null)"
}

ready_to_publish() {
  new_case "$1"
  tag v0.1.0
  commit 'fix: x'
  send
  BEFORE="$(published_state)"
}

nothing_changed() {
  equal 'main, tags and releases' "$BEFORE" "$(published_state)"
}

test_main_moved_before() {
  ready_to_publish moved-before
  eval "$(someone_pushes)"
  BEFORE="$(published_state)"
  publish 0.1.1 || fail "$(cat out)"
  nothing_changed
  contains notice "$(cat out)" 'main moved'
}

test_main_moved_after_the_draft() {
  ready_to_publish moved-during
  THEN_COMMAND='release create' THEN="$(someone_pushes)" publish 0.1.1 || fail "$(cat out)"
  equal 'their commit is last' 'fix: later work' "$(git -C origin log -1 --format=%s main)"
  equal 'no tag' v0.1.0 "$(git -C origin tag)"
  equal 'no release' '' "$(ls releases)"
}

test_main_rewound_during_the_run() {
  ready_to_publish rewound
  THEN_COMMAND='release create' THEN='"$REAL_GIT" -C "$CASE/origin" update-ref refs/heads/main main~1' publish 0.1.1 || fail "$(cat out)"
  equal 'stays rewound' 'chore: start' "$(git -C origin log -1 --format=%s main)"
  equal 'no release' '' "$(ls releases)"
}

test_failure_of_each_step() {
  ready_to_publish fail-list
  GH_DOWN='api GET' publish_fails 0.1.1 'cannot list the releases'
  nothing_changed

  ready_to_publish fail-create
  GH_DOWN='release create' publish_fails 0.1.1 'undoing v0.1.1'
  nothing_changed

  ready_to_publish fail-create-late
  THEN_COMMAND='release create' THEN='exit 1' publish_fails 0.1.1 'undoing v0.1.1'
  nothing_changed

  ready_to_publish fail-push
  PUSH_FAULT=refused publish_fails 0.1.1 'undoing v0.1.1'
  nothing_changed

  ready_to_publish fail-push-late
  PUSH_FAULT=lost-answer publish_fails 0.1.1 'undoing v0.1.1'
  nothing_changed

  ready_to_publish fail-edit
  GH_DOWN='api PATCH' publish_fails 0.1.1 'undoing v0.1.1'
  nothing_changed
}

test_publication_whose_answer_was_lost() {
  ready_to_publish lost-publication
  THEN_COMMAND='api PATCH' THEN='[ -e "$CASE/lost" ] || { touch "$CASE/lost"; exit 1; }' publish 0.1.1 || fail "$(cat out)"
  equal 'published' public "$(released v0.1.1 state)"

  ready_to_publish lost-every-answer
  THEN_COMMAND='api PATCH' THEN='exit 1' publish 0.1.1 || fail "$(cat out)"
  equal 'published' public "$(released v0.1.1 state)"
  equal 'its tag stays' "$(origin_main)" "$(git -C origin rev-parse refs/tags/v0.1.1)"
}

test_draft_of_someone_else() {
  ready_to_publish their-draft
  THEN_COMMAND='release create' THEN="$(someone_drafts); rm -r \"\$CASE/releases/100\"; exit 1" publish_fails 0.1.1 'undoing v0.1.1'
  equal 'theirs stays' 900 "$(ls releases)"

  ready_to_publish both-drafts
  THEN_COMMAND='release create' THEN="$(someone_drafts)" GH_DOWN='api PATCH' publish_fails 0.1.1 'undoing v0.1.1'
  equal 'only ours goes' 900 "$(ls releases)"
  equal 'no tag' v0.1.0 "$(git -C origin tag)"
}

test_tag_of_another_run() {
  local theirs
  ready_to_publish their-tag
  GIT_COMMITTER_EMAIL='41898282+github-actions[bot]@users.noreply.github.com' commit 'chore(release): v0.1.1'
  theirs="$(git -C work rev-parse HEAD)"
  git -C work push -q origin "$theirs:refs/tags/v0.1.1"
  git -C work reset -q --hard HEAD^
  GH_DOWN='release create' publish_fails 0.1.1 'undoing v0.1.1'
  equal 'their tag stays' "$theirs" "$(git -C origin rev-parse refs/tags/v0.1.1)"
}

test_killed() {
  local moment
  for moment in draft push; do
    ready_to_publish "killed-after-$moment"
    if [ "$moment" = draft ]; then
      ! THEN_COMMAND='release create' THEN='kill -KILL "$PPID"' publish 0.1.1 || fail 'must be killed'
    else
      ! PUSH_FAULT=killed publish 0.1.1 || fail 'must be killed'
      equal 'the tag is there' "$(origin_main)" "$(git -C origin rev-parse refs/tags/v0.1.1)"
    fi
    equal 'the draft is there' draft "$(released v0.1.1 state)"
    git -C work checkout -q -B main "$(sed -n 's# refs/heads/main##p' <<<"$BEFORE")"
    if [ "$moment" = push ]; then
      ! GH_DOWN='api DELETE' release recover >out 2>&1 || fail 'must say it failed'
      equal 'the draft is kept until the end' draft "$(released v0.1.1 state)"
    fi
    release recover >out 2>&1 || fail "$(cat out)"
    nothing_changed
    release recover >out 2>&1 || fail 'a second recover must pass' "$(cat out)"
    nothing_changed
    publish 0.1.1 || fail "$(cat out)"
    equal state public "$(released v0.1.1 state)"
    lacks 'no mark' "$(released v0.1.1 notes)" '<!--'
  done
}

test_publish_recovers_first() {
  ready_to_publish leftover
  ! PUSH_FAULT=killed publish 0.1.1 || fail 'must be killed'
  git -C work fetch -q --tags origin
  git -C work checkout -q -B main "$(sed -n 's# refs/heads/main##p' <<<"$BEFORE")"
  publish 0.1.1 || fail "$(cat out)"
  equal state public "$(released v0.1.1 state)"
  equal 'one release' 100 "$(ls releases)"
  equal 'one changelog commit' "$(sed -n 's# refs/heads/main##p' <<<"$BEFORE")" "$(git -C origin rev-parse main~1)"
}

test_recover_leaves_the_rest_alone() {
  ready_to_publish recover-others
  publish 0.1.1 || fail "$(cat out)"
  (eval "$(someone_drafts)")
  BEFORE="$(published_state)"
  release recover >out 2>&1 || fail "$(cat out)"
  nothing_changed

  ready_to_publish recover-their-tag
  ! THEN_COMMAND='release create' THEN='kill -KILL "$PPID"' publish 0.1.1 || fail 'must be killed'
  git -C origin update-ref refs/tags/v0.1.1 main
  release recover >out 2>&1 || fail "$(cat out)"
  equal 'the draft is gone' '' "$(ls releases)"
  equal 'the tag of a person stays' "$(origin_main)" "$(git -C origin rev-parse refs/tags/v0.1.1)"

  ready_to_publish recover-later-work
  ! PUSH_FAULT=killed publish 0.1.1 || fail 'must be killed'
  eval "$(someone_pushes)"
  release recover >out 2>&1 || fail "$(cat out)"
  equal 'their commit is last' 'fix: later work' "$(git -C origin log -1 --format=%s main)"
  equal 'no tag' v0.1.0 "$(git -C origin tag)"
  equal 'no draft' '' "$(ls releases)"
}

test_stopped_by_a_signal() {
  local signal
  for signal in INT TERM; do
    ready_to_publish "signal-$signal"
    THEN_COMMAND='release create' THEN="kill -$signal \$PPID" publish_fails 0.1.1 'undoing v0.1.1'
    nothing_changed

    ready_to_publish "signal-$signal-late"
    GH_DOWN='api PATCH' WHILE_DOWN="kill -$signal \$PPID" publish_fails 0.1.1 'undoing v0.1.1'
    nothing_changed

    ready_to_publish "signal-$signal-public"
    THEN_COMMAND='api PATCH' THEN="kill -$signal \$PPID" publish_fails 0.1.1 'undoing v0.1.1'
    equal 'a public release stays' public "$(released v0.1.1 state)"
    equal 'with its tag' "$(origin_main)" "$(git -C origin rev-parse refs/tags/v0.1.1)"
  done
}

test_undo_tries_again() {
  ready_to_publish flaky-undo
  GH_DOWN='api PATCH' GH_FLAKY='api DELETE' publish_fails 0.1.1 'undoing v0.1.1'
  nothing_changed
}

test_undo_that_fails_says_what_is_left() {
  ready_to_publish stuck-undo
  THEN_COMMAND='release create' THEN='exit 1' GH_DOWN='api DELETE' publish_fails 0.1.1 'undoing v0.1.1'
  contains message "$(cat out)" 'release.sh recover'
}

test_undo_keeps_later_work() {
  ready_to_publish later-work
  GH_DOWN='api PATCH' WHILE_DOWN="$(someone_pushes)" publish_fails 0.1.1 'undoing v0.1.1'
  equal 'their commit is last' 'fix: later work' "$(git -C origin log -1 --format=%s main)"
  equal 'no tag' v0.1.0 "$(git -C origin tag)"
  equal 'no release' '' "$(ls releases)"

  git -C work fetch -q origin
  git -C work checkout -q origin/main
  commit 'feat: more'
  git -C work push -q origin HEAD:main
  publish 0.2.0 || fail "$(cat out)"
  equal 'the section that was never released is gone' 'v0.2.0' \
    "$(git -C origin show main:CHANGELOG.md | sed -n 's/^## \([^ ]*\) .*/\1/p')"
}

test_refuses_what_is_not_its_own() {
  ready_to_publish taken
  (eval "$(someone_drafts)")
  BEFORE="$(published_state)"
  publish_fails 0.1.1 'a release v0.1.1 exists already'
  nothing_changed

  ready_to_publish taken-tag
  git -C origin update-ref refs/tags/v0.1.1 main~1
  BEFORE="$(published_state)"
  publish_fails 0.1.1 'undoing v0.1.1'
  nothing_changed

  ready_to_publish other-version
  publish_fails 0.1.2 'the next version is 0.1.1'
  nothing_changed

  ready_to_publish no-binary
  rm assets/calin-darwin-arm64
  publish_fails 0.1.1 'calin-darwin-arm64 is missing'
  nothing_changed
}

test_trial() {
  new_case trial
  echo x >work/other
  git -C work add other
  commit 'chore: other'
  equal 'another file' version= "$(release trial HEAD~1 2>/dev/null)"
  echo x >work/Makefile
  git -C work add Makefile
  commit 'chore: build'
  equal 'the Makefile' version=0.0.0 "$(release trial HEAD~1 2>/dev/null)"
  ! release trial no-such-commit >/dev/null 2>&1 || fail 'must fail on an unknown commit'
}

run_one() {
  if (set -e; "$1") >"$ROOT/$1.log" 2>&1; then
    echo "ok    $1"
  else
    echo "FAIL  $1"
    cat "$ROOT/$1.log"
    return 1
  fi
}

names="${1:-$(declare -F | sed -n 's/^declare -f \(test_.*\)/\1/p')}"
# Without job control, bash starts background jobs with SIGINT ignored.
set -m
pids=()
for name in $names; do
  run_one "$name" &
  pids+=("$!")
done
failed=0
for pid in "${pids[@]}"; do
  wait "$pid" || failed=$((failed + 1))
done
echo "release.sh: ${#pids[@]} tests, $failed failed"
[ "$failed" = 0 ]
