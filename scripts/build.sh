#!/bin/sh
# Builds bin/multiroot for herdr: the prebuilt release binary when it was built
# from this checkout's commit and verifies, otherwise from source with Go.
set -eu

repo=pvlltvk/herdr-multiroot
tmp=

cleanup() {
	[ -z "$tmp" ] || rm -rf "$tmp"
}
trap cleanup EXIT
trap 'exit 1' HUP INT TERM

say() {
	echo "multiroot: $*" >&2
}

die() {
	say "$*"
	exit 1
}

cd "$(dirname "$0")/.."

version=$(sed -n 's/^version *= *"\(.*\)"[[:space:]]*$/\1/p' herdr-plugin.toml)
[ -n "$version" ] || die "no version in herdr-plugin.toml"
tag=v$version
base=https://github.com/$repo/releases/download/$tag

build_from_source() {
	say "$1; building from source"
	if ! command -v go >/dev/null 2>&1; then
		say "a plain install needs Go 1.27 to build from source"
		say "to get a prebuilt binary instead, run: herdr plugin install $repo --ref $tag"
		exit 1
	fi
	mkdir -p bin
	go build -o bin/multiroot ./cmd/multiroot
	exit 0
}

fetch() {
	if command -v curl >/dev/null 2>&1; then
		curl -fsSL --retry 2 -o "$2" "$1"
	else
		wget -q -O "$2" "$1"
	fi
}

sha256_of() {
	if command -v sha256sum >/dev/null 2>&1; then
		sha256sum "$1" | sed 's/[[:space:]].*//'
	else
		shasum -a 256 "$1" | sed 's/[[:space:]].*//'
	fi
}

refuse() {
	rm -f bin/multiroot
	die "$*; not falling back to a source build. Report it privately: https://github.com/$repo/security/advisories/new"
}

case $(uname -s) in
Linux) os=linux ;;
Darwin) os=darwin ;;
*) os= ;;
esac
case $(uname -m) in
x86_64 | amd64) arch=amd64 ;;
aarch64 | arm64) arch=arm64 ;;
*) arch= ;;
esac
if [ -z "$os" ] || [ -z "$arch" ]; then
	build_from_source "no prebuilt binary for unsupported platform $(uname -s)/$(uname -m)"
fi
asset=multiroot_${os}_$arch

if ! command -v curl >/dev/null 2>&1 && ! command -v wget >/dev/null 2>&1; then
	build_from_source "neither curl nor wget is available to download the release"
fi

tmp=$(mktemp -d)
head=$(git rev-parse HEAD 2>/dev/null) || head=
if ! fetch "$base/COMMIT" "$tmp/COMMIT" 2>/dev/null; then
	build_from_source "could not download the COMMIT file of release $tag"
fi
released=$(tr -d ' \r\n' <"$tmp/COMMIT")
case $released in
*[!0-9a-f]* | "") shown=unknown ;;
*) shown=$released ;;
esac
if [ -z "$head" ] || [ "$released" != "$head" ]; then
	build_from_source "release $tag was built from commit $shown, this checkout is ${head:-unknown}"
fi

if ! fetch "$base/$asset" "$tmp/$asset" 2>/dev/null; then
	build_from_source "could not download $asset from release $tag"
fi
if ! fetch "$base/SHA256SUMS" "$tmp/SHA256SUMS" 2>/dev/null; then
	build_from_source "could not download SHA256SUMS from release $tag"
fi

if ! command -v sha256sum >/dev/null 2>&1 && ! command -v shasum >/dev/null 2>&1; then
	rm -f bin/multiroot
	die "cannot verify $asset: neither sha256sum nor shasum is available; install one and try again"
fi
want=$(sed -n "s/^\([0-9a-fA-F]\{64\}\)[[:space:]]\{1,\}\*\{0,1\}$asset\$/\1/p" "$tmp/SHA256SUMS")
[ -n "$want" ] || refuse "SHA256SUMS of release $tag has no checksum for $asset"
got=$(sha256_of "$tmp/$asset")
[ "$got" = "$want" ] || refuse "checksum mismatch for $asset of release $tag"

chmod 755 "$tmp/$asset"
mkdir -p bin
mv "$tmp/$asset" bin/multiroot
say "installed $asset of release $tag"
