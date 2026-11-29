MULTIROOT_TEST_HERDR ?= $(shell mise which herdr 2>/dev/null || command -v herdr)
RUN ?= .
COVER ?=
GOVULNCHECK_VERSION ?= v1.10.0

.PHONY: build test integration vet lint fmt fmt-check tidy-check vuln

build:
	go build -o bin/multiroot ./cmd/multiroot

test:
	go test -race $(if $(COVER),-coverprofile=$(COVER) -covermode=atomic) ./...

integration: build
	@test -n "$(MULTIROOT_TEST_HERDR)" || { echo "herdr not found: set MULTIROOT_TEST_HERDR=/path/to/herdr" >&2; exit 1; }
	MULTIROOT_TEST_HERDR="$(MULTIROOT_TEST_HERDR)" go test -race -count=1 -tags integration -run '$(RUN)' ./internal/itest/...

vet:
	go vet -tags integration ./...

lint: vet
	golangci-lint config verify
	golangci-lint run --build-tags integration

fmt:
	golangci-lint fmt

fmt-check:
	golangci-lint fmt --diff

tidy-check:
	go mod tidy -diff

vuln:
	go run golang.org/x/vuln/cmd/govulncheck@$(GOVULNCHECK_VERSION) ./...
