GO ?= go

.PHONY: build test check demo

build:
	mkdir -p bin
	$(GO) build -trimpath -o bin/tapsift ./cmd/tapsift

test:
	$(GO) test ./...

check:
	$(GO) test -race ./...
	$(GO) vet ./...

demo:
	$(GO) run ./cmd/tapsift --demo
