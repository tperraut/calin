#!/bin/sh
root=$(dirname "$0")
if [ "$1" = auth ]; then
  printf '\t%s\n' "$*" >> "$root/log"
  if [ -f "$root/signed-out" ]; then
    echo "You are not logged into any GitHub hosts." >&2
    exit 1
  fi
  exit 0
fi
remote=$(git config --get remote.origin.url) || { echo "no git remotes found" >&2; exit 1; }
repo=$(basename "$remote" .git)
printf '%s\t%s\n' "$repo" "$*" >> "$root/log"
while [ -f "$root/hold" ]; do sleep 0.05; done
if [ -f "$root/fail-$2-$repo" ]; then
  echo "HTTP 502: Bad Gateway" >&2
  exit 1
fi
prs="$root/prs/$repo"
mkdir -p "$prs"
esc() {
  sed -e 's/\\/\\\\/g' -e 's/"/\\"/g' "$1" | awk 'BEGIN { ORS = "" } NR > 1 { print "\\n" } { print }'
}
show() {
  printf '{"number":%s,"url":"%s","title":"%s","state":"%s","isDraft":%s,' \
    "$(cat "$1/number")" "$(cat "$1/url")" "$(esc "$1/title")" "$(cat "$1/state")" "$(cat "$1/draft")"
  printf '"statusCheckRollup":%s,"reviewDecision":"%s","body":"%s","headRefName":"%s","isCrossRepository":false,"updatedAt":"2026-11-20T08:30:00Z"}' \
    "$(cat "$1/checks")" "$(cat "$1/review")" "$(esc "$1/body")" "$(cat "$1/head")"
}
case "$1 $2" in
"pr list")
  head=
  for arg in "$@"; do case "$arg" in --head=*) head=${arg#--head=} ;; esac; done
  printf '['
  sep=
  for dir in "$prs"/*/; do
    [ -d "$dir" ] || continue
    [ "$(cat "$dir/head")" = "$head" ] || continue
    [ "$(cat "$dir/state")" = OPEN ] || continue
    printf '%s' "$sep"
    show "$dir"
    sep=,
  done
  printf ']\n'
  ;;
"pr create")
  number=$(($(ls "$prs" | wc -l) + 1))
  dir="$prs/$number"
  mkdir "$dir"
  draft=false
  for arg in "$@"; do
    case "$arg" in
      --base=*) printf '%s' "${arg#--base=}" > "$dir/base" ;;
      --head=*) printf '%s' "${arg#--head=}" > "$dir/head" ;;
      --title=*) printf '%s' "${arg#--title=}" > "$dir/title" ;;
      --draft) draft=true ;;
    esac
  done
  cat > "$dir/body"
  echo "$number" > "$dir/number"
  echo "https://github.invalid/acme/$repo/pull/$number" > "$dir/url"
  echo OPEN > "$dir/state"
  echo "$draft" > "$dir/draft"
  echo '[]' > "$dir/checks"
  : > "$dir/review"
  cat "$dir/url"
  ;;
"pr view")
  dir="$prs/${3##*/}"
  if [ ! -d "$dir" ]; then echo "GraphQL: Could not resolve to a PullRequest." >&2; exit 1; fi
  show "$dir"
  ;;
"pr edit")
  dir="$prs/$3"
  if [ ! -d "$dir" ]; then echo "GraphQL: Could not resolve to a PullRequest." >&2; exit 1; fi
  cat > "$dir/body"
  ;;
"api graphql")
  case "$*" in *MyPulls*) echo '{"data":{"viewer":{"pullRequests":{"nodes":[]}}}}'; exit 0 ;; esac
  if [ ! -f "$root/threads/$repo" ]; then echo "HTTP 502: Bad Gateway" >&2; exit 1; fi
  cat "$root/threads/$repo"
  ;;
"repo view")
  echo '{"mergeCommitAllowed":true,"rebaseMergeAllowed":false,"squashMergeAllowed":true}'
  ;;
"issue view")
  file="$root/issues/$repo/$3"
  if [ ! -f "$file" ]; then
    echo "GraphQL: Could not resolve to an issue or pull request with the number of $3." >&2
    exit 1
  fi
  cat "$file"
  ;;
*)
  echo "unexpected: $*" >&2
  exit 2
  ;;
esac
