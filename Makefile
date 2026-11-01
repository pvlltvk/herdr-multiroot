WSM_TEST_HERDR ?= $(shell mise which herdr 2>/dev/null || command -v herdr)
RUN ?= .

.PHONY: build test integration lint fmt

build:
	go build -o bin/wsm ./cmd/wsm

test:
	go test -race ./...

integration: build
	@test -n "$(WSM_TEST_HERDR)" || { echo "herdr not found: set WSM_TEST_HERDR=/path/to/herdr" >&2; exit 1; }
	WSM_TEST_HERDR="$(WSM_TEST_HERDR)" go test -race -count=1 -tags integration -run '$(RUN)' ./internal/itest/...

lint:
	go vet -tags integration ./...
	golangci-lint run --build-tags integration

fmt:
	golangci-lint fmt
