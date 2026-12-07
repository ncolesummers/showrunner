#!/usr/bin/env bash
# Pull request checks: size, description, and gate changes.
# Run from a checkout that contains both commits.
# Env: BASE_SHA, HEAD_SHA, PR_BODY, PR_LABELS (comma-separated).
set -euo pipefail

: "${BASE_SHA:?}" "${HEAD_SHA:?}"
PR_BODY="${PR_BODY:-}"
PR_LABELS="${PR_LABELS:-}"

SOFT_CAP=400
HARD_CAP=800
MAX_WORDS=200

status=0
out="${GITHUB_OUTPUT:-/dev/null}"
range="${BASE_SHA}...${HEAD_SHA}"

note() { echo "::notice::$*"; }
warn() { echo "::warning::$*"; }
error() {
	echo "::error::$*"
	status=1
}

# Size. Tests, generated code, and lockfiles do not count. A Go file is
# generated when a line before its package clause is Go's
# "// Code generated ... DO NOT EDIT." comment, in the head commit or, for a
# deleted file, the base. Renames count as a delete and an add.
export EXCLUDED='(^|/)(go\.sum|package-lock\.json|pnpm-lock\.yaml)$|_test\.go$|\.sql\.go$|_gen\.go$|\.pb\.go$|(^|/)testdata/|\.test\.tsx?$|\.snap$'
header() { git show "$1" 2>/dev/null | sed '/^package /q' || true; }
generated=""
while IFS= read -r f; do
	head_of="$(header "${HEAD_SHA}:${f}")"
	[ -n "$head_of" ] || head_of="$(header "${BASE_SHA}:${f}")"
	if grep -qE '^// Code generated .* DO NOT EDIT\.$' <<<"$head_of"; then
		generated+="${f}"$'\n'
	fi
done < <(git diff --name-only --no-renames "$range" -- '*.go')
export GENERATED="$generated"
lines="$(git diff --numstat --no-renames "$range" |
	awk -F'\t' 'BEGIN { split(ENVIRON["GENERATED"], g, "\n"); for (i in g) gen[g[i]] = 1 }
		$3 !~ ENVIRON["EXCLUDED"] && !($3 in gen) && $1 != "-" { n += $1 + $2 } END { print n + 0 }')"

if [ "$lines" -gt "$HARD_CAP" ] && [[ ",${PR_LABELS}," != *",large-ok,"* ]]; then
	error "This PR changes ${lines} lines (limit ${HARD_CAP}). Split it, or add the large-ok label."
elif [ "$lines" -gt "$SOFT_CAP" ]; then
	warn "This PR changes ${lines} lines. Aim for under ${SOFT_CAP}."
else
	note "PR size: ${lines} lines."
fi

# Description. HTML comments and the Evidence section do not count.
body="$(printf '%s\n' "$PR_BODY" | tr -d '\r' | perl -0pe 's/<!--.*?-->//gs' | sed '/^## Evidence/,$d')"

empty="$(awk '/^## / { h = $2; seen[h] = 1; next } { n[h] += NF } END { for (h in seen) if (!n[h]) print h }' <<<"$body")"
for section in What Why Verify Rollback; do
	if ! grep -qE "^## ${section}\b" <<<"$body"; then
		error "The PR description is missing the '## ${section}' section."
	elif grep -qx "$section" <<<"$empty"; then
		error "The '## ${section}' section is empty."
	fi
done

words="$(grep -vE '^## ' <<<"$body" | wc -w | tr -d ' ' || true)"
if [ "$words" -gt "$MAX_WORDS" ]; then
	error "The PR description is ${words} words (limit ${MAX_WORDS} outside Evidence)."
fi
if grep -q '—' <<<"$PR_BODY"; then
	error "The PR description contains an em dash."
fi

# Gates. These are flagged for the owner, not failed.
gate_paths='^(\.github/|\.claude/|\.vale/|scripts/|(REVIEW|AGENTS|CLAUDE|DESIGN)\.md$|\.golangci\.yml$|lefthook\.yml$|Makefile$|\.coverage-floor$|\.vale\.ini$)'
gate_files="$(git diff --name-only "$range" | grep -E "$gate_paths" || true)"
silenced="$(git diff -U0 "$range" -- '*.go' | grep -E '^\+[^+]' |
	grep -cE '\.Skip(f|Now)?\(|//[[:space:]]*nolint' || true)"

gates_changed=false
if [ -n "$gate_files" ]; then
	gates_changed=true
	warn "Gate files changed: $(tr '\n' ' ' <<<"$gate_files")"
fi
if [ "$silenced" -gt 0 ]; then
	gates_changed=true
	warn "${silenced} added line(s) skip a test or silence a linter."
fi
echo "gates_changed=${gates_changed}" >>"$out"

exit "$status"
