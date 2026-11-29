#!/bin/sh
# Usage: smoke-install.sh [--allow-go] <ref>
# Installs pvlltvk/herdr-multiroot at <ref> with herdr in an empty HOME and
# XDG tree, the way a new user would, and checks that the installed binary
# reports the manifest's version. Without --allow-go the PATH has no Go, so the
# install must come from the release. MULTIROOT_SMOKE_HERDR names the herdr to
# use (default: herdr on PATH).
set -eu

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
	rm -rf "$tmp"
}
trap cleanup EXIT
trap 'exit 1' HUP INT TERM

for var in $(env | sed -n 's/^\(HERDR_[A-Za-z0-9_]*\)=.*/\1/p'); do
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
[ -x "$root/bin/multiroot" ] || die "$root/bin/multiroot is missing or not executable"
got=$("$root/bin/multiroot" --version)
[ "$got" = "multiroot $version" ] || die "$root/bin/multiroot --version printed \"$got\", want \"multiroot $version\""
echo "smoke-install: ok, $got from $root" >&2
