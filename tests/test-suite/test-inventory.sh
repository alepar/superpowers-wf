#!/usr/bin/env bash
# Every test file under tests/ is run by the gate or excluded with a reason: named as a word of a
# scripts/test-suite SUITES command, or matched by one of its EXCLUDED rows. An EXCLUDED row that
# matches no file, or matches a file a SUITES command also runs, is stale. Tracked and untracked
# (not ignored) files both count, so a new test is caught before it is committed.
set -uo pipefail

REPO_ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
# shellcheck source=../../scripts/test-suite
source "$REPO_ROOT/scripts/test-suite"

failures=0
fail() { echo "  [FAIL] $1"; failures=$((failures + 1)); }

declare -A named=()
for row in "${SUITES[@]}"; do
  read -r -a words <<<"${row#*|}"
  for w in "${words[@]}"; do named[$w]=1; done
done

declare -A used=()
files=0
while IFS= read -r f; do
  case "$f" in *.sh|*.mjs|*.js|*.cjs|*.ts|*.py) ;; *) continue ;; esac
  [ -e "$REPO_ROOT/$f" ] || continue  # deleted in the working tree
  files=$((files + 1))
  excluded=
  for row in ${EXCLUDED[@]+"${EXCLUDED[@]}"}; do
    # shellcheck disable=SC2053 # the row's pattern is a glob on purpose
    if [[ $f == ${row%%|*} ]]; then excluded=$row; used[${row%%|*}]=1; break; fi
  done
  if [ -n "${named[$f]:-}" ] && [ -n "$excluded" ]; then
    fail "$f is run by a SUITES row and also excluded (${excluded#*|}); drop the EXCLUDED row"
  elif [ -z "${named[$f]:-}" ] && [ -z "$excluded" ]; then
    fail "$f is run by no SUITES row and has no EXCLUDED reason"
  fi
done < <(git -C "$REPO_ROOT" ls-files --cached --others --exclude-standard -- tests)

for row in ${EXCLUDED[@]+"${EXCLUDED[@]}"}; do
  [ -n "${used[${row%%|*}]:-}" ] || fail "EXCLUDED row ${row%%|*} matches no test file"
done
for w in "${!named[@]}"; do
  case "$w" in tests/*) [ -e "$REPO_ROOT/$w" ] || fail "SUITES names $w, which does not exist" ;; esac
done

if [ "$failures" -eq 0 ]; then
  echo "test inventory: $files test files, each run by the gate or excluded with a reason"
else
  echo "test inventory: $failures problem(s) in $files test files"
  exit 1
fi
