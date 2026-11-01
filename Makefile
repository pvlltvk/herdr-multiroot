MULTIROOT_TEST_HERDR ?= $(shell mise which herdr 2>/dev/null || command -v herdr)
RUN ?= .

.PHONY: build test integration lint fmt

build:
	go build -o bin/multiroot ./cmd/multiroot

test:
	go test -race ./...

integration: build
	@test -n "$(MULTIROOT_TEST_HERDR)" || { echo "herdr not found: set MULTIROOT_TEST_HERDR=/path/to/herdr" >&2; exit 1; }
	MULTIROOT_TEST_HERDR="$(MULTIROOT_TEST_HERDR)" go test -race -count=1 -tags integration -run '$(RUN)' ./internal/itest/...

lint:
	go vet -tags integration ./...
	golangci-lint run --build-tags integration

fmt:
	golangci-lint fmt
