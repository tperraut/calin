#!/usr/bin/env bash
# Makes the releases of Calin: docs/specs/2026-12-30-releases-and-updates.md, sections 2 and 3.
# macOS runs it too, with bash 3.2.
#
#   release.sh plan                      print version=X.Y.Z, empty when there is nothing to release
#   release.sh trial BASE                print version=0.0.0 when HEAD changes how a release is made
#   release.sh check BINARY VERSION      start a release binary and check what it serves
#   release.sh publish VERSION FOLDER    publish the binaries in FOLDER, or leave everything as it was
#   release.sh recover                   undo what a publication that was killed left behind
set -euo pipefail

ASSETS="calin-linux-amd64 calin-darwin-arm64"
RELEASE_FILES=".github/workflows/ci.yml scripts/release.sh Makefile"
REPOSITORY_URL="${GITHUB_SERVER_URL:-https://github.com}/${GITHUB_REPOSITORY:-tperraut/calin}"
RETRY_SECONDS="${RELEASE_RETRY_SECONDS:-3}"
MAIN=refs/heads/main
BOT_NAME='github-actions[bot]'
BOT_EMAIL='41898282+github-actions[bot]@users.noreply.github.com'
# The first line of a draft's notes until it is published.
UNFINISHED='<!-- calin-release: unfinished, run '
RUN="${GITHUB_RUN_ID:-local-$$}.${GITHUB_RUN_ATTEMPT:-1}"
ZERO_WIDTH_SPACE=$'\xe2\x80\x8b'

say() { printf '%s\n' "$*" >&2; }

die() {
  say "error: $*"
  exit 1
}

last_version() {
  git tag --merged HEAD --list 'v*' --sort=-v:refname |
    sed -nE 's/^v((0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*))$/\1/p' | sed -n 1p
}

# Commit text is untrusted: no HTML, links or mentions of people in the notes.
as_markdown() {
  printf '%s' "$1" | tr -d '\000-\037\177' |
    sed -e 's/\\/\\\\/g' -e 's/&/\&amp;/g' -e 's/</\&lt;/g' -e 's/\[/\\[/g' -e 's/\]/\\]/g' \
      -e "s/@/@$ZERO_WIDTH_SPACE/g"
}

entry() {
  local hash="$1" scope="$2" text="$3"
  printf -- '- '
  [ -z "$scope" ] || printf '**%s:** ' "$(as_markdown "$scope")"
  printf '%s ([%s](%s/commit/%s))\n' "$(as_markdown "$text")" "${hash:0:7}" "$REPOSITORY_URL" "$hash"
}

section() {
  [ -z "$2" ] || printf '### %s\n\n%s\n\n' "$1" "$2"
}

# Sets LAST, NEXT (empty: nothing to release) and NOTES.
read_history() {
  LAST="$(last_version)"
  if [ -z "$LAST" ]; then
    NEXT=0.1.0 NOTES='First release.'
    return
  fi

  local subject_form='^([a-z]+)(\(([^()]+)\))?(!)?: (.+)$'
  local breaking_form=$'(^|\n)BREAKING[ -]CHANGE: '
  local breaking='' features='' fixes='' performance=''
  local record hash rest subject body type scope mark text line
  while IFS= read -r -d '' record; do
    hash="${record%%$'\n'*}" rest="${record#*$'\n'}"
    subject="${rest%%$'\n'*}" body="${rest#*$'\n'}"
    type='' scope='' mark='' text="$subject"
    if [[ "$subject" =~ $subject_form ]]; then
      type="${BASH_REMATCH[1]}" scope="${BASH_REMATCH[3]}" mark="${BASH_REMATCH[4]}" text="${BASH_REMATCH[5]}"
    fi
    if [[ "$body" =~ $breaking_form ]]; then mark='!'; fi
    case "$mark$type" in
      !* | feat | fix | perf) line="$(entry "$hash" "$scope" "$text")"$'\n' ;;
      *) continue ;;
    esac
    case "$mark$type" in
      !*) breaking+="$line" ;;
      feat) features+="$line" ;;
      fix) fixes+="$line" ;;
      perf) performance+="$line" ;;
    esac
  done < <(git log -z --format='%H%n%s%n%b' "v$LAST..HEAD")

  local major minor patch
  IFS=. read -r major minor patch <<<"$LAST"
  if [ -n "$breaking" ] && [ "$major" -gt 0 ]; then
    NEXT="$((major + 1)).0.0"
  elif [ -n "$breaking$features" ]; then
    NEXT="$major.$((minor + 1)).0"
  elif [ -n "$fixes$performance" ]; then
    NEXT="$major.$minor.$((patch + 1))"
  else
    NEXT=''
  fi
  NOTES="$(
    section 'Breaking changes' "${breaking%$'\n'}"
    section Features "${features%$'\n'}"
    section Fixes "${fixes%$'\n'}"
    section Performance "${performance%$'\n'}"
  )"
}

plan() {
  read_history
  if [ -n "$NEXT" ]; then
    say "v$NEXT, after ${LAST:-no release}:"
    say "$NOTES"
  else
    say "nothing to release since v$LAST"
  fi
  echo "version=$NEXT"
}

trial() {
  local base="$1" changed
  # shellcheck disable=SC2086
  changed="$(git diff --name-only "$base" HEAD -- $RELEASE_FILES)"
  say "changed among what makes a release: ${changed:-nothing}"
  echo "version=${changed:+0.0.0}"
}

# A section newer than the last release was left by a publication that failed.
changelog_with_notes() {
  printf '# Changelog\n\n## v%s (%s)\n\n%s\n' "$NEXT" "$(date -u +%F)" "$NOTES"
  awk -v last="$LAST" '
    function newer(a, b,  x, y, i) {
      split(a, x, "."); split(b, y, ".")
      for (i = 1; i <= 3; i++) if (x[i] + 0 != y[i] + 0) return x[i] + 0 > y[i] + 0
      return 0
    }
    /^## v/ { kept = !newer(substr($2, 2), last); if (kept) print "" ; blank = 0 }
    kept && /^$/ { blank = 1; next }
    kept { if (blank) print ""; blank = 0; print }
  ' CHANGELOG.md
}

remote_ref() {
  git ls-remote origin "$1" | awk -v ref="$1" '$2 == ref { print $1 }'
}

# One line per release: id, whether it is a draft, tag, first line of its notes. Drafts can share a tag.
releases() {
  gh api --method GET --paginate 'repos/{owner}/{repo}/releases?per_page=100' \
    --jq '.[] | [.id, .draft, .tag_name, (.body // "" | split("\n")[0] // "" | rtrimstr("\r"))] | @tsv'
}

# Prints the ids of the drafts whose notes start with $1.
drafts_marked() {
  local list
  list="$(releases)" || return 1
  awk -F '\t' -v mark="$1" '$2 == "true" && index($4, mark) == 1 { print $1 }' <<<"$list"
}

is_public() {
  awk -F '\t' -v tag="$1" '$2 == "false" && $3 == tag { found = 1 } END { exit !found }' <<<"$2"
}

retried() {
  local attempt
  for attempt in 1 2 3; do
    if "$@"; then return 0; fi
    [ "$attempt" = 3 ] || sleep "$RETRY_SECONDS"
  done
  return 1
}

# Moves a ref of origin from the commit $2 to $3, or deletes it when $3 is empty. Leaves it when it
# is no longer at $2.
restore_ref() {
  local ref="$1" from="$2" to="$3" now
  now="$(remote_ref "$ref")" || return 1
  [ "$now" = "$from" ] || return 0
  git push --quiet --force-with-lease="$ref:$from" origin "$to:$ref"
}

is_release_commit() {
  [ "$(git show -s --format='%ce %s' "$1")" = "$BOT_EMAIL chore(release): $2" ]
}

# Undoes the unfinished release $2 (its draft's id, or empty) of the tag $1, whose changelog commit is
# $3. The draft goes last: it is what tells a later recover that there is something to undo.
roll_back() {
  local tag="$1" draft="$2" ours="$3" list commit parent
  list="$(releases)" || return 1
  if ! is_public "$tag" "$list"; then
    commit="$(remote_ref "refs/tags/$tag")" || return 1
    if [ -n "$commit" ] && [ "$commit" = "$ours" ]; then
      git fetch --quiet --no-tags origin "refs/tags/$tag" || return 1
      if is_release_commit "$commit" "$tag"; then
        parent="$(git rev-parse --verify --quiet "$commit^")" || return 1
        restore_ref "$MAIN" "$commit" "$parent" || return 1
        restore_ref "refs/tags/$tag" "$commit" '' || return 1
        git tag --delete "$tag" >/dev/null 2>&1 || true
      fi
    fi
  fi
  if [ -n "$draft" ] && grep -q "^$draft"$'\t''true'$'\t' <<<"$list"; then
    gh api --method DELETE "repos/{owner}/{repo}/releases/$draft" || return 1
  fi
}

recover() {
  local list id draft tag mark commit
  list="$(retried releases)" || die "cannot list the releases"
  while IFS=$'\t' read -r id draft tag mark; do
    case "$draft $mark" in "true $UNFINISHED"*) ;; *) continue ;; esac
    say "undoing $tag, left by a publication that did not end"
    commit="$(sed -nE 's/.*, commit ([0-9a-f]+) -->.*/\1/p' <<<"$mark")"
    retried roll_back "$tag" "$id" "$commit" || die "$tag is not undone. Run: scripts/release.sh recover"
  done <<<"$list"
  say "no unfinished release is left"
}

undo() {
  local code=$? drafts
  trap - EXIT
  trap '' INT TERM
  set +e
  say "undoing $TAG"
  if ! drafts="$(retried drafts_marked "$MARK")" || ! retried roll_back "$TAG" "$drafts" "$COMMIT"; then
    say "error: $TAG is not undone. Run: scripts/release.sh recover"
    exit 1
  fi
  say "undone, unless $TAG is public already or main has later work"
  exit "$code"
}

commit_changelog() {
  local text
  text="$(changelog_with_notes)"
  printf '%s\n' "$text" >CHANGELOG.md
  git add CHANGELOG.md
  GIT_COMMITTER_NAME="$BOT_NAME" GIT_COMMITTER_EMAIL="$BOT_EMAIL" \
    GIT_AUTHOR_NAME="$BOT_NAME" GIT_AUTHOR_EMAIL="$BOT_EMAIL" git commit --quiet -m "chore(release): $TAG"
}

main_moved() {
  local now
  now="$(remote_ref "$MAIN")" || return 1
  [ "$now" != "$BASE" ] && [ "$now" != "$COMMIT" ]
}

draft_id() {
  DRAFT="$(drafts_marked "$MARK")" && [ -n "$DRAFT" ]
}

make_public() {
  local list
  gh api --method PATCH "repos/{owner}/{repo}/releases/$DRAFT" --silent \
    -F draft=false -f make_latest=true -F "body=@$NOTES_FILE" && return 0
  # The answer may be lost after the change was made.
  list="$(releases)" && grep -q "^$DRAFT"$'\t''false'$'\t' <<<"$list"
}

publish() {
  local version="$1" folder="$2" asset list
  local files=()
  for asset in $ASSETS; do
    [ -s "$folder/$asset" ] || die "$folder/$asset is missing"
    files+=("$folder/$asset")
  done

  recover
  TAG="v$version" BASE="$(git rev-parse HEAD)" COMMIT=''
  if main_moved; then
    say "main moved since this run started: nothing published, the run of the newer push releases it"
    return
  fi
  read_history
  [ "$version" = "$NEXT" ] || die "the binaries are $version, but the next version is ${NEXT:-none}"
  list="$(releases)" || die "cannot list the releases"
  if grep -qxF "$TAG" <<<"$(cut -f 3 <<<"$list")"; then
    die "a release $TAG exists already, and this run did not make it: delete it, then run again"
  fi

  commit_changelog
  COMMIT="$(git rev-parse HEAD)"
  MARK="$UNFINISHED$RUN, commit $COMMIT -->"
  NOTES_FILE="$(mktemp)"
  DRAFT_NOTES_FILE="$(mktemp)"
  printf '%s\n' "$NOTES" >"$NOTES_FILE"
  printf '%s\n\n%s\n' "$MARK" "$NOTES" >"$DRAFT_NOTES_FILE"

  trap undo EXIT
  trap 'exit 130' INT
  trap 'exit 143' TERM
  gh release create "$TAG" --draft --title "$TAG" --notes-file "$DRAFT_NOTES_FILE" --target "$BASE" "${files[@]}"
  retried draft_id || die "cannot find the draft that was just made"
  if ! git push --quiet --atomic --force-with-lease="$MAIN:$BASE" --force-with-lease="refs/tags/$TAG:" \
    origin "$COMMIT:$MAIN" "$COMMIT:refs/tags/$TAG"; then
    if main_moved; then
      say "main moved while publishing: the run of the newer push releases it"
      exit 0
    fi
    die "the push of the changelog and the tag failed"
  fi
  retried make_public || die "$TAG could not be made public"
  trap - EXIT INT TERM
  say "published $REPOSITORY_URL/releases/tag/$TAG"
}

stop_server() {
  kill "$SERVER_PID" 2>/dev/null || true
  wait "$SERVER_PID" 2>/dev/null || true
  rm -rf "$SCRATCH"
}

check() {
  local binary="$1" version="$2" url='' page script answer attempt
  answer="$("$binary" --version)"
  [ "$answer" = "calin $version" ] || die "$binary says '$answer', not 'calin $version'"
  if [ "$(uname -s)" = Linux ]; then
    answer="$(LC_ALL=C readelf --program-headers --wide "$binary")"
    case "$answer" in *INTERP*) die "$binary is not static" ;; esac
  else
    answer="$(otool -l "$binary" | awk '$1 == "minos" { print $2 }')"
    [ "$answer" = "$MACOSX_DEPLOYMENT_TARGET" ] || die "$binary needs macOS $answer, not $MACOSX_DEPLOYMENT_TARGET"
  fi

  SCRATCH="$(mktemp -d)"
  CALIN_DRY_RUN=1 "$binary" serve --bind 127.0.0.1:0 --home "$SCRATCH/home" >"$SCRATCH/log" 2>&1 &
  SERVER_PID=$!
  trap stop_server EXIT
  for attempt in $(seq 100); do
    url="$(sed -n 's/^Calin is serving on //p' "$SCRATCH/log")"
    [ -z "$url" ] || break
    kill -0 "$SERVER_PID" 2>/dev/null || break
    sleep 0.1
  done
  [ -n "$url" ] || die "$binary did not start: $(cat "$SCRATCH/log")"

  answer="$(curl -fsS --max-time 10 "$url/api/v1/health")"
  case "$answer" in *"\"version\":\"$version\""*) ;; *) die "$binary answers $answer" ;; esac
  page="$(curl -fsS --max-time 10 "$url/")"
  script="$(sed -nE 's/.*src="(\/assets\/[^"]+\.js)".*/\1/p' <<<"$page" | sed -n 1p)"
  [ -n "$script" ] || die "$binary does not embed the web app"
  answer="$(curl -fsS --max-time 10 -o /dev/null -w '%{content_type}' "$url$script")"
  case "$answer" in text/javascript*) ;; *) die "$binary does not embed $script" ;; esac
  say "ok: $binary is $version, starts and serves the web app"
}

usage() {
  sed -n 's/^#   //p' "$0" >&2
  exit 2
}

case "${1:-} $#" in
  'plan 1') plan ;;
  'trial 2') trial "$2" ;;
  'check 3') check "$2" "$3" ;;
  'recover 1') recover ;;
  'publish 3') publish "$2" "$3" ;;
  *) usage ;;
esac
