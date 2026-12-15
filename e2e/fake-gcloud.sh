#!/bin/sh
# Stands in for `gcloud` in the browser checks (CALIN_GCLOUD_BIN). It is signed in while the file
# named by CALIN_E2E_GCLOUD_STATE exists.
state=$CALIN_E2E_GCLOUD_STATE
case "$1 $2" in
  "--version "*)
    echo "Google Cloud SDK 0.0.0"
    exit 0 ;;
  "auth list")
    [ -f "$state" ] && echo dev@example.com
    exit 0 ;;
  "auth print-access-token")
    [ -f "$state" ] || exit 1
    echo e2e-token
    exit 0 ;;
  "auth login")
    printf 'Your browser has been opened to visit:\n\n    https://accounts.google.com/o/oauth2/auth?fake=1\n\n' >&2
    if [ "$3" = "--no-launch-browser" ]; then read -r _code; else sleep 1; fi
    : > "$state"
    exit 0 ;;
esac
exit 2
