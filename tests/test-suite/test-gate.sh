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

# The runner: suites run beside each other but report in SUITES order, and a red suite
# ends the gate as soon as it finishes, signalling every suite still running. A suite that
# waits on another's file passes only if both run at once; every wait has a deadline.
await_file() { timeout --foreground 10 bash -c 'until [ -e "$1" ]; do sleep 0.02; done' _ "$1"; }
export -f await_file
runner() {
  ( SUITES=("$@"); NEEDS=(); TOLERATED=(); SUMMARY=(); main ) >"$T/runner-out" 2>&1
}
export T
runner "go|await_file $T/second-ran && echo go-log" "second|touch $T/second-ran; echo second-log" "third|echo third-log"
rc=$?
order=$(grep -E '^(go-log|second-log|third-log|suite |test-suite:)' "$T/runner-out" | sed -E 's/ \([0-9]+s\)$//' | tr '\n' ' ')
if [ "$rc" = 0 ] && [ "$order" = "go-log suite go: pass second-log suite second: pass third-log suite third: pass test-suite: 3 suites passed, 0 skipped, 0 known-failing checks tolerated " ]; then
  pass "suites run beside the go suite and report in SUITES order"
else fail "suites run beside the go suite and report in SUITES order (rc $rc: $order)"; cat "$T/runner-out"; fi

runner "go|echo \$\$ >$T/survivor.pid; await_file $T/never; echo survived >$T/survived" "red|exit 3" "after|echo after-log"
rc=$?
pid=$(cat "$T/survivor.pid" 2>/dev/null)
if [ "$rc" = 1 ] && grep -q '^suite go: STOPPED' "$T/runner-out" && grep -q '^suite red: FAIL' "$T/runner-out" && ! grep -q 'after-log\|suite after:' "$T/runner-out" &&
  [ -n "$pid" ] && timeout --foreground 5 bash -c 'while kill -0 "$1" 2>/dev/null; do sleep 0.02; done' _ "$pid" && [ ! -e "$T/survived" ]; then
  pass "a red suite ends the gate at once and signals the suites still running"
else fail "a red suite ends the gate at once and signals the suites still running (rc $rc)"; cat "$T/runner-out"; fi

# A campaign must never enter the default gate, but opt-in must register it once.
mutation_count() {
  env "$@" bash -c 'source "$1"; printf "%s\n" "${SUITES[@]}"' _ "$REPO_ROOT/scripts/test-suite" |
    awk -F '|' '$1 == "checker-mutation" { n++ } END { print n+0 }'
}
for choice in unset 0 1; do
  args=("TEST_SUITE_CHECKER_MUTATION=$choice")
  want=0
  if [ "$choice" = unset ]; then args=(-u TEST_SUITE_CHECKER_MUTATION); fi
  if [ "$choice" = 1 ]; then want=1; fi
  got=$(mutation_count "${args[@]}")
  if [ "$got" = "$want" ]; then pass "mutation selection $choice ($want campaign)";
  else fail "mutation selection $choice (want $want, got $got)"; fi
done

# The real wrapper links the engine checkout and forwards quoted paths. Replace
# only the expensive campaign boundary; the fixture records the calls it receives.
if [ ! -f "$REPO_ROOT/scripts/checker-mutation" ]; then
  fail "mutation campaign wrapper exists"
else
  fork="$T/fork with spaces"
  engine="$T/engine with spaces/docs/proposals/go-api"
  driver="$T/engine with spaces/scripts/checker-mutation"
  calls="$T/mutation-calls.jsonl"
  mkdir -p "$fork/scripts" "$fork/go/scripts" "$engine" "$driver"
  cp "$REPO_ROOT/scripts/checker-mutation" "$fork/scripts/checker-mutation"
  echo 'module engine' >"$engine/go.mod"
  cat >"$driver/campaign.py" <<'DRIVER'
import json, os, sys
from pathlib import Path
stage = Path(__file__).stem
args = dict(zip(sys.argv[1::2], sys.argv[2::2]))
with open(os.environ['MUTATION_CALLS'], 'a') as out:
    out.write(json.dumps({'stage': stage, 'args': args}) + '\n')
if os.environ.get('MUTATION_FAIL') == stage:
    sys.exit(23 if stage == 'campaign' else 24)
out = Path(args['--out'])
out.mkdir(parents=True, exist_ok=True)
if stage == 'campaign':
    (out / 'fixture-result').write_text('completed')
else:
    assert (Path(args['--input']) / 'fixture-result').is_file()
    (out / 'report.md').write_text('fixture report')
DRIVER
  cp "$driver/campaign.py" "$driver/summarize.py"
  (cd "$T" && env SUPER_WORKFLOW_ENGINE="$engine" MUTATION_CALLS="$calls" bash "$fork/scripts/checker-mutation") >"$T/mutation-output" 2>&1
  rc=$?
  if [ "$rc" = 0 ] && python3 - "$calls" "$fork" "$engine" <<'CHECK'
import json, sys
from pathlib import Path
calls = [json.loads(line) for line in Path(sys.argv[1]).read_text().splitlines()]
assert [call['stage'] for call in calls] == ['campaign', 'summarize']
args = calls[0]['args']
assert args['--engine'] == sys.argv[3]
assert args['--fork'] == sys.argv[2] + '/go'
assert args['--only'] == '^super'
out = Path(args['--out'])
assert out.parent == Path(sys.argv[2]) / 'evidence'
assert calls[1]['args'] == {'--input': str(out), '--out': str(out / 'report')}
assert (out / 'report/report.md').is_file()
assert not (Path(sys.argv[2]) / 'go/go.work').exists()
CHECK
  then pass "mutation wrapper uses linked engine, fork-only selection and durable report";
  else fail "mutation wrapper uses linked engine, fork-only selection and durable report"; cat "$T/mutation-output"; fi

  : >"$calls"
  echo 'go 1.26' >"$fork/go/go.work"
  env SUPER_WORKFLOW_ENGINE="$engine" MUTATION_CALLS="$calls" bash "$fork/scripts/checker-mutation" >"$T/mutation-output" 2>&1
  rc=$?
  if [ "$rc" = 2 ] && [ ! -s "$calls" ] && [ "$(cat "$fork/go/go.work")" = 'go 1.26' ]; then
    pass "mutation wrapper never replaces a developer's go.work"
  else fail "mutation wrapper never replaces a developer's go.work"; fi
  rm -f "$fork/go/go.work"

  for stage in campaign summarize; do
    : >"$calls"
    env SUPER_WORKFLOW_ENGINE="$engine" MUTATION_CALLS="$calls" MUTATION_FAIL="$stage" bash "$fork/scripts/checker-mutation" >"$T/mutation-output" 2>&1
    rc=$?
    want=23
    count=1
    if [ "$stage" = summarize ]; then want=24; count=2; fi
    if [ "$rc" = "$want" ] && [ "$(wc -l <"$calls")" -eq "$count" ]; then
      pass "mutation $stage failure propagates without later stages"
    else fail "mutation $stage failure propagates without later stages"; fi
  done
fi

echo
if [ "$FAILURES" -eq 0 ]; then
  echo "All test-suite gate tests passed"
else
  echo "$FAILURES failure(s)"
  exit 1
fi
