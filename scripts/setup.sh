#!/usr/bin/env bash
# Install what Calin needs to build on this machine, then say what is still missing.
# Run it through `make setup`. Safe to run again: it skips what is already installed.
#
# Installs, for the current user only (no sudo):
#   - the Go version server/go.mod names, downloaded by the Go already installed
#   - Vite+ (https://viteplus.dev), which brings its own Node and Bun
#   - the web app's dependencies (`make install`)
# Checks, and only reports: git, curl, a C compiler (SQLite is C), Go, a Chromium-family browser,
# and the optional CLIs Calin drives (gh, claude, codex).
set -euo pipefail

cd "$(dirname "$0")/.."

# Where Vite+ puts its commands: the Makefile adds the same folders to PATH.
VP_LINUX_BIN="$HOME/.local/share/vite-plus/bin"
VP_PINNED_HOME="$HOME/.vite-plus"
export PATH="$VP_LINUX_BIN:$VP_PINNED_HOME/bin:$PATH:/usr/local/go/bin"

have() { command -v "$1" >/dev/null 2>&1; }
say() { printf '%s\n' "$*"; }

missing=()
for tool in git curl cc go; do
  have "$tool" || missing+=("$tool")
done
if [ "${#missing[@]}" -gt 0 ]; then
  say "Missing: ${missing[*]}. Install them with your system's package manager, then run make setup again."
  say "  Fedora:  sudo dnf install git curl gcc golang"
  say "  Debian:  sudo apt install git curl build-essential, and Go from https://go.dev/dl"
  say "  macOS:   xcode-select --install, and Go from https://go.dev/dl"
  exit 1
fi

# Go downloads another version by itself since 1.21. The Makefile names the same one.
GO_INSTALLED="$(GOTOOLCHAIN=local go env GOVERSION)"
if [[ "$GO_INSTALLED" =~ go1\.([0-9]+) ]] && [ "${BASH_REMATCH[1]}" -lt 21 ]; then
  say "Go is too old ($GO_INSTALLED): Calin needs 1.21 or newer. Install it from https://go.dev/dl, then run make setup again."
  exit 1
fi
GOTOOLCHAIN="go$(sed -n 's/^go //p' server/go.mod)"
export GOTOOLCHAIN
GO_USED="$(go version)"
say "ok       $GO_USED"

if have vp; then
  say "ok       Vite+"
else
  say "install  Vite+"
  # Linux keeps the installer's default folder. Elsewhere the default differs, so
  # pin it to a folder the Makefile knows.
  if [ "$(uname -s)" = Linux ]; then
    curl -fsSL https://vite.plus | bash
  else
    curl -fsSL https://vite.plus | VP_HOME="$VP_PINNED_HOME" bash
  fi
  have vp || { say "Vite+ was installed but vp is not in $VP_LINUX_BIN or $VP_PINNED_HOME/bin."; exit 1; }
fi

say "install  web dependencies"
make --no-print-directory install

say ""
say "Optional tools:"
report() {
  if have "$1"; then say "  ok       $1"; else say "  missing  $1: $2"; fi
}
report gh "pull requests, issues and CI (https://cli.github.com), then: gh auth login"
report claude "the Claude Code runner"
report codex "the Codex runner"
browser=""
for candidate in chromium chromium-browser google-chrome google-chrome-stable brave-browser; do
  if have "$candidate"; then browser="$candidate"; break; fi
done
# macOS keeps browsers in app bundles, off PATH: the same ones e2e/harness.mjs looks for.
for app in "Chromium" "Google Chrome" "Brave Browser"; do
  [ -n "$browser" ] && break
  if [ -x "/Applications/$app.app/Contents/MacOS/$app" ]; then browser="$app"; fi
done
if [ -n "$browser" ]; then
  say "  ok       $browser (for make e2e)"
else
  say "  missing  a Chromium-family browser on PATH: only make e2e needs it"
fi

say ""
say "Next: make build, then target/go/calin serve"
