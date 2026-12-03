# SiteMoment Desktop: common commands for local development.
#
#   make dev        run the app with hot reload (test data in $(DATA_DIR))
#   make run        build once and run the binary
#   make app        build the unsigned macOS .app / .dmg into bin/release
#   make test       Go and frontend tests
#   make kition     fetch the Kition SDK 外联 (outreach) runs on (macOS; third_party/kition)
#   make test-kit   外联's Go tests against the Kition kits
#   make reset      delete the test data directory
#
# Google (Search Console, GA4) uses the "Desktop app" OAuth client the
# backend hands out at GET /v1/desktop/config (owner's central config in
# the admin console); no .env.local needed for that. To use your own OAuth
# client instead (an env/ldflags override always wins over the backend's),
# put it in .env.local (optional, not committed):
#
#   SITEMOMENT_GOOGLE_CLIENT_ID=...
#   SITEMOMENT_GOOGLE_CLIENT_SECRET=...

-include .env.local
export

WAILS    ?= $(shell command -v wails3 2>/dev/null || echo $(HOME)/go/bin/wails3)
DATA_DIR ?= /tmp/smd-test
VERSION  ?= 0.0.0-dev

export SITEMOMENT_DATA_DIR := $(DATA_DIR)

.PHONY: help setup bindings dev run app test test-kit kition reset

help:
	@sed -n '3,9p' Makefile | sed 's/^# //'

setup:
	@command -v $(WAILS) >/dev/null || go install github.com/wailsapp/wails/v3/cmd/wails3@v3.1.0
	cd frontend && npm install
	$(MAKE) bindings

bindings:
	cd frontend && npm run bindings

dev: setup kition
	@echo "data: $(DATA_DIR)"
	$(WAILS) dev

run: setup kition
	cd frontend && npm run build
	go build -o bin/sitemoment-dev .
	@echo "data: $(DATA_DIR)"
	./bin/sitemoment-dev

app: setup
	VERSION=$(VERSION) $(WAILS) task darwin:release
	@echo "open bin/release/SiteMoment-macos-universal.dmg"

test: setup
	cd frontend && npm test && npm run build
	go vet ./...
	go test ./...

# 外联 runs its kits from third_party/kition (not committed); without it the app says 外联 isn't
# available. A release fetches both Mac architectures (.github/workflows/release.yml).
kition: third_party/kition/manifest.json

third_party/kition/manifest.json:
	scripts/fetch-kition-sdk.sh

test-kit: kition
	go test -tags kit ./internal/outreach/...

reset:
	rm -rf $(DATA_DIR)
