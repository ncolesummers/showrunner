#!/usr/bin/env bash
# Fails when total coverage drops below the floor in .coverage-floor.
set -euo pipefail

profile="${1:-coverage.out}"
floor_file="${2:-.coverage-floor}"

floor="$(tr -d '[:space:]' <"$floor_file")"
total="$(go tool cover -func="$profile" | awk '/^total:/ {sub(/%/, "", $3); print $3}')"

if awk -v t="$total" -v f="$floor" 'BEGIN { exit !(t < f) }'; then
	echo "coverage ${total}% is below the floor of ${floor}%" >&2
	exit 1
fi

echo "coverage ${total}% (floor ${floor}%)"

if awk -v t="$total" -v f="$floor" 'BEGIN { exit !(t >= f + 1) }'; then
	echo "coverage rose: raise ${floor_file} to ${total%.*}"
fi
