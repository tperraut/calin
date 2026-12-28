# Calin: one entry point for every routine command.
# The toolchains live in the home directory, so put them on PATH here
# instead of relying on the caller's shell profile.
SHELL := /bin/bash
export PATH := $(HOME)/.cargo/bin:$(HOME)/.local/share/vite-plus/bin:$(HOME)/.vite-plus/bin:$(PATH)

# Every Rust command uses the version pinned in rust-toolchain.toml, whatever folder
# rustc is started from and whether or not rustup has a default toolchain.
export RUSTUP_TOOLCHAIN := $(shell sed -n 's/^channel = "\(.*\)"/\1/p' rust-toolchain.toml)

# The Go server (docs/specs/2026-12-28-go-server.md).
SERVER := server
GO_BINARY := target/go/calin
PROTO := $(SERVER)/internal/proto
export GOTOOLCHAIN := go$(shell sed -n "s/^go //p" $(SERVER)/go.mod)

# The web app the binary serves (docs/design/redesign).
APP := apps/app
# The wire types and the API client the web app imports.
CLIENT := packages/client
GEN := $(CLIENT)/src/gen
# The built web app, and what `vp build` reads to make it. `vp build` rewrites every file
# of dist, and cargo rebuilds the server when one is newer (crates/calin-server/build.rs),
# so the web build runs only when one of its inputs is newer than the last build.
APP_DIST := $(APP)/dist/index.html
APP_INPUTS := $(shell find $(APP)/src $(APP)/public $(CLIENT)/src -type f ! -name '*.test.*') \
  $(wildcard $(APP)/index.html $(APP)/vite.config.ts $(APP)/package.json $(APP)/bun.lock $(APP)/tsconfig*.json)

.PHONY: help setup check ci check-rust check-client check-app build-app gen gen-check fmt build dev-server dev-app install e2e readme-shots go-check go-fmt go-build go-gen go-samples

help: ## list targets
	@grep -E '^[a-z-]+:.*## ' $(MAKEFILE_LIST) | sed -E 's/:.*## /\t/' | column -t -s "$$(printf '\t')"

setup: ## install the toolchains (Rust, Vite+) and the web dependencies on a new machine
	@scripts/setup.sh

install: ## install web dependencies
	cd $(CLIENT) && vp install
	cd $(APP) && vp install

check: ci build-app ## the validation gate: run before every commit

ci: check-rust gen-check check-client check-app ## the gate without the web build: what CI runs

check-rust: ## format, lint and test the Rust workspace
	cargo fmt --all --check
	cargo clippy --workspace --all-targets -- -D warnings
	cargo test --workspace -q

check-client: ## format, lint, type-check and test the shared wire types and API client
	cd $(CLIENT) && vp check && vp test run

check-app: ## format, lint, type-check and test the web app
	cd $(APP) && vp check && vp test run

build-app: $(APP_DIST) ## build the web app when its sources changed (a check that it compiles, part of make check)

$(APP_DIST): $(APP_INPUTS)
	cd $(APP) && vp build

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
	cd $(APP) && vp fmt

build: $(APP_DIST) ## release build: web app first, then the binary that embeds it
	cargo build --release -p calin-cli

dev-server: ## run the server with the mock runner on 127.0.0.1:4680
	CALIN_DRY_RUN=1 cargo run -p calin-cli -- serve

dev-app: ## run the web app's dev server on port 5174, proxying /api to the server
	cd $(APP) && vp dev

e2e: $(APP_DIST) ## browser end-to-end checks against the built binary with the mock runner (needs a Chromium-family browser)
	cargo build -q -p calin-cli
	cargo build -q -p calin-auth --features test-provider --example test-provider
	cd e2e && vp install && node run.mjs ../target/debug/calin \
	  && node signin.mjs ../target/debug/calin ../target/debug/examples/test-provider \
	  && node private.mjs ../target/debug/calin

BINARY_A ?= target/release/calin
BINARY_B ?= target/release/calin
BINARY ?= target/release/calin

.PHONY: parity load
parity: $(if $(filter target/release/calin,$(BINARY_A) $(BINARY_B)),build) ## compare two servers (BINARY_A and BINARY_B)
	@cd e2e && vp install
	@cargo build -q -p calin-auth --features test-provider --example test-provider
	@PARITY_REFERENCE="$(BINARY_A)" node --test e2e/parity/parity.test.mjs
	@node e2e/parity/parity.mjs "$(BINARY_A)" "$(BINARY_B)"

load: ## measure a server with ten mock agents (BINARY)
	@if [[ "$(BINARY)" == target/release/calin ]]; then $(MAKE) build >&2; fi
	@cd e2e && vp install >&2
	@node e2e/parity/load.mjs "$(BINARY)"

README_SHOTS := target/e2e/shots/readme
readme-shots: $(APP_DIST) ## retake the README pictures in docs/screenshots from the built binary in dry run (needs a browser and ImageMagick)
	cargo build -q -p calin-cli
	cd e2e && vp install && node readme-shots.mjs ../target/debug/calin ../$(README_SHOTS)
	@mkdir -p docs/screenshots
	@for name in flow changes editor terminal; do \
	  magick $(README_SHOTS)/desk-$$name.png -resize 1600x -colors 256 -dither None -strip docs/screenshots/$$name.png || exit 1; done
	magick $(README_SHOTS)/phone-task.png -strip docs/screenshots/phone.png

go-check: ## format, lint and test the Go server, and compare its TypeScript types with the committed ones
	@files=$$(cd $(SERVER) && "$$(go env GOROOT)/bin/gofmt" -l .); \
	  if [ -n "$$files" ]; then echo "error: not formatted, run 'make go-fmt':"; echo "$$files"; exit 1; fi
	cd $(SERVER) && go vet ./...
	cd $(SERVER) && go tool staticcheck ./...
	cd $(SERVER) && go tool exhaustive ./...
	cd $(SERVER) && go tool go-check-sumtype -default-signifies-exhaustive=false ./...
	cd $(SERVER) && go test -race -count=1 ./...
	@types=$$(mktemp -d) && trap 'rm -rf "$$types"' EXIT && \
	  (cd $(PROTO) && go run ./gen -ts "$$types") && diff -r "$$types" $(GEN) && \
	  echo "the Go types give the $$(find "$$types" -type f | wc -l) files of $(GEN)"

go-fmt: ## format the Go server
	cd $(SERVER) && "$$(go env GOROOT)/bin/gofmt" -w .

go-build: $(APP_DIST) ## build the Go server with the embedded web app (target/go/calin)
	rm -rf $(SERVER)/internal/server/web/dist
	cp -R $(APP)/dist $(SERVER)/internal/server/web/
	cd $(SERVER) && go build -trimpath -ldflags="-s -w" -o ../$(GO_BINARY) ./cmd/calin

go-gen: ## regenerate the JSON codec of the Go wire types
	cd $(PROTO) && go run ./gen

go-samples: ## ask serde and the Rust session manager again for what the Go tests compare with
	@mkdir -p $(PROTO)/testdata
	cd $(PROTO) && go run ./gen -cases > testdata/cases.tmp
	cargo run -q -p calin-proto --example wire_samples < $(PROTO)/testdata/cases.tmp > $(PROTO)/testdata/serde.tmp
	mv $(PROTO)/testdata/serde.tmp $(PROTO)/testdata/serde.jsonl && rm $(PROTO)/testdata/cases.tmp
	@home=$$(mktemp -d) && trap 'rm -rf "$$home"' EXIT && \
	  cargo run -q -p calin-core --example manager_sessions -- --home "$$home/played" \
	    < $(SERVER)/internal/core/manager/testdata/scripts.json > "$$home/lines" && \
	  mv "$$home/lines" "$$home/played/scenarios.jsonl" && \
	  cd $(SERVER) && go test ./internal/core/manager -run TestScriptedSessions -count=1 -args -played-by-rust "$$home/played"
