# Makefile template for OT Fabric protocol libraries (policy 1.2, GO-006/GO-007, GO-013, TEST-012).
# Derived from go-canopen/go-canbus. Replace go-ads and ADS.
# A go build that writes a binary uses -o bin/<name>, also from a nested module (GO-013).

.DEFAULT_GOAL := help
.PHONY: help check fmt fmt-check vet lint lint-ci vuln test coverage coverage-check coverage-pkg-check coverpkg-check fuzz bench adsdef-upstream cross docs-check e2e interop

help: ## This help
	@awk 'BEGIN {FS = ":.*?## "} /^[a-zA-Z0-9_-]+:.*?## / {printf "\033[36m%-18s\033[0m %s\n", $$1, $$2}' $(MAKEFILE_LIST)

# A parent go.work must not change this module's dependencies.
export GOWORK := off

# Format with the gofmt of the Go version in go.mod, as CI does.
GO_MOD_VERSION := $(shell sed -nE 's/^go ([0-9]+\.[0-9]+).*/\1/p' go.mod | head -n1)
GOFMT_CI = $(shell GOTOOLCHAIN=go$(GO_MOD_VERSION).0 go env GOROOT)/bin/gofmt

TEST_PKGS := $(shell go list ./... | grep -v '/examples')
# Coverage counts production packages only. Exclusions are justified in
# TESTING.md ("Coverage policy"); never exclude production code.
COVER_PKGS := $(shell go list ./... | grep -v -e '/examples' -e '/internal/cmd' -e '/e2e' -e '/interop' -e '/internal/leakcheck' -e '/internal/pipe' | paste -sd, -)
COVER_MIN := 90
# Per-package floor (TEST-012); needs -coverpkg coverage.out from `make coverage`.
COVER_PKG_MIN := 80
FUZZTIME ?= 10s
# docsync release of docs-check (DOC-008).
DOCSYNC_VERSION := v0.4.0

check: fmt-check vet lint-ci vuln test coverage-check coverage-pkg-check coverpkg-check docs-check ## Everything CI's PR gate runs

fmt: ## Format with the go.mod Go version's gofmt
	@$(GOFMT_CI) -w .

fmt-check: ## Fail if gofmt would change a file
	@out="$$($(GOFMT_CI) -l .)"; if [ -n "$$out" ]; then echo "Not formatted:"; echo "$$out"; exit 1; fi

vet: ## go vet (host, linux, windows)
	@go vet ./...
	@GOOS=linux go vet ./...
	@GOOS=windows go vet ./...

lint: lint-ci ## Alias of lint-ci

lint-ci: ## golangci-lint (version pinned by the shared workflow)
	@golangci-lint run ./...

vuln: ## govulncheck
	@govulncheck ./...

test: ## Tests with the race detector
	@go test -count=1 -race $(TEST_PKGS)

e2e: ## Client against server on loopback TCP (part of make test)
	@go test -count=1 -race ./e2e

# Against the reference images of otfabric/ads-interop, which ADS_INTEROP_*_IMAGE
# may name; see TESTING.md.
interop: ## Interoperability tests (Docker)
	@go vet -tags interop ./interop/...
	@INTEROP_REQUIRED=1 go test -v -tags interop -count=1 -timeout 5m ./interop

coverage: ## Coverage profile over COVER_PKGS
	@go test -count=1 -race -covermode=atomic -coverpkg=$(COVER_PKGS) -coverprofile=coverage.out $(TEST_PKGS)
	@go tool cover -func=coverage.out | tail -1

coverage-check: coverage ## Fail below COVER_MIN
	@total=$$(go tool cover -func=coverage.out | awk '/^total:/ {sub("%","",$$3); print $$3}'); \
	awk -v t="$$total" -v m="$(COVER_MIN)" 'BEGIN { if (t+0 < m+0) { printf "coverage %.1f%% < %s%%\n", t, m; exit 1 } else printf "coverage %.1f%% >= %s%%\n", t, m }'

coverage-pkg-check: coverage ## Fail when a package is below COVER_PKG_MIN
	@awk -v m="$(COVER_PKG_MIN)" 'NR > 1 { n[$$1] = $$2; if ($$3 > 0) h[$$1] = 1 } \
	END { for (k in n) { p = k; sub(/\/[^\/]*$$/, "", p); s[p] += n[k]; if (k in h) c[p] += n[k] } \
	for (p in s) { v = 100 * c[p] / s[p]; if (v < m) { printf "%s: %.1f%% < %s%%\n", p, v, m; bad = 1 } } exit bad }' coverage.out

coverpkg-check: ## Fail if CI's coverpkg differs from COVER_PKGS
	@ci=$$(sed -nE 's/^ *coverpkg: *"?([^"]*)"?/\1/p' .github/workflows/ci.yml | head -1); \
	[ "$$ci" = "$(COVER_PKGS)" ] || { echo "ci.yml coverpkg differs from COVER_PKGS"; exit 1; }

fuzz: ## Run every Fuzz target for FUZZTIME (targets discovered, never listed)
	@for pkg in $(TEST_PKGS); do \
		for t in $$(go test -list '^Fuzz' $$pkg | grep '^Fuzz'); do \
			echo "fuzz $$pkg $$t"; \
			go test -run '^$$' -fuzz "^$$t$$" -fuzztime $(FUZZTIME) $$pkg || exit 1; \
		done; \
	done

bench: ## Benchmarks
	@go test -run '^$$' -bench . -benchmem $(TEST_PKGS)

adsdef-upstream: ## Compare the constants of Beckhoff's current AdsDef.h with the copy (network)
	@ADSDEF_URL=https://raw.githubusercontent.com/Beckhoff/ADS/master/AdsLib/standalone/AdsDef.h go test -count=1 -run '^TestAdsDefUpstream$$' ./adscodec

cross: ## Cross-compile without cgo for supported platforms
	@for p in linux/amd64 linux/arm64 linux/arm darwin/arm64 windows/amd64; do \
		CGO_ENABLED=0 GOOS=$${p%/*} GOARCH=$${p#*/} go build ./... || exit 1; done

# The documents against the code (DOC-008): docsync, as docs-check.yml runs it.
docs-check: ## Check that the documents agree with the code (docsync)
	@go run github.com/otfabric/docsync@$(DOCSYNC_VERSION) check .
