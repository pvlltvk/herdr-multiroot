#!/bin/sh
set -eu
cd "$(dirname "$0")/.."
if ! command -v go >/dev/null 2>&1; then
	echo "wsm: Go is required to build bin/wsm" >&2
	exit 1
fi
mkdir -p bin
go build -o bin/wsm ./cmd/wsm
