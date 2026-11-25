#!/usr/bin/env bash
# Tests for amend-check's `supersedes:` rules: what rejects, and what warns and passes. The filing sequence itself (reopen, dedupe, supersede, sweep
# edges) is covered by go/superauto/redesign.go and go/superauto/amend_file_beads_test.go.
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
REPO_ROOT="$(cd "$SCRIPT_DIR/../.." && pwd)"
S="$REPO_ROOT/skills/super-design/scripts"
F="$SCRIPT_DIR/fixtures/redesign-cycle-filing"
FAILURES=0
TMPROOT="$(mktemp -d)"
trap 'rm -rf "$TMPROOT"' EXIT

pass() { echo "  [PASS] $1"; }
fail() { echo "  [FAIL] $1"; FAILURES=$((FAILURES + 1)); }

assert_eq() {
  if [ "$1" = "$2" ]; then pass "$3"; else
    fail "$3"
    echo "    expected:"; printf '%s\n' "$2" | sed 's/^/      /'
    echo "    got:";      printf '%s\n' "$1" | sed 's/^/      /'
  fi
}

assert_has() {
  if printf '%s\n' "$1" | grep -qF -- "$2"; then pass "$3"; else
    fail "$3"
    echo "    expected a line containing: $2"
    echo "    got:"; printf '%s\n' "$1" | sed 's/^/      /'
  fi
}

# case_run NAME LOOP RECORD [extra amend-check args...]: sets $out (stdout+stderr) and $code.
case_run() {
  local name=$1 loop=$2 record=$3; shift 3
  local d="$TMPROOT/$name"
  mkdir -p "$d/docs"
  git -C "$d" init -q
  git -C "$d" config user.email t@example.com
  git -C "$d" config user.name t
  cp "$F/spec-base.md" "$d/docs/spec.md"
  git -C "$d" add -A
  git -C "$d" commit -q -m base
  cp "$F/spec-edit-ok.md" "$d/docs/spec.md"
  set +e
  out=$(cd "$d" && bash "$S/amend-check" --loop "$loop" --amend "$F/$record" --ledger "$F/ledger.md" "$@" --specs docs/spec.md 2>&1)
  code=$?
  set -e
}

echo "amend-check: supersedes:"
case_run sd design amend-design-ok.md
assert_eq "$out" "ok" "design record with supersedes: passes"
assert_eq "$code" 0 "design ok exit 0"

case_run sb design amend-design-bad-title.md
assert_eq "$code" 3 "supersedes: naming no work: title: exit 3"
assert_has "$out" "reject: supersedes: no work: line titled: No such title" "bad title named"

case_run sc code amend-design-ok.md
assert_eq "$code" 3 "supersedes: under --loop code: exit 3"
assert_has "$out" "reject: supersedes: code loop supersedes nothing: bd-7" "code loop rejects the first item"

case_run sk code amend-code-ok.md
assert_eq "$out" "ok" "code record without supersedes: passes"

case_run se design amend-design-escaped.md
assert_eq "$out" "ok" "design record with <, &, \" and -> in a work: title passes"

case_run sn design amend-design-no-work.md
assert_eq "$out" "ok" "design record with no work: lines passes"

# r1-sol Amend#1: the record superseded the run's Integration sweep with an ordinary task, which
# left the run with no bead consuming every leaf. The run absorbs it: amend-check warns and passes,
# and the redesign cycle drops the sweep's supersedes line before it files (dropAbsorbedSupersedes).
case_run sw design amend-design-sweep.md --sweeps r1x-8gp.14
assert_eq "$code" 0 "supersedes: removing the only open Integration sweep: exit 0"
assert_has "$out" "warning: supersedes: would leave the epic with no open Integration sweep (r1x-8gp.14), sweep lines ignored: the sweep stays open" "sweep named in a warning"
assert_eq "$(printf '%s\n' "$out" | grep -v '^warning:')" "ok" "the record passes"
case_run sw2 design amend-design-sweep.md --sweeps r1x-8gp.14,r1x-8gp.30
assert_eq "$out" "ok" "another open sweep remains: passes"
case_run so design amend-design-sweep.md --sweeps r1x-8gp.2
assert_eq "$out" "ok" "supersedes: of a bead that is not a sweep passes"
case_run se0 design amend-design-sweep.md --sweeps ''
assert_eq "$out" "ok" "an empty --sweeps (no sweep in the run) passes"

# r1-sol rewind2: a route-back round re-listed beads round 1 had already superseded (.1, .3, .5;
# .2 is still open). Each closed one is a warning naming its replacement and its line is ignored;
# the record passes, and the redesign cycle drops the same lines before it files.
case_run rr design amend-design-reround.md --closed 'r1x-8gp.1>r1x-8gp.17,r1x-8gp.5>r1x-8gp.18,r1x-8gp.3>r1x-8gp.19,r1x-8gp.9'
assert_eq "$code" 0 "supersedes: of beads an earlier round superseded: exit 0"
assert_has "$out" "warning: supersedes: r1x-8gp.1 is already closed (superseded by r1x-8gp.17), line ignored" ".1 named with its replacement"
assert_has "$out" "warning: supersedes: r1x-8gp.3 is already closed (superseded by r1x-8gp.19), line ignored" ".3 named"
assert_has "$out" "warning: supersedes: r1x-8gp.5 is already closed (superseded by r1x-8gp.18), line ignored" ".5 named"
assert_eq "$(printf '%s\n' "$out" | grep -c '^warning:')" 3 "the open .2 is not named"
assert_eq "$(printf '%s\n' "$out" | grep -v '^warning:')" "ok" "the record passes"
case_run rc design amend-design-reround.md --closed 'r1x-8gp.9'
assert_eq "$out" "ok" "closed beads the record does not name: passes"
case_run rk design amend-design-reround.md --closed 'r1x-8gp.2'
assert_has "$out" "warning: supersedes: r1x-8gp.2 is already closed, line ignored" "a closed bead with no supersedes link warns too"
assert_eq "$code" 0 "... and passes"
# A closed sweep line is ignored before the sweep rule counts it.
case_run rs design amend-design-sweep.md --sweeps r1x-8gp.14 --closed r1x-8gp.14
assert_eq "$(printf '%s\n' "$out" | grep -c 'no open Integration sweep')" 0 "an ignored closed line does not count as superseding the sweep"

echo "amend-file-beads: blocked-by titles holding commas (wftest/hostile comma)"
cat > "$TMPROOT/amend-comma.md" <<'REC'
work:
- a,b,,c | produces the thing | src/a | parent: r1 | blocked-by: | covers: k1
- Parse, then render | consumer | src/b | parent: r1 | blocked-by: a,b,,c, Parse | covers: k2
- Parse | other | src/c | parent: r1 | blocked-by: Parse, then render,missing one | covers: k3
REC
out=$(bash "$S/amend-file-beads" --amend "$TMPROOT/amend-comma.md")
assert_eq "$(printf '%s' "$out" | jq -c '[.items[].blockedBy]')" '[[],["a,b,,c","Parse"],["Parse, then render","missing one"]]' "a comma-bearing title is one blocked-by entry; other parts stay entries"

echo
if [ "$FAILURES" -eq 0 ]; then echo "All redesign-cycle-filing tests passed"; else echo "$FAILURES redesign-cycle-filing test(s) failed"; exit 1; fi
