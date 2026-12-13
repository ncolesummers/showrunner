#!/usr/bin/env bash
# Fails when the generated query code in a directory differs from what sqlc
# generates from its SQL. Prints one line per file: changed, missing, or stale.
# It regenerates into an empty directory and compares, because sqlc diff does
# not see a .sql.go file whose query file was deleted. See ADR 9.
# Usage: check-sqlc-drift.sh [dir], where dir holds sqlc.yaml.
set -euo pipefail

dir="${1:-.}"
if [ ! -f "$dir/sqlc.yaml" ]; then
	echo "sqlc: no sqlc.yaml in $dir, nothing to check"
	exit 0
fi

tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT

# Files under dir with the given suffix, sorted. A nested testdata directory
# holds fixtures with a sqlc.yaml of their own, and bin holds tools.
list() {
	(cd "$1" && find . \( -path './.git' -o -path './bin' -o -path '*/node_modules' -o -path './*/testdata' \) -prune \
		-o -type f -name "$2" -print | sed 's|^\./||' | LC_ALL=C sort)
}

# Copy the inputs, which are sqlc.yaml and every SQL file, then generate.
cp "$dir/sqlc.yaml" "$tmp/"
list "$dir" '*.sql' | while IFS= read -r f; do
	mkdir -p "$tmp/$(dirname "$f")"
	cp "$dir/$f" "$tmp/$f"
done
(cd "$tmp" && sqlc generate >&2)

status=0
while IFS= read -r f; do
	if [ ! -f "$dir/$f" ]; then
		echo "missing $f"
	elif [ ! -f "$tmp/$f" ]; then
		echo "stale $f"
	elif ! cmp -s "$dir/$f" "$tmp/$f"; then
		echo "changed $f"
	else
		continue
	fi
	status=1
done < <({ list "$dir" '*.sql.go'; list "$tmp" '*.sql.go'; } | LC_ALL=C sort -u)

if [ "$status" -ne 0 ]; then
	echo "generated query code differs from its SQL: run make sqlc-gen" >&2
fi
exit "$status"
