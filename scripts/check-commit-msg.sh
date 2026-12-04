#!/usr/bin/env bash
# Checks a commit message against the writing rules in AGENTS.md.
set -euo pipefail

file="${1:?usage: check-commit-msg.sh <commit-msg-file>}"
message="$(sed '/^#/d' "$file")"
subject="$(head -n 1 <<<"$message")"

fail() {
	{
		echo "commit message: $1"
		echo "  got:  $subject"
		echo "  want: <area>: <lowercase imperative summary>, 72 characters at most, no trailing period"
		echo "  e.g.  loot: award box on floor clear"
	} >&2
	exit 1
}

case "$subject" in
Merge\ * | Revert\ * | fixup!\ * | squash!\ * | amend!\ *) exit 0 ;;
esac

[ -n "$subject" ] || fail "empty subject"
[ "${#subject}" -le 72 ] || fail "subject is ${#subject} characters"

format='^[a-z0-9][a-z0-9/_.-]*(, [a-z0-9][a-z0-9/_.-]*)*: [a-z0-9]'
[[ "$subject" =~ $format ]] || fail "subject does not match the format"
[[ "$subject" != *. ]] || fail "subject ends with a period"

second="$(sed -n '2p' <<<"$message")"
[ -z "$second" ] || fail "the second line must be blank"

if grep -q '—' <<<"$message"; then
	fail "message contains an em dash"
fi
