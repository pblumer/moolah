# The executable name; keep in step with internal/branding.
NAME      := moolah
PKG       := github.com/pblumer/moolah
VERSION   ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
COMMIT    ?= $(shell git rev-parse HEAD 2>/dev/null || echo unknown)
# The commit date rather than the build time, so builds are repeatable.
DATE      ?= $(shell git log -1 --format=%cI 2>/dev/null || echo unknown)
INFO      := $(PKG)/internal/buildinfo
LDFLAGS   := -s -w -X $(INFO).Version=$(VERSION) -X $(INFO).Commit=$(COMMIT) -X $(INFO).Date=$(DATE)
GOBUILD   := CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)"
PLATFORMS := linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64 windows/arm64

STATICCHECK := honnef.co/go/tools/cmd/staticcheck@v0.8.2
GOVULNCHECK := golang.org/x/vuln/cmd/govulncheck@v1.11.0

.PHONY: build web release smoke browser check measure accuracy history notices icons fmt vet staticcheck vuln test web-check clean

build: web
	$(GOBUILD) -o bin/$(NAME) ./cmd/moolah

web: web/node_modules
	npm --prefix web run build

web/node_modules: web/package.json web/package-lock.json
	npm --prefix web ci
	touch $@

# Whoever builds the same commit gets the same files, wherever the folder is:
# exactly the Go version of go.mod, no settings of this computer, and nothing
# about the state of the repository, which changes when a tag is added.
RELEASE_ENV = GOENV=off GOFLAGS= GOEXPERIMENT= GOTOOLCHAIN=go$(shell go list -m -f '{{.GoVersion}}')

release: web
	rm -rf bin/release
	@set -e; for p in $(PLATFORMS); do \
		os=$${p%/*}; arch=$${p#*/}; ext=; [ $$os != windows ] || ext=.exe; \
		echo "build $$p"; \
		GOOS=$$os GOARCH=$$arch $(RELEASE_ENV) $(GOBUILD) -buildvcs=false -o bin/release/$(NAME)-$$os-$$arch$$ext ./cmd/moolah; \
	done
	go run ./internal/release -folder bin/release -fonts web/static/fonts \
		-version "$(VERSION)" -commit "$(COMMIT)" -date "$(DATE)" $(PLATFORMS)
	@cat bin/release/SHA256SUMS

smoke: build
	SMOKE_BINARY=$(CURDIR)/bin/$(NAME) go test -count=1 -v ./test/smoke

# Needs Chrome or Chromium; set BROWSER if it is not found.
browser: build
	APP_BINARY=$(CURDIR)/bin/$(NAME) npm --prefix web run test:browser

# The independent checks run in parallel; smoke rebuilds web/dist afterwards.
check:
	$(MAKE) -j4 --output-sync=target fmt vet staticcheck vuln test web-check
	$(MAKE) build
	$(MAKE) -j2 --output-sync=target -o build smoke browser

fmt:
	@out=$$(gofmt -l cmd internal test web/*.go); [ -z "$$out" ] || { echo "gofmt needed:"; echo "$$out"; exit 1; }

# Run after changing a dependency and reviewing its license.
notices:
	UPDATE_NOTICES=1 go test -count=1 ./internal/notices

# Run after changing an icon. Needs rsvg-convert; the results are checked in.
icons:
	for size in 192 512; do rsvg-convert -w $$size web/static/icon.svg -o web/static/icons/$$size.png; done
	rsvg-convert -w 512 web/icons/full.svg -o web/static/icons/full.png
	rsvg-convert -w 180 web/icons/full.svg -o web/static/icons/apple.png

vet:
	go vet ./...

staticcheck:
	go run $(STATICCHECK) ./...

vuln:
	go run $(GOVULNCHECK) ./...

# The race detector needs CGO and a C compiler; the product does not.
test:
	CGO_ENABLED=1 go test -race ./...

# Times with 100,000 entries, without the race detector and without CGO.
measure:
	MEASURE=100000 CGO_ENABLED=0 go test -tags measure -p 1 -count=1 -v -run '^TestMeasure' ./internal/storage/sqlite ./internal/transport/httpserver

# How far kept forecasts were from the year that followed, in invented households.
accuracy:
	@out=$$(go test -count=1 -v -run '^TestAccuracy$$' ./internal/storage/sqlite); status=$$?; \
	printf '%s\n' "$$out" | sed -n 's/^ *|/|/p'; [ $$status -eq 0 ] || printf '%s\n' "$$out"; exit $$status

# Data of the program as it is now, for testing later updates. Run it before
# adding a migration, and check the new file in.
history: build
	go run ./test/history --binary $(CURDIR)/bin/$(NAME) --output internal/instance/testdata/history

web-check: web/node_modules
	npm --prefix web run check
	npm --prefix web test
	npm --prefix web audit

clean:
	rm -rf bin
