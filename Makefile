# Calin: one entry point for every routine command.
# The toolchains live in the home directory, so put them on PATH here
# instead of relying on the caller's shell profile.
SHELL := /bin/bash
export PATH := $(HOME)/.cargo/bin:$(HOME)/.local/share/vite-plus/bin:$(HOME)/.vite-plus/bin:$(PATH)

# Every Rust command uses the version pinned in rust-toolchain.toml, whatever folder
# rustc is started from and whether or not rustup has a default toolchain.
export RUSTUP_TOOLCHAIN := $(shell sed -n 's/^channel = "\(.*\)"/\1/p' rust-toolchain.toml)

# The old web app, still checked until it is removed; the binary no longer serves it.
WEB := apps/web
# The web app the binary serves (docs/design/redesign).
APP := apps/app
# The wire types and the API client, shared by both web apps.
CLIENT := packages/client
GEN := $(CLIENT)/src/gen

.PHONY: help setup check check-rust check-client check-web check-app gen gen-check fmt build dev-server dev-web dev-app install e2e

help: ## list targets
	@grep -E '^[a-z-]+:.*## ' $(MAKEFILE_LIST) | sed -E 's/:.*## /\t/' | column -t -s "$$(printf '\t')"

setup: ## install the toolchains (Rust, Vite+) and the web dependencies on a new machine
	@scripts/setup.sh

install: ## install web dependencies
	cd $(CLIENT) && vp install
	cd $(WEB) && vp install
	cd $(APP) && vp install

check: check-rust gen-check check-client check-web check-app ## the validation gate: run before every commit

check-rust: ## format, lint and test the Rust workspace
	cargo fmt --all --check
	cargo clippy --workspace --all-targets -- -D warnings
	cargo test --workspace -q

check-client: ## format, lint, type-check and test the shared wire types and API client
	cd $(CLIENT) && vp check && vp test run

check-web: ## format, lint, type-check, test and build the web app
	cd $(WEB) && vp check && vp test run && vp build

check-app: ## format, lint, type-check, test and build the new web app
	cd $(APP) && vp check && vp test run && vp build

gen: ## regenerate the TypeScript wire types from calin-proto
	rm -rf $(GEN)
	cargo test -q -p calin-proto export_bindings

gen-check: gen ## fail when the generated types differ from what is committed
	@if [ -n "$$(git status --porcelain -- $(GEN))" ]; then \
	  echo "error: $(GEN) is out of date; run 'make gen' and commit the result"; \
	  git status --short -- $(GEN); exit 1; fi

fmt: ## format everything
	cargo fmt --all
	cd $(CLIENT) && vp fmt
	cd $(WEB) && vp fmt
	cd $(APP) && vp fmt

build: ## release build: web app first, then the binary that embeds it
	cd $(APP) && vp build
	cargo build --release -p calin-cli

dev-server: ## run the server with the mock runner on 127.0.0.1:4680
	CALIN_DRY_RUN=1 cargo run -p calin-cli -- serve

dev-web: ## run the old web app's dev server, proxying /api to the server
	cd $(WEB) && vp dev

dev-app: ## run the web app's dev server on port 5174, proxying /api to the server
	cd $(APP) && vp dev

e2e: ## browser end-to-end checks against the built binary with the mock runner (needs a Chromium-family browser)
	cd $(APP) && vp build
	cargo build -q -p calin-cli
	cargo build -q -p calin-auth --features test-provider --example test-provider
	cd e2e && vp install && node run.mjs ../target/debug/calin \
	  && node signin.mjs ../target/debug/calin ../target/debug/examples/test-provider

