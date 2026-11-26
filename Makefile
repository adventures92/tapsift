GO ?= go
GORELEASER ?= goreleaser
PYTHON ?= python3
NPM_OUTPUT ?= bin/npm-release

.PHONY: build test check demo acceptance qa distribution-check release-check release-notices release-snapshot release-verify release-homebrew release-npm

build:
	mkdir -p bin
	$(GO) build -trimpath -o bin/tapsift ./cmd/tapsift

test:
	$(GO) test ./...

check:
	$(GO) test -race ./...
	$(GO) vet ./...

acceptance: build
	$(PYTHON) -m unittest discover -s scripts -p 'test_acceptance.py'
	$(PYTHON) scripts/acceptance.py

qa: check acceptance distribution-check

distribution-check:
	sh -n scripts/install.sh
	$(PYTHON) -m unittest discover -s scripts -p 'test_install.py'
	$(PYTHON) -m unittest discover -s scripts -p 'test_*release*.py'
	$(PYTHON) -m unittest discover -s scripts -p 'test_verify_distribution.py'

demo:
	$(GO) run ./cmd/tapsift --demo

release-check:
	$(GORELEASER) check

release-notices:
	$(GO) run ./tools/releasecheck notices bin/release-licenses

# Existing outputs are intentionally preserved; move them aside before rebuilding.
release-snapshot: release-check release-notices
	TAPSIFT_RELEASE_COMMIT="$$(git rev-parse HEAD)" $(GORELEASER) release --snapshot --parallelism 2
	$(MAKE) release-verify

release-verify:
	$(GO) run ./tools/releasecheck verify dist

release-homebrew:
	$(GO) run ./tools/releasecheck homebrew dist

release-npm:
	$(GO) run ./tools/releasecheck npm dist $(NPM_OUTPUT)/packages
	$(PYTHON) scripts/npm_release.py pack $(NPM_OUTPUT)/packages $(NPM_OUTPUT)/tarballs
	$(PYTHON) scripts/npm_release.py smoke $(NPM_OUTPUT)/tarballs
