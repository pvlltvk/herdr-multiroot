#!/bin/sh
# Usage: release-check.sh [--no-branch] <tag> <notes-out>
# Run from the repository root. Refuses a tag that does not match the manifest
# and root.go versions, a missing CHANGELOG section, or (without --no-branch)
# a tagged commit that is not on origin/main. Writes the CHANGELOG section to
# <notes-out>.
set -eu

die() {
	echo "release-check: $*" >&2
	exit 1
}

check_branch=1
if [ "${1:-}" = --no-branch ]; then
	check_branch=0
	shift
fi
[ $# -eq 2 ] || die "usage: release-check.sh [--no-branch] <tag> <notes-out>"
tag=$1
notes_out=$2

manifest=$(sed -n 's/^version *= *"\(.*\)"[[:space:]]*$/\1/p' herdr-plugin.toml)
[ -n "$manifest" ] || die "no version in herdr-plugin.toml"
root=$(sed -n 's/^const version = "\(.*\)"[[:space:]]*$/\1/p' cmd/multiroot/root.go)
[ -n "$root" ] || die "no version constant in cmd/multiroot/root.go"

[ "$tag" = "v$manifest" ] || die "tag $tag is not v$manifest, the version in herdr-plugin.toml"
[ "$root" = "$manifest" ] || die "root.go version $root differs from herdr-plugin.toml version $manifest"

[ -f CHANGELOG.md ] || die "CHANGELOG.md does not exist"
pattern=$(printf '%s' "$manifest" | sed 's/[.[\*^$]/\\&/g')
heading="^## \[$pattern\]"
body=$(sed -n -e "/$heading/,\$ { /$heading/b" -e '/^## \[/q' -e p -e '}' CHANGELOG.md |
	sed -e '/^\[[^]]*\]: /d' -e '/[^[:space:]]/,$!d')
[ -n "$body" ] || die "CHANGELOG.md has no non-empty section for [$manifest]"

if [ "$check_branch" -eq 1 ]; then
	git merge-base --is-ancestor "$tag^{commit}" origin/main 2>/dev/null ||
		die "tag $tag is not on origin/main (or tag or origin/main is missing)"
fi

printf '%s\n' "$body" >"$notes_out"
