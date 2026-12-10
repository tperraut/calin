#!/usr/bin/env bash
# Install what Calin needs to build on this machine, then say what is still missing.
# Run it through `make setup`. Safe to run again: it skips what is already installed.
#
# Installs, for the current user only (no sudo):
#   - rustup, and the Rust version pinned in rust-toolchain.toml
#   - Vite+ (https://viteplus.dev), which brings its own Node and Bun
#   - the web app's dependencies (`make install`)
# Checks, and only reports: git, curl, a C compiler, a Chromium-family browser,
# and the optional CLIs Calin drives (gh, claude, codex).
set -euo pipefail

cd "$(dirname "$0")/.."

# Where Vite+ puts its commands: the Makefile adds the same two folders to PATH.
VP_LINUX_BIN="$HOME/.local/share/vite-plus/bin"
VP_PINNED_HOME="$HOME/.vite-plus"
export PATH="$HOME/.cargo/bin:$VP_LINUX_BIN:$VP_PINNED_HOME/bin:$PATH"

have() { command -v "$1" >/dev/null 2>&1; }
say() { printf '%s\n' "$*"; }

missing=()
for tool in git curl cc; do
  have "$tool" || missing+=("$tool")
done
if [ "${#missing[@]}" -gt 0 ]; then
  say "Missing: ${missing[*]}. Install them with your system's package manager, then run make setup again."
  say "  Fedora:  sudo dnf install git curl gcc"
  say "  Debian:  sudo apt install git curl build-essential"
  say "  macOS:   xcode-select --install"
  exit 1
fi

if have rustup; then
  say "ok       rustup"
else
  say "install  rustup"
  curl --proto '=https' --tlsv1.2 -fsSL https://sh.rustup.rs | sh -s -- -y --default-toolchain none
fi
# Install the version pinned in rust-toolchain.toml by name: this works with or without
# a default toolchain. The Makefile names the same version for every Rust command.
RUSTUP_TOOLCHAIN="$(sed -n 's/^channel = "\(.*\)"/\1/p' rust-toolchain.toml)"
export RUSTUP_TOOLCHAIN
rustup toolchain install "$RUSTUP_TOOLCHAIN" --profile minimal --component rustfmt --component clippy --no-self-update
say "ok       $(cargo --version)"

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
say "Next: make build, then target/release/calin serve"
