.PHONY: help screenshots build build-dev pages check-pages release sign-macos-local check-tools test test-isolated fuzz-smoke fmt-check vet lint check-embedtools check-embedtools-isolated check cover check-mac-fixtures check-design-tokens mac-test mac-build

# help: list the targets (each target's comment above it is the description).
help:
	@echo "abacus make targets:"
	@echo "  build        one self-contained binary with every tool inside (needs gh, npm, bun)"
	@echo "  build-dev    quick go build with no tools built in (for working on abacus)"
	@echo "  pages        build the GitHub Pages landing page into _site/"
	@echo "  check-pages  verify the GitHub Pages landing page builds cleanly"
	@echo "  test         go test ./... (use an isolated HOME and XDG_*; see CONTRIBUTING.md)"
	@echo "  test-isolated  go test -count=1 in a temp HOME and XDG_* (what turbo runs)"
	@echo "  fuzz-smoke   bounded native Go fuzz smoke run across parser packages"
	@echo "  fmt-check    fail if gofmt would change anything"
	@echo "  vet          go vet ./..."
	@echo "  lint         shellcheck (and actionlint when installed)"
	@echo "  check        what CI runs: gofmt, vet, shellcheck, tests, tagged-build check"
	@echo "  cover        per-package test coverage summary"
	@echo "  check-tools  verify the fetched tools still match their pins"
	@echo "  check-design-tokens fail if a Mac app view uses a raw spacing, size or color instead of a design token"
	@echo "  check-mac-fixtures  fail if apps/mac's copied core fixtures drifted (no Xcode needed)"
	@echo "  mac-test     swift test for the native app (macOS, Xcode; not part of check)"
	@echo "  mac-build    headless xcodebuild of Abacus.app with bin/abacus embedded (macOS, Xcode)"
	@echo "  screenshots  regenerate docs/images/*.png from demo data (needs termshot, tmux)"
	@echo "  release      the platform archives in dist/ (make release VERSION=x.y.z)"

# The platform this machine builds for, as os-arch (the names the scripts and the blob folders use).
PLATFORM := $(shell go env GOOS)-$(shell go env GOARCH)

# build: ONE self-contained binary with every tool inside it. It fetches and verifies the pinned
# tools (bd, lambe, beads-lease from their releases, the Board CLI built from its npm package),
# compresses them into internal/embedtools/blobs/$(PLATFORM) (gitignored, never committed), and builds
# with -tags embedtools. Needs gh (a login that can read andrew-bierman/beads-lease), npm and bun.
build:
	scripts/embed-tools.sh --platform $(PLATFORM) --blobs internal/embedtools/blobs/$(PLATFORM)
	go build -tags embedtools -o bin/abacus ./cmd/abacus

# build-dev: a plain go build, quick, with no tools built in. Doctor says so; it is for working on
# abacus itself.
build-dev:
	go build -o bin/abacus ./cmd/abacus

# pages: build the static GitHub Pages landing page into _site/.
pages:
	scripts/build-pages.sh --out _site

# check-pages: build and verify the static GitHub Pages landing page in a temp directory.
check-pages:
	scripts/build-pages.sh --check

# screenshots: the README images, rendered by termshot from the demo data in a throwaway HOME.
screenshots:
	scripts/screenshots.sh

# release: the four platform archives and SHA256SUMS in dist/. make release VERSION=0.1.0
release:
	@test -n "$(VERSION)" || { echo "usage: make release VERSION=x.y.z"; exit 2; }
	scripts/package-release.sh $(VERSION)

# sign-macos-local: build darwin/arm64 from the working tree into a scratch directory, sign it with the
# local Developer ID (scripts/sign-macos.sh) and show codesign and Gatekeeper's verdict. Notarization runs
# only when NOTARY_KEYCHAIN_PROFILE names a stored notarytool profile; otherwise it is skipped, loudly.
# Built-in tools are included when internal/embedtools/blobs/darwin-arm64 exists (after make build).
sign-macos-local:
	@set -e; d="$$(mktemp -d "$${TMPDIR:-/tmp}/abacus-sign.XXXXXX")"; trap 'rm -rf "$$d"' EXIT; \
	mkdir "$$d/abacus_local_darwin_arm64"; \
	tags=""; [ -d internal/embedtools/blobs/darwin-arm64 ] && tags="-tags embedtools" || echo "no built-in tools in this build (run make build once to fetch them)"; \
	CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build -trimpath $$tags -o "$$d/abacus_local_darwin_arm64/abacus" ./cmd/abacus; \
	if [ -z "$$NOTARY_KEYCHAIN_PROFILE" ]; then echo "notarization skipped: set NOTARY_KEYCHAIN_PROFILE to a notarytool profile to include it"; skip=--skip-notarize; fi; \
	scripts/sign-macos.sh "$$d/abacus_local_darwin_arm64" $$skip; \
	codesign -dv "$$d/abacus_local_darwin_arm64/abacus"

# check-tools: verify, without changing anything, that the fetched tools still match their pins.
check-tools:
	scripts/embed-tools.sh --check

test:
	go test ./...

# test-isolated: the tests in a throwaway HOME and XDG_*, never cached by go (-count=1).
test-isolated:
	scripts/with-isolated-env.sh go test -count=1 ./...

# fuzz-smoke: bounded native Go fuzz smoke run across parser packages in an isolated env.
fuzz-smoke:
	scripts/fuzz-smoke.sh

fmt-check:
	@test -z "$$(gofmt -l .)" || { gofmt -l .; exit 1; }

vet:
	go vet ./...

# lint: shellcheck always; actionlint when it is installed (CI's hosted image may not have it).
lint:
	shellcheck -x -P SCRIPTDIR scripts/*.sh scripts/lib/*.sh apps/mac/scripts/*.sh
	@if command -v actionlint >/dev/null 2>&1; then actionlint; else echo "lint: actionlint not installed, skipped"; fi

# check-embedtools: the tagged build, skipped (it says so) when no blobs exist.
check-embedtools:
	scripts/check-embedtools.sh

check-embedtools-isolated:
	scripts/with-isolated-env.sh scripts/check-embedtools.sh

# check: what CI runs, plus the tagged build when blobs exist (it says so and skips when they do not).
check: fmt-check vet lint check-pages check-mac-fixtures check-design-tokens test check-embedtools

# check-mac-fixtures: the native app's vendored copies of core's goldens, transcripts and schemas must
# equal core's. Fix with apps/mac/scripts/sync-fixtures.sh. Plain sh, no Xcode.
check-mac-fixtures:
	apps/mac/scripts/sync-fixtures.sh --check

# check-design-tokens: the Mac app's views use design tokens, never raw spacing, sizes or colors (scripts/check-design-tokens.sh).
check-design-tokens:
	scripts/check-design-tokens.sh

# The native app targets below need macOS and Xcode. check and test above never touch them.
# mac-test: the app's Swift tests. The conformance tests run the real bin/abacus (make build-dev first)
# and skip when it is absent.
mac-test: check-design-tokens
	cd apps/mac && ABACUS_BIN="$(CURDIR)/bin/abacus" swift test
	cd apps/mac && swift build -Xswiftc -DAPP_STORE --product AbacusMac

# mac-build: Abacus.app without a signing identity, nothing launched, bin/abacus embedded as the helper.
# Output: apps/mac/build/DerivedData/Build/Products/Debug/Abacus.app
mac-build:
	@test -x bin/abacus || { echo "bin/abacus missing: run make build-dev (or make build) first"; exit 2; }
	cd apps/mac && ABACUS_BINARY="$(CURDIR)/bin/abacus" xcodebuild -project AbacusMacApp.xcodeproj \
	  -scheme AbacusMacApp -destination 'platform=macOS' -derivedDataPath build/DerivedData \
	  CODE_SIGNING_ALLOWED=NO build

# cover: statement coverage per package, in an isolated HOME and XDG_*; the profile is cover.out
# (git-ignored).
cover:
	@t=$$(mktemp -d); trap 'rm -rf "$$t"' EXIT; \
	  HOME=$$t/home XDG_CONFIG_HOME=$$t/config XDG_STATE_HOME=$$t/state XDG_DATA_HOME=$$t/data \
	  go test -count=1 -coverprofile=cover.out ./... | grep -v 'no test files'
