# Makefile template for OT Fabric protocol libraries (policy 1.2, GO-006/GO-007, GO-013, TEST-012).
# Derived from go-canopen/go-canbus. Replace go-ads and ADS.
# A go build that writes a binary uses -o bin/<name>, also from a nested module (GO-013).

.DEFAULT_GOAL := help
.PHONY: help check fmt fmt-check vet lint lint-ci vuln test test-386 test-large test-slow soak coverage coverage-check coverage-pkg-check coverpkg-check fuzz bench generate generate-check adsdef-upstream captures-verify captures-extended captures-generate cross docs-check e2e interop core-deps-check mqtt serial mqtt-interop examples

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
COVER_PKGS := $(shell go list ./... | grep -v -e '/examples' -e '/internal/cmd' -e '/e2e' -e '/interop' -e '/internal/leakcheck' -e '/internal/soak' -e '/internal/measure' -e '/internal/pipe' -e '/internal/testcert' -e '/internal/simplc' | paste -sd, -)
COVER_MIN := 90
# Per-package floor (TEST-012); needs -coverpkg coverage.out from `make coverage`.
COVER_PKG_MIN := 80
FUZZTIME ?= 10s
# docsync release of docs-check (DOC-008).
DOCSYNC_VERSION := v0.4.0

check: fmt-check vet lint lint-ci vuln test coverage-check coverage-pkg-check coverpkg-check core-deps-check generate-check docs-check examples mqtt ## Everything CI's PR gate runs

fmt: ## Format with the go.mod Go version's gofmt
	@$(GOFMT_CI) -w .

fmt-check: ## Fail if gofmt would change a file
	@out="$$($(GOFMT_CI) -l .)"; if [ -n "$$out" ]; then echo "Not formatted:"; echo "$$out"; exit 1; fi

vet: ## go vet (host, linux, windows)
	@go vet ./...
	@GOOS=linux go vet ./...
	@GOOS=windows go vet ./...
	@go vet -tags captures ./...

lint: ## staticcheck, with the files behind build tags and the nested modules
	@staticcheck -tags interop,captures ./...
	@cd adsmqtt && staticcheck -tags interop ./...
	@cd adsserial && staticcheck ./...
	@cd examples/metrics && staticcheck ./...

lint-ci: ## golangci-lint (version pinned by the shared workflow)
	@golangci-lint run ./...
	@cd examples/metrics && golangci-lint run ./...

vuln: ## govulncheck
	@govulncheck ./...
	@cd examples/metrics && govulncheck ./...

test: ## Tests with the race detector
	@go test -count=1 -race $(TEST_PKGS)

# The shared CI workflow leaves examples/ out of its test jobs, as TEST_PKGS does.
# Those of the nested modules run with `make mqtt` and `make serial`.
examples: ## Build the example programs and run their tests
	@go build -o /dev/null ./examples/...
	@go test -count=1 -race ./examples/...
	@cd examples/metrics && go vet ./... && go test -count=1 -race ./...

# With GOOS and GOARCH as the caller sets them: CI runs it on amd64, on arm64 and as 386.
test-large: ## Tests with the largest files that the limits allow (ADS_LARGE_FILES_REQUIRED; needs 2 GiB of memory)
	@ADS_LARGE_FILES_REQUIRED=1 go test -count=1 ./snapshot ./bootproject

test-386: ## Tests of the three modules as linux/386 (no race detector there; needs a linux/amd64 host)
	@GOOS=linux GOARCH=386 CGO_ENABLED=0 go test -count=1 ./...
	@cd adsmqtt && GOOS=linux GOARCH=386 CGO_ENABLED=0 go test -count=1 ./...
	@cd adsserial && GOOS=linux GOARCH=386 CGO_ENABLED=0 go test -count=1 ./...

# The packages whose tests have a clock or a connection. The others only take longer, and so
# do the tests that measure memory.
SLOW_PKGS := ./adscodec ./client ./connect ./discovery ./e2e ./internal/events ./internal/handshake ./internal/transport ./server
SLOW_TEST := SLOW_ROOT=$(CURDIR) SLOW_MODCACHE=$$(go env GOMODCACHE) GOOS=linux CGO_ENABLED=0 go test -count=1 -p 8 -exec $(CURDIR)/internal/slow/exec.sh

test-slow: ## Tests on a quarter of a processor, to find those that need a fast machine (Docker)
	@$(SLOW_TEST) -skip 'Memory$$' $(SLOW_PKGS)
	@cd adsmqtt && $(SLOW_TEST) . ./internal/...
	@cd adsserial && $(SLOW_TEST) .

# How long each of the three modules repeats its rounds. A workspace gives the nested modules
# the core of this commit. ADS_SOAK_REPORT is a directory for the samples (TESTING.md).
SOAKTIME ?= 2m
SOAK_TEST := GOWORK=$(CURDIR)/.soak.work go test -tags soak -count=1 -race -timeout 0 -v -run '^TestSoak'

soak: ## Client and server under load for SOAKTIME in each module, watching memory, goroutines and files
	@rm -f .soak.work .soak.work.sum
	@printf 'go 1.26.0\n\nuse (\n\t.\n\t./adsmqtt\n\t./adsserial\n)\n' > .soak.work
	@status=0; export ADS_SOAK_DURATION=$(SOAKTIME); \
	$(SOAK_TEST) ./e2e & core=$$!; \
	(cd adsmqtt && $(SOAK_TEST) .) & mqtt=$$!; \
	(cd adsserial && $(SOAK_TEST) .) & serial=$$!; \
	for p in $$core $$mqtt $$serial; do wait $$p || status=1; done; \
	rm -f .soak.work .soak.work.sum; exit $$status

e2e: ## Client against server on loopback TCP (part of make test)
	@go test -count=1 -race ./e2e

# Against the reference images of otfabric/ads-interop, which ADS_INTEROP_*_IMAGE
# may name; see TESTING.md.
interop: ## Interoperability tests (Docker)
	@go vet -tags interop ./interop/...
	@INTEROP_REQUIRED=1 go test -v -tags interop -count=1 -timeout 15m ./interop

coverage: ## Coverage profile over COVER_PKGS
	@go test -count=1 -race -timeout 20m -covermode=atomic -coverpkg=$(COVER_PKGS) -coverprofile=coverage.out $(TEST_PKGS)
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

generate: ## Write the Go code of tmcgen for the projects in tmc/testdata again
	@go test -count=1 -run '^TestGeneratedCode$$' ./e2e -update

generate-check: generate ## Fail if that changes a file
	@out="$$(git status --porcelain -- e2e/generated)"; if [ -n "$$out" ]; then echo "e2e/generated is not what tmcgen writes:"; echo "$$out"; git --no-pager diff -- e2e/generated; exit 1; fi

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

# Recorded traffic, see testdata/captures/README.md. The originals are kept
# outside of the repository: some have no terms that allow to distribute them.
CAPTURES_DIR ?= $(HOME)/.cache/go-ads/captures

captures-verify: ## Recorded traffic: checksums, decoding and replay (offline, part of make test)
	@go test -count=1 -run '^Test(Capture|Corpus|Exchanges|Load|Recorded|Seeds|Tables|Values)' ./adscodec ./client ./discovery ./internal/capture ./server

captures-extended: ## Same for the captures that are not in the repository (network, tshark, Docker)
	@go run ./internal/cmd/captures extended "$(CAPTURES_DIR)/extended"
	@go run ./internal/cmd/captures raw "$(CAPTURES_DIR)/extended"
	@ADS_CAPTURES="$(CAPTURES_DIR)/extended" go test -count=1 -tags captures -run 'Extended$$' ./capture ./client ./internal/capture ./server

captures-generate: ## Make testdata/captures again from the originals (network, tshark, Docker)
	@go run ./internal/cmd/captures fetch "$(CAPTURES_DIR)/originals"
	@go run ./internal/cmd/captures generate "$(CAPTURES_DIR)/originals"
	@go run ./internal/cmd/captures verify "$(CAPTURES_DIR)/originals"

core-deps-check: ## Fail if the core module depends on anything (ADR 0001, ADR 0016)
	@deps=$$(go list -m all | tail -n +2); if [ -n "$$deps" ]; then echo "The core module has dependencies:"; echo "$$deps"; exit 1; fi

# The nested modules, which go commands in the root leave out.
mqtt: MODULE = adsmqtt
serial: MODULE = adsserial
mqtt: ## Vet, lint, vulnerabilities, tests and coverage of adsmqtt
serial: ## The same for adsserial
mqtt serial:
	@cd $(MODULE) && go vet ./... && golangci-lint run ./... && govulncheck ./...
	@cd $(MODULE) && go test -count=1 -race -covermode=atomic -coverprofile=coverage.out .
	@cd $(MODULE) && go test -count=1 -race $$(go list ./... | grep -e /examples/ -e /internal/)
	@cd $(MODULE) && go tool cover -func=coverage.out | awk -v m="$(COVER_MIN)" -v n="$(MODULE)" '/^total:/ {sub("%","",$$3); printf "%s: coverage %.1f%%\n", n, $$3; exit ($$3+0 < m+0)}'

mqtt-interop: ## Interoperability tests of adsmqtt, with a broker (Docker)
	@cd adsmqtt && go vet -tags interop ./... && INTEROP_REQUIRED=1 go test -v -tags interop -count=1 -timeout 10m ./interop

cross: ## Cross-compile without cgo for supported platforms
	@for p in linux/amd64 linux/arm64 linux/arm darwin/arm64 windows/amd64; do \
		CGO_ENABLED=0 GOOS=$${p%/*} GOARCH=$${p#*/} go build ./... || exit 1; done

# The documents against the code (DOC-008): docsync, as docs-check.yml runs it.
docs-check: ## Check that the documents agree with the code (docsync)
	@go run github.com/otfabric/docsync@$(DOCSYNC_VERSION) check .
