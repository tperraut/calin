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
command="$1 $2" tag="${3:-}"
[ "${GH_DOWN:-}" != "$command" ] || { echo "gh: HTTP 502" >&2; exit 1; }
if [ "${GH_FLAKY:-}" = "$command" ] && [ ! -e "$CASE/flaked" ]; then
  touch "$CASE/flaked"
  echo "gh: HTTP 502" >&2
  exit 1
fi
case "$command" in
  "release list") ls "$CASE/releases" ;;
  "release create")
    shift 3
    [ ! -e "$CASE/releases/$tag" ] || exit 1
    mkdir "$CASE/releases/$tag"
    echo public >"$CASE/releases/$tag/state"
    while [ $# -gt 0 ]; do
      case "$1" in
        --draft) echo draft >"$CASE/releases/$tag/state" ;;
        --title) shift; echo "$1" >"$CASE/releases/$tag/title" ;;
        --notes-file) shift; cp "$1" "$CASE/releases/$tag/notes" ;;
        --target) shift ;;
        -*) echo "gh stand-in: unknown $1" >&2; exit 2 ;;
        *) cp "$1" "$CASE/releases/$tag/" ;;
      esac
      shift
    done
    ;;
  "release edit")
    [ "$(cat "$CASE/releases/$tag/state")" = draft ]
    "$REAL_GIT" -C "$CASE/origin" rev-parse -q --verify "refs/tags/$tag" >/dev/null
    echo public >"$CASE/releases/$tag/state"
    ;;
  "release delete")
    [ -e "$CASE/releases/$tag" ] || { echo "release not found" >&2; exit 1; }
    rm -r "$CASE/releases/$tag"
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
  [ "$PUSH_FAULT" != lost-answer ] || "$REAL_GIT" "$@"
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
  equal notes 'First release.' "$(cat releases/v0.1.0/notes)"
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
  equal state public "$(cat releases/v0.2.0/state)"
  equal title v0.2.0 "$(cat releases/v0.2.0/title)"
  equal linux linux "$(cat releases/v0.2.0/calin-linux-amd64)"
  equal mac mac "$(cat releases/v0.2.0/calin-darwin-arm64)"
  local notes changelog; notes="$(cat releases/v0.2.0/notes)"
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
  GH_DOWN='release list' publish_fails 0.1.1 'cannot list the releases'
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
  GH_DOWN='release edit' publish_fails 0.1.1 'undoing v0.1.1'
  nothing_changed

  ready_to_publish fail-edit-late
  THEN_COMMAND='release edit' THEN='exit 1' publish_fails 0.1.1 'undoing v0.1.1'
  nothing_changed
}

test_stopped_by_a_signal() {
  local signal
  for signal in INT TERM; do
    ready_to_publish "signal-$signal"
    THEN_COMMAND='release edit' THEN="kill -$signal \$PPID" publish_fails 0.1.1 'undoing v0.1.1'
    nothing_changed
  done
}

test_undo_tries_again() {
  ready_to_publish flaky-undo
  GH_DOWN='release edit' GH_FLAKY='release delete' publish_fails 0.1.1 'undoing v0.1.1'
  nothing_changed
}

test_undo_that_fails_says_what_is_left() {
  ready_to_publish stuck-undo
  THEN_COMMAND='release create' THEN='exit 1' GH_DOWN='release delete' publish_fails 0.1.1 'undoing v0.1.1'
  contains message "$(cat out)" 'gh release delete v0.1.1'
}

test_undo_keeps_later_work() {
  ready_to_publish later-work
  THEN_COMMAND='release edit' THEN="$(someone_pushes); exit 1" publish_fails 0.1.1 'undoing v0.1.1'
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
  mkdir releases/v0.1.1
  echo draft >releases/v0.1.1/state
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
