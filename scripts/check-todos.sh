#!/usr/bin/env bash
# Every TODO must name an issue: TODO(#123). FIXME, HACK, and XXX are not allowed.
set -euo pipefail

found="$(grep -rnE --include='*.go' --include='*.ts' --include='*.tsx' \
	'\b(TODO|FIXME|HACK|XXX)\b' cmd internal web 2>/dev/null |
	grep -vE '\bTODO\(#[0-9]+\)' || true)"

if [ -n "$found" ]; then
	echo "untracked debt markers; use TODO(#issue):" >&2
	echo "$found" >&2
	exit 1
fi
