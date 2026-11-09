#!/usr/bin/env bash
# Tests for scripts/test-suite's verdict: the gate reports green only over a suite
# that ran to completion.
set -uo pipefail

REPO_ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
T=$(mktemp -d)
trap 'rm -rf "$T"' EXIT
FAILURES=0

pass() { echo "  [PASS] $1"; }
fail() { echo "  [FAIL] $1"; FAILURES=$((FAILURES + 1)); }

# shellcheck source=../../scripts/test-suite
source "$REPO_ROOT/scripts/test-suite"
TOLERATED=('fake|false|known check')
SUMMARY=('fake|^([0-9]+) failure\(s\)$')

# expect <pass|red> <label> <suite> <rc> : the log is read from $T/log.
expect() {
  local want=$1 label=$2 suite=$3 rc=$4 got
  if verdict "$suite" "$rc" "$T/log" >/dev/null; then got=pass; else got=red; fi
  if [ "$got" = "$want" ]; then pass "$label"; else fail "$label (want $want, got $got)"; fi
}

printf '  [FAIL] known check\n1 failure(s)\n' >"$T/log"
expect pass "one tolerated [FAIL] then its summary line passes" fake 1

printf '  [FAIL] known check\nboom: aborted\n' >"$T/log"
expect red "one tolerated [FAIL] then an abort with no summary line is red" fake 1

printf '  [FAIL] known check\n2 failure(s)\n' >"$T/log"
expect red "a summary count above the tolerated [FAIL] lines is red" fake 1

printf '  [FAIL] known check\n1 failure(s)\nTraceback: late crash\n' >"$T/log"
expect red "a summary line followed by a stack trace is red" fake 1

printf '  [FAIL] a real defect\n1 failure(s)\n' >"$T/log"
expect red "a non-tolerated [FAIL] is red" fake 1

printf 'died before any check\n' >"$T/log"
expect red "a non-zero exit with no [FAIL] and no summary is red" fake 1

printf 'all fine\n' >"$T/log"
expect pass "rc 0 passes" fake 0

printf '  [FAIL] known check\n1 failure(s)\n' >"$T/log"
TOLERATED=('fake-nosummary|false|known check')
expect red "a TOLERATED suite with no SUMMARY row is red on non-zero exit" fake-nosummary 1
TOLERATED=('fake|false|known check')

# A real process: one tolerated [FAIL] printed, then an abort.
bash -c 'echo "  [FAIL] known check"; false' 2>&1 | tee "$T/log" >/dev/null
rc=${PIPESTATUS[0]}
expect red "a real subprocess that prints one tolerated [FAIL] then aborts is red" fake "$rc"

echo
if [ "$FAILURES" -eq 0 ]; then
  echo "All test-suite gate tests passed"
else
  echo "$FAILURES failure(s)"
  exit 1
fi
