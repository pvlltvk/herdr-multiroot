#!/bin/sh
# Usage: smoke-install.sh [--allow-go] <ref>
# Installs pvlltvk/herdr-multiroot at <ref> with herdr in an empty HOME and
# XDG tree, the way a new user would, and checks that the installed binary
# reports the manifest's version. Without --allow-go the PATH has no Go, so the
# install must come from the release. MULTIROOT_SMOKE_HERDR names the herdr to
# use (default: herdr on PATH). When <ref> is a release tag (v<semver>), the
# installed version, resolved commit and binary digest are also checked against
# the tag and the release's SHA256SUMS.
set -eu

repo=pvlltvk/herdr-multiroot

die() {
	echo "smoke-install: $*" >&2
	exit 1
}

allow_go=0
if [ "${1:-}" = --allow-go ]; then
	allow_go=1
	shift
fi
[ $# -eq 1 ] || die "usage: smoke-install.sh [--allow-go] <ref>"
ref=$1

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

tag_version=
case $ref in
v*)
	if valid_version "${ref#v}"; then
		tag_version=${ref#v}
	fi
	;;
esac

herdr=${MULTIROOT_SMOKE_HERDR:-$(command -v herdr || true)}
[ -n "$herdr" ] && [ -x "$herdr" ] || die "herdr not found: ${herdr:-not on PATH}; set MULTIROOT_SMOKE_HERDR"
case $herdr in
/*) ;;
*) herdr=$PWD/$herdr ;;
esac

# herdr's socket lives under XDG_CONFIG_HOME and must fit sun_path, which
# rules out the long macOS TMPDIR.
base=${TMPDIR:-/tmp}
[ ${#base} -le 30 ] || base=/tmp
tmp=$(mktemp -d "${base%/}/mrsmoke.XXXXXX")
cleanup() {
	# Go's module cache is read-only, and with --allow-go it lands under $tmp.
	chmod -R u+w "$tmp" 2>/dev/null || true
	rm -rf "$tmp"
}
trap cleanup EXIT
trap 'exit 1' HUP INT TERM

for var in $(env | sed -n 's/^\(HERDR_[A-Za-z0-9_]*\)=.*/\1/p'); do
	unset "$var"
done
for var in $(env | sed -n 's/^\(GIT_[A-Za-z0-9_]*\)=.*/\1/p'); do
	unset "$var"
done

bin=$tmp/bin
mkdir -p "$bin" "$tmp/home"
link() {
	path=$(command -v "$1" || true)
	[ -n "$path" ] || return 1
	ln -s "$path" "$bin/$1"
}
for tool in sh dirname sed mkdir mktemp mv chmod rm cat tr uname env ln; do
	link "$tool" || die "required tool $tool not found"
done
link curl || link wget || die "neither curl nor wget found"
link sha256sum || link shasum || die "neither sha256sum nor shasum found"
ln -s "$herdr" "$bin/herdr"
# A wrapper rather than a symlink, so git finds its helpers wherever it lives.
git=$(command -v git || true)
[ -n "$git" ] || die "git not found"
printf '#!/bin/sh\nexec "%s" "$@"\n' "$git" >"$bin/git"
chmod 755 "$bin/git"
if [ "$allow_go" -eq 1 ]; then
	link go || die "--allow-go given but go not found"
fi

export PATH=$bin
export HOME=$tmp/home
export XDG_CONFIG_HOME=$tmp/config
export XDG_STATE_HOME=$tmp/state
export XDG_DATA_HOME=$tmp/data
export XDG_CACHE_HOME=$tmp/cache
export GIT_TERMINAL_PROMPT=0
export GIT_CONFIG_NOSYSTEM=1
export GIT_CONFIG_GLOBAL=/dev/null

if [ "$allow_go" -eq 0 ] && command -v go >/dev/null 2>&1; then
	die "go is on the restricted PATH"
fi

echo "smoke-install: $("$herdr" --version), installing $ref" >&2
"$herdr" plugin install pvlltvk/herdr-multiroot --ref "$ref" -y </dev/null ||
	die "herdr plugin install failed"

root=$("$herdr" plugin list --plugin multiroot --json </dev/null |
	sed -n 's/.*"plugin_root":"\([^"]*\)".*/\1/p')
[ -n "$root" ] || die "herdr plugin list shows no plugin_root for multiroot"
[ -d "$root" ] || die "plugin_root $root is not a directory"

version=$(sed -n 's/^version *= *"\(.*\)"[[:space:]]*$/\1/p' "$root/herdr-plugin.toml")
[ -n "$version" ] || die "no version in $root/herdr-plugin.toml"
if [ -n "$tag_version" ]; then
	[ "$version" = "$tag_version" ] || die "the installed manifest says version $version, but $ref is version $tag_version"
	version=$tag_version
fi
[ -x "$root/bin/multiroot" ] || die "$root/bin/multiroot is missing or not executable"
got=$("$root/bin/multiroot" --version)
[ "$got" = "multiroot $version" ] || die "$root/bin/multiroot --version printed \"$got\", want \"multiroot $version\""

if [ -n "$tag_version" ]; then
	line=$(git ls-remote "https://github.com/$repo" "refs/tags/$ref^{}" </dev/null) || die "could not look up tag $ref"
	if [ -z "$line" ]; then
		line=$(git ls-remote "https://github.com/$repo" "refs/tags/$ref" </dev/null) || die "could not look up tag $ref"
	fi
	tag_commit=${line%%[[:space:]]*}
	[ -n "$tag_commit" ] || die "tag $ref does not exist in $repo"
	resolved=$("$herdr" plugin list --plugin multiroot --json </dev/null |
		sed -n 's/.*"resolved_commit":"\([^"]*\)".*/\1/p')
	if [ -n "$resolved" ] && [ "$resolved" != "$tag_commit" ]; then
		die "herdr installed commit $resolved, but tag $ref is commit $tag_commit"
	fi
fi

if [ -n "$tag_version" ] && [ "$allow_go" -eq 0 ]; then
	case $(uname -s) in
	Linux) os=linux ;;
	Darwin) os=darwin ;;
	*) die "no release asset for $(uname -s)" ;;
	esac
	case $(uname -m) in
	x86_64 | amd64) arch=amd64 ;;
	aarch64 | arm64) arch=arm64 ;;
	*) die "no release asset for $(uname -m)" ;;
	esac
	asset=multiroot_${os}_$arch
	sums=$tmp/SHA256SUMS
	url=https://github.com/$repo/releases/download/$ref/SHA256SUMS
	if command -v curl >/dev/null 2>&1; then
		curl -q --proto '=https' --proto-redir '=https' --tlsv1.2 -fsSL \
			--connect-timeout 15 --max-time 300 --retry 2 --max-filesize 65536 -o "$sums" "$url" ||
			die "could not download $url"
	else
		case $(wget --help 2>&1 || true) in
		*[Bb][Uu][Ss][Yy][Bb][Oo][Xx]*) die "BusyBox wget cannot verify TLS; install curl" ;;
		esac
		wget --no-config --https-only -q --timeout=30 --tries=3 -O "$sums" "$url" ||
			die "could not download $url"
	fi
	want=$(sed -n "s/^\([0-9a-f]\{64\}\)[[:space:]]\{1,\}\*\{0,1\}$asset\$/\1/p" "$sums")
	[ -n "$want" ] || die "SHA256SUMS of $ref has no checksum for $asset"
	if command -v sha256sum >/dev/null 2>&1; then
		have=$(sha256sum <"$root/bin/multiroot") || die "could not hash $root/bin/multiroot"
	else
		have=$(shasum -a 256 <"$root/bin/multiroot") || die "could not hash $root/bin/multiroot"
	fi
	have=${have%%[[:space:]]*}
	[ "$have" = "$want" ] || die "$root/bin/multiroot has digest $have, but SHA256SUMS of $ref lists $want for $asset"
fi
echo "smoke-install: ok, $got from $root" >&2
