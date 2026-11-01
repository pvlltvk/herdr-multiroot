#!/bin/sh
set -eu
cd "$(dirname "$0")/.."
if ! command -v go >/dev/null 2>&1; then
	echo "multiroot: Go is required to build bin/multiroot" >&2
	exit 1
fi
mkdir -p bin
go build -o bin/multiroot ./cmd/multiroot
