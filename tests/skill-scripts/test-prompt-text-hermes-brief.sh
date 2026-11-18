#!/usr/bin/env bash
# Prompt-text check: on Hermes, a super-* run's child gets the engine's spawn brief verbatim as
# its delegate_task goal, command first. Hermes logs a goal cut at about 500 characters, and the
# engine finds the child's unit from the --claim command in that text. Pins phrases in
# hermes-tools.md, which the Hermes bootstrap injects whole.
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
REPO_ROOT="$(cd "$SCRIPT_DIR/../.." && pwd)"
FAILURES=0

pass() { echo "  [PASS] $1"; }
fail() { echo "  [FAIL] $1"; FAILURES=$((FAILURES + 1)); }
assert_has() { if printf '%s\n' "$1" | grep -qF -- "$2"; then pass "$3"; else fail "$3"; echo "    missing: $2"; fi; }
# Joins wrapped lines so a phrase may span a line break.
flat() { tr '\n' ' ' < "$1" | tr -s ' '; }

HERMES=$(flat "$REPO_ROOT/skills/using-superpowers/references/hermes-tools.md")

echo "hermes-brief: hermes-tools.md"
assert_has "$HERMES" "**A super-* run's children.**" "super-* child rule"
assert_has "$HERMES" 'Pass that text verbatim as the `goal`, with its command first' "brief is the goal, verbatim, command first"
assert_has "$HERMES" 'Never paraphrase it' "no paraphrase"
assert_has "$HERMES" 'never put the run'"'"'s rules, context or your own notes before the command' "nothing before the command"
assert_has "$HERMES" 'about the first 500 characters' "states the cut"

if [ "$FAILURES" -ne 0 ]; then echo "test-prompt-text-hermes-brief: $FAILURES failure(s)"; exit 1; fi
echo "test-prompt-text-hermes-brief: all tests passed"
