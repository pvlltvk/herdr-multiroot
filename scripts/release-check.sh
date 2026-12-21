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

# In tag mode the files come from the tagged commit, not the work tree, so the
# gate checks what will be released.
commit=
if [ "$check_branch" -eq 1 ]; then
	commit=$(git rev-parse --verify --quiet "refs/tags/$tag^{commit}") ||
		die "tag $tag does not exist (a branch of that name does not count)"
fi

read_file() {
	if [ -n "$commit" ]; then
		git show "$commit:$1" 2>/dev/null
	else
		cat "$1" 2>/dev/null
	fi
}

manifest_file=$(read_file herdr-plugin.toml) || die "herdr-plugin.toml does not exist${commit:+ in tag $tag}"
manifest=$(printf '%s\n' "$manifest_file" | sed -n 's/^version *= *"\(.*\)"[[:space:]]*$/\1/p')
[ -n "$manifest" ] || die "no version in herdr-plugin.toml"
valid_version "$manifest" || die "the version in herdr-plugin.toml is not a semantic version"
root_file=$(read_file cmd/multiroot/root.go) || die "cmd/multiroot/root.go does not exist${commit:+ in tag $tag}"
root=$(printf '%s\n' "$root_file" | sed -n 's/^const version = "\(.*\)"[[:space:]]*$/\1/p')
[ -n "$root" ] || die "no version constant in cmd/multiroot/root.go"

[ "$tag" = "v$manifest" ] || die "tag $tag is not v$manifest, the version in herdr-plugin.toml"
[ "$root" = "$manifest" ] || die "root.go version $root differs from herdr-plugin.toml version $manifest"

log=$(read_file CHANGELOG.md) || die "CHANGELOG.md does not exist${commit:+ in tag $tag}"
pattern=$(printf '%s' "$manifest" | sed 's/[.[\*^$]/\\&/g')
heading="^## \[$pattern\]"
sections=$(printf '%s\n' "$log" | sed -n "/$heading/p" | wc -l)
[ "$sections" -le 1 ] || die "CHANGELOG.md has $sections sections for [$manifest], want one"
body=$(printf '%s\n' "$log" | sed -n "/$heading/,\$p" |
	sed -e 1d -e '/^## \[/,$d' -e '/^\[[^]]*\]: /d' |
	sed '/[^[:space:]]/,$!d')
[ -n "$body" ] || die "CHANGELOG.md has no non-empty section for [$manifest]"

if [ "$check_branch" -eq 1 ]; then
	git merge-base --is-ancestor "$commit" origin/main 2>/dev/null ||
		die "tag $tag is not on origin/main (or tag or origin/main is missing)"
fi

printf '%s\n' "$body" >"$notes_out"
