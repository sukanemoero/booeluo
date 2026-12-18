#!/bin/sh
# Run from the repository root with the build's Go environment and module cache.
set -eu
export LC_ALL=C
target=${1:?expected a Go command package}
out=${2:?expected a new output directory}
umask 022
mkdir -p "$(dirname "$out")"
mkdir "$out"
out=$(cd "$out" && pwd)
cp LICENSE THIRD_PARTY_NOTICES.md "$out/"
root=$(go env GOROOT)
mkdir -p "$out/go"
cp "$root/LICENSE" "$out/go/LICENSE"
go env GOVERSION > "$out/go/version.txt"
if [ -f "$root/PATENTS" ]; then cp "$root/PATENTS" "$out/go/"; fi

# The Debian build stages provide GNU find and cp. Preserve nested notices
# with identical filenames and avoid following symlinks into unrelated files.
collect() (
    dest=$2
    mkdir -p "$dest"
    cd "$1"
    find . -type f \( -iname 'license*' -o -iname 'licence*' -o \
        -iname 'notice*' -o -iname 'copying*' -o -iname 'patents' -o \
        -iname 'copyright*' \) ! -name '*.go' -exec cp --parents -t "$dest" -- {} +
)
if [ -d "$root/src/vendor" ]; then
    collect "$root/src/vendor" "$out/go/vendor"
fi

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
go list -mod=readonly -deps -f '{{with .Module}}{{if not .Main}}{{.Path}} {{.Version}} {{.Dir}}{{end}}{{end}}' \
    "$target" > "$tmp/packages"
sort -u "$tmp/packages" > "$tmp/modules"
: > "$out/go/modules.txt"
while read -r name version dir; do
    [ -n "$name" ] || continue
    if [ -z "$version" ] || [ ! -d "$dir" ]; then
        echo "Cannot identify the source of $name for $target" >&2
        exit 1
    fi
    dest="$out/go/$name@$version"
    collect "$dir" "$dest"
    if ! find "$dest" -type f -size +0c \( -iname 'license*' -o -iname 'licence*' -o -iname 'copying*' \) | grep -q .; then
        echo "Missing license for $name@$version" >&2
        exit 1
    fi
    printf '%s@%s\n' "$name" "$version" >> "$out/go/modules.txt"
done < "$tmp/modules"

if [ "$target" = ./cmd/api ]; then
    mkdir -p "$out/swagger-ui"
    for file in LICENSE NOTICE swagger-ui-bundle.js.LICENSE.txt UPSTREAM.md; do
        test -s "internal/modules/api/swagger/$file"
        cp "internal/modules/api/swagger/$file" "$out/swagger-ui/"
    done
fi
chmod -R a+rX "$out"
