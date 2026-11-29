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

unset CDPATH
cd -P -- "$(dirname "$0")/.."

valid_version() {
	case $1 in
	"" | *[!0-9A-Za-z.+-]*) return 1 ;;
	esac
	core=${1%%[-+]*}
	rest=${1#"$core"}
	case $core in
	*[!0-9.]* | .* | *. | *..* | *.*.*.*) return 1 ;;
	*.*.*) ;;
	*) return 1 ;;
	esac
	case $rest in
	- | + | -*+ | +*+) return 1 ;;
	esac
}

version=$(sed -n 's/^version *= *"\(.*\)"[[:space:]]*$/\1/p' herdr-plugin.toml)
[ -n "$version" ] || die "no version in herdr-plugin.toml"
valid_version "$version" || die "the version in herdr-plugin.toml is not a semantic version"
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

max_binary=104857600
max_text=65536

fetch() {
	if [ "$downloader" = curl ]; then
		curl -q --proto '=https' --proto-redir '=https' --tlsv1.2 -fsSL \
			--connect-timeout 15 --max-time 300 --retry 2 --max-filesize "$3" -o "$2" "$1"
	else
		wget --no-config --https-only -q --timeout=30 --tries=3 -O "$2" "$1"
	fi
}

sha256_of() {
	if command -v sha256sum >/dev/null 2>&1; then
		out=$(sha256sum <"$1") || return 1
	else
		out=$(shasum -a 256 <"$1") || return 1
	fi
	out=${out%%[[:space:]]*}
	case $out in
	*[!0-9a-f]*) return 1 ;;
	esac
	[ ${#out} -eq 64 ] || return 1
	printf '%s\n' "$out"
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

downloader=
if command -v curl >/dev/null 2>&1; then
	downloader=curl
elif command -v wget >/dev/null 2>&1; then
	wget_help=$(wget --help 2>&1 || true)
	case $wget_help in
	*[Bb][Uu][Ss][Yy][Bb][Oo][Xx]*)
		build_from_source "wget is BusyBox's, which cannot verify the release download over TLS, and curl is not available"
		;;
	esac
	downloader=wget
else
	build_from_source "neither curl nor wget is available to download the release"
fi

mkdir -p bin
tmp=$(mktemp -d bin/.multiroot.XXXXXX)
head=$(git rev-parse HEAD 2>/dev/null) || head=
if ! fetch "$base/COMMIT" "$tmp/COMMIT" "$max_text" 2>/dev/null; then
	build_from_source "could not download the COMMIT file of release $tag"
fi
released=$(sed -n '1{s/[[:space:]]//g;p;q;}' "$tmp/COMMIT")
case $released in
*[!0-9a-f]* | "") shown=unknown ;;
*) shown=$released ;;
esac
if [ -z "$head" ] || [ "$released" != "$head" ]; then
	build_from_source "release $tag was built from commit $shown, this checkout is ${head:-unknown}"
fi

if ! fetch "$base/$asset" "$tmp/$asset" "$max_binary" 2>/dev/null; then
	build_from_source "could not download $asset from release $tag"
fi
if ! fetch "$base/SHA256SUMS" "$tmp/SHA256SUMS" "$max_text" 2>/dev/null; then
	build_from_source "could not download SHA256SUMS from release $tag"
fi

if ! command -v sha256sum >/dev/null 2>&1 && ! command -v shasum >/dev/null 2>&1; then
	rm -f bin/multiroot
	die "cannot verify $asset: neither sha256sum nor shasum is available; install one and try again"
fi
want=$(sed -n "s/^\([0-9a-f]\{64\}\)[[:space:]]\{1,\}\*\{0,1\}$asset\$/\1/p" "$tmp/SHA256SUMS")
[ -n "$want" ] || refuse "SHA256SUMS of release $tag has no checksum for $asset"
if ! got=$(sha256_of "$tmp/$asset"); then
	rm -f bin/multiroot
	die "could not hash the downloaded $asset; check the checksum tool and try again"
fi
[ "$got" = "$want" ] || refuse "checksum mismatch for $asset of release $tag"

chmod 755 "$tmp/$asset"
mv -f "$tmp/$asset" bin/multiroot
say "installed $asset of release $tag"
