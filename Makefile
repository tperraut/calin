# Calin: one entry point for every routine command.
# Put the toolchains on PATH here instead of relying on the caller's shell profile.
SHELL := /bin/bash
export PATH := $(HOME)/.local/share/vite-plus/bin:$(HOME)/.vite-plus/bin:$(PATH):/usr/local/go/bin

SERVER := server
PROTO := $(SERVER)/internal/proto
SERVER_BINARY := target/go/calin
# The release binary of this system, named as a release's asset.
RELEASE_BINARY = target/release/calin-$(shell cd $(SERVER) && go env GOOS)-$(shell cd $(SERVER) && go env GOARCH)
# On Linux the release is static. The tags replace what glibc would load at run time: name and user
# lookups, and SQLite's extensions.
RELEASE_TAGS_Linux := -tags netgo,osusergo,sqlite_omit_load_extension
RELEASE_LDFLAGS_Linux := -linkmode external -extldflags -static
# The oldest macOS this Go supports (macOS in its cmd/link/internal/ld/macho.go). Without it, clang
# targets the build machine's own version.
release-build: export MACOSX_DEPLOYMENT_TARGET := 13.0
SIGNIN_PROVIDER := target/go/signin-provider
# For the update's browser checks: the stand-in for GitHub and the versions it publishes.
RELEASES := target/go/releases
UPDATE_BINARIES := target/go/update
# GOTOOLCHAIN makes any Go from 1.21 on download and run the version server/go.mod names.
export GOTOOLCHAIN := go$(shell sed -n "s/^go //p" $(SERVER)/go.mod)
# Without -trimpath, the build cache keeps one copy of the same code per checkout path (`go help build`).
export GOFLAGS := -trimpath

# The web app the binary serves (docs/design/redesign).
APP := apps/app
# The wire types and the API client the web app imports.
CLIENT := packages/client
GEN := $(CLIENT)/src/gen
# The built web app, and what `vp build` reads to make it: the web build runs only when one of
# these is newer than the last build.
APP_DIST := $(APP)/dist/index.html
APP_INPUTS := $(shell find $(APP)/src $(APP)/public $(CLIENT)/src -type f ! -name '*.test.*') \
  $(wildcard $(APP)/index.html $(APP)/vite.config.ts $(APP)/package.json $(APP)/bun.lock $(APP)/tsconfig*.json)

.PHONY: help setup install check ci check-server check-client check-app check-release build-app embed-app gen gen-check samples fmt build release-build dev-server dev-app e2e e2e-deps e2e-app e2e-signin e2e-private e2e-update load readme-shots

help: ## list targets
	@grep -E '^[a-z-]+:.*## ' $(MAKEFILE_LIST) | sed -E 's/:.*## /\t/' | column -t -s "$$(printf '\t')"

setup: ## install the toolchains (the pinned Go, Vite+) and the web dependencies on a new machine
	@scripts/setup.sh

install: ## install web dependencies
	cd $(CLIENT) && vp install
	cd $(APP) && vp install

check: ci build-app ## the validation gate: run before every commit

ci: check-server gen-check check-client check-app check-release ## the gate without the web build: what CI runs

check-server: ## format, lint and test the server
	@files=$$(cd $(SERVER) && "$$(go env GOROOT)/bin/gofmt" -l .); \
	  if [ -n "$$files" ]; then echo "error: not formatted, run 'make fmt':"; echo "$$files"; exit 1; fi
	cd $(SERVER) && go vet ./...
	cd $(SERVER) && go tool staticcheck ./...
	cd $(SERVER) && go tool exhaustive ./...
	cd $(SERVER) && go tool go-check-sumtype -default-signifies-exhaustive=false ./...
	cd $(SERVER) && go test -race -count=1 ./...

check-client: ## format, lint, type-check and test the shared wire types and API client
	cd $(CLIENT) && vp check && vp test run

check-app: ## format, lint, type-check and test the web app
	cd $(APP) && vp check && vp test run

check-release: ## test the release script against throwaway repositories
	scripts/release_test.sh

build-app: $(APP_DIST) ## build the web app when its sources changed (a check that it compiles, part of make check)

$(APP_DIST): $(APP_INPUTS)
	cd $(APP) && vp build

gen: ## regenerate the JSON codec and the TypeScript types from server/internal/proto
	cd $(PROTO) && go run ./gen
	rm -rf $(GEN)
	cd $(PROTO) && go run ./gen -ts "$(CURDIR)/$(GEN)"

gen-check: ## fail when the committed TypeScript types differ from server/internal/proto (check-server compares the codec)
	@types=$$(mktemp -d) && trap 'rm -rf "$$types"' EXIT && \
	  (cd $(PROTO) && go run ./gen -ts "$$types") && \
	  { diff -r "$$types" $(GEN) || { echo "error: $(GEN) is out of date; run 'make gen' and commit the result"; exit 1; }; } && \
	  echo "$(GEN): $$(find "$$types" -type f | wc -l) files up to date"

samples: ## record again the answers the server's tests compare with; read the diff before committing it
	cd $(PROTO) && trap 'rm -f testdata/cases.tmp' EXIT && \
	  go run ./gen -cases > testdata/cases.tmp && \
	  go test . -run TestEveryTypeAnswers -count=1 -args -record testdata/cases.tmp
	cd $(SERVER) && go test ./internal/core/manager -run TestScriptedSessions -count=1 -args -record

fmt: ## format everything
	cd $(SERVER) && "$$(go env GOROOT)/bin/gofmt" -w .
	cd $(CLIENT) && vp fmt
	cd $(APP) && vp fmt

# $(1): the binary, $(2): more build flags, $(3): more linker flags
define build_calin
cd $(SERVER) && go build $(2) -ldflags="-s -w $(3)" -o ../$(1) ./cmd/calin
endef

embed-app: $(APP_DIST)
	rm -rf $(SERVER)/internal/server/web/dist
	cp -R $(APP)/dist $(SERVER)/internal/server/web/

build: embed-app ## production build: web app first, then the binary that embeds it, target/go/calin
	$(call build_calin,$(SERVER_BINARY))

release-build: embed-app ## build and check the release binary of this system, target/release/calin-<os>-<arch> (VERSION=1.2.3; on Linux needs the static glibc)
	@[[ "$$VERSION" =~ ^[0-9]+\.[0-9]+\.[0-9]+$$ ]] || { echo "error: run make release-build VERSION=1.2.3"; exit 1; }
	$(call build_calin,$(RELEASE_BINARY),$(RELEASE_TAGS_$(shell uname -s)),$(RELEASE_LDFLAGS_$(shell uname -s)) -X calin/internal/server.Version=$$VERSION)
	scripts/release.sh check $(RELEASE_BINARY) "$$VERSION"

dev-server: ## run the server with the mock runner on 127.0.0.1:4680, its data in target/dev-home
	cd $(SERVER) && CALIN_DRY_RUN=1 go run ./cmd/calin serve --home "$(CURDIR)/target/dev-home"

dev-app: ## run the web app's dev server on port 5174, proxying /api to the server
	cd $(APP) && vp dev

e2e: e2e-app e2e-signin e2e-private e2e-update ## browser end-to-end checks against the built binary with the mock runner (needs a Chromium-family browser; make -j4 runs the four at once)

e2e-deps: build
	cd $(SERVER) && go build -o ../$(SIGNIN_PROVIDER) ./tools/signin-provider
	cd e2e && vp install

e2e-app: e2e-deps
	cd e2e && node run.mjs ../$(SERVER_BINARY)

e2e-signin: e2e-deps
	cd e2e && node signin.mjs ../$(SERVER_BINARY) ../$(SIGNIN_PROVIDER)

e2e-private: e2e-deps
	cd e2e && node private.mjs ../$(SERVER_BINARY)

e2e-update: e2e-deps
	cd $(SERVER) && go build -o ../$(RELEASES) ./tools/releases
	$(call build_calin,$(UPDATE_BINARIES)/old,,-X calin/internal/server.Version=1.0.0)
	$(call build_calin,$(UPDATE_BINARIES)/broken,-overlay ../e2e/broken-start/overlay.json,-X calin/internal/server.Version=1.1.0)
	$(call build_calin,$(UPDATE_BINARIES)/new,,-X calin/internal/server.Version=1.2.0)
	cd e2e && node update.mjs ../$(UPDATE_BINARIES) ../$(RELEASES)

BINARY ?= $(SERVER_BINARY)
load: ## measure a server with ten mock agents (BINARY); prints JSON only, so it can go to a file
	@if [ "$(BINARY)" = "$(SERVER_BINARY)" ]; then $(MAKE) --no-print-directory build >&2; fi
	@cd e2e && vp install >&2
	@node e2e/load/load.mjs "$(BINARY)"

README_SHOTS := target/e2e/shots/readme
readme-shots: build ## retake the README pictures in docs/screenshots from the built binary in dry run (needs a browser and ImageMagick)
	cd e2e && vp install && node readme-shots.mjs ../$(SERVER_BINARY) ../$(README_SHOTS)
	@mkdir -p docs/screenshots
	@for name in flow changes editor terminal; do \
	  magick $(README_SHOTS)/desk-$$name.png -resize 1600x -colors 256 -dither None -strip docs/screenshots/$$name.png || exit 1; done
	magick $(README_SHOTS)/phone-task.png -strip docs/screenshots/phone.png
