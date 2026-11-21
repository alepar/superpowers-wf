#!/usr/bin/env bash
# The Codex reference says what Codex refuses with approvals off (a forced rm, by policy, whatever the
# path), what runs instead on the same files (git restore <paths>, git clean on the exact paths, rm
# without -f), that only that form rejection takes the equivalent route, and that a refusal is a blocker
# cause, never a request for user authorization (r4-terra r1x-su0.7). The child prompts carry the
# harness-neutral rule.
set -euo pipefail
SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
ROOT="$(cd "$SCRIPT_DIR/../.." && pwd)"
FAILURES=0
has() { if grep -qF -- "$2" "$ROOT/$1"; then echo "  [PASS] $1: $3"; else echo "  [FAIL] $1: $3 (missing: $2)"; FAILURES=$((FAILURES + 1)); fi; }
lacks() { if grep -qF -- "$2" "$ROOT/$1"; then echo "  [FAIL] $1: $3 (present: $2)"; FAILURES=$((FAILURES + 1)); else echo "  [PASS] $1: $3"; fi; }

R=skills/using-superpowers/references/codex-tools.md
has "$R" "rm -f style commands are not permitted" "names the rejection"
has "$R" "--force" "lists the forced-rm forms"
has "$R" "git restore <paths>" "names the cleanup that runs"
has "$R" "git clean -f -- <paths>" "git clean only on the exact paths"
lacks "$R" "git clean -fd" "no blanket git clean, which deletes unrelated untracked work"
has "$R" "Any other refusal stands" "only the form rejection takes the equivalent route"
has "$R" "blocked by policy" "names the other policy rejection"
has "$R" "never a request for user authorization" "a refusal is no authorization request"

echo
if [ "$FAILURES" -gt 0 ]; then echo "codex-policy-refusal: $FAILURES failure(s)"; exit 1; fi
echo "codex-policy-refusal: all tests passed"
