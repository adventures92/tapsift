GO ?= go
GORELEASER ?= goreleaser
PYTHON ?= python3

.PHONY: build test check demo acceptance qa release-check release-notices release-snapshot release-verify release-homebrew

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

qa: check acceptance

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
