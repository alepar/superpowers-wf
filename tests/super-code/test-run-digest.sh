#!/usr/bin/env bash
# Tests for skills/super-code/scripts/run-digest and skills/super-code/coordinator-card.md: the
# card/state/all parts, budget trimming, card size and contents, and compaction hook identity.
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
REPO_ROOT="$(cd "$SCRIPT_DIR/../.." && pwd)"
SC="$REPO_ROOT/skills/super-code"
FX="$SCRIPT_DIR/fixtures/run-digest"
T=$(mktemp -d)
trap 'rm -rf "$T"' EXIT
FAILURES=0

pass() { echo "  [PASS] $1"; }
fail() { echo "  [FAIL] $1"; FAILURES=$((FAILURES + 1)); }
assert_eq() { if [ "$1" = "$2" ]; then pass "$3"; else fail "$3"; echo "    expected: $2"; echo "    got:      $1"; fi; }
assert_has() { if grep -qxF -- "$2" <<<"$1"; then pass "$3"; else fail "$3"; echo "    missing line: $2"; fi; }
assert_hasp() { if grep -qF -- "$2" <<<"$1"; then pass "$3"; else fail "$3"; echo "    missing text: $2"; fi; }
assert_lacks() { if grep -qF -- "$2" <<<"$1"; then fail "$3"; echo "    unexpected: $2"; else pass "$3"; fi; }
assert_le() { if [ "$1" -le "$2" ]; then pass "$3 ($1 <= $2)"; else fail "$3"; echo "    $1 > $2"; fi; }

S="$T/sc/scripts"
mkdir -p "$S" "$T/wt" "$T/ws" "$T/state/runs/r1/records"
cp "$SC/scripts/run-digest" "$S/"
mkdir -p "$T/super-auto/scripts" && cp "$SC/../super-auto/scripts/run-record.mjs" "$SC/../super-auto/scripts/run-legacy-facts.awk" "$T/super-auto/scripts/"
cp "$SC/coordinator-card.md" "$T/sc/"
CARD="$T/sc/coordinator-card.md"
printf 'phase: code\n' >"$T/state/runs/r1/records/run.md"

marker() {
  printf 'key: S1\nskill: super-auto\nharness: claude\nworkspace: %s\nrun_md: %s/state/runs/r1/records/run.md\nepic: E\nsession: S1\nworktree: %s\nrunTag: E-20261015T120000\n' "$T/ws" "$T" "$T/wt"
}
run_digest() { # part budget (marker on stdin)
  set +e; out=$(bash "$S/run-digest" --part "$1" --budget "$2" 2>"$T/err"); code=$?; set -e
}

echo "run-digest: card part"
set +e; marker | bash "$S/run-digest" --part card --budget 9000 >"$T/card.out"; code=$?; set -e
assert_eq "$code" 0 "exits 0"
if cmp -s "$T/card.out" "$CARD"; then pass "card is byte-identical to coordinator-card.md"; else fail "card differs from coordinator-card.md"; fi
set +e; marker | bash "$S/run-digest" --part card --budget 10 >"$T/card.out"; set -e
if cmp -s "$T/card.out" "$CARD"; then pass "card is never cut by a small budget"; else fail "card was cut"; fi

echo "run-digest: state part"
run_digest state 9000 < <(marker)
assert_eq "$code" 0 "exits 0"
assert_has "$out" "## Run state" "heading"
assert_has "$out" "skill super-auto · epic E · phase code · runTag E-20261015T120000" "header line"
assert_has "$out" "workspace: $T/ws" "workspace line"
assert_has "$out" "state dir: $T/state" "state dir line"
assert_has "$out" "run: r1" "run id line"
assert_has "$out" "records: $T/state/runs/r1/records" "records line"

echo "run-digest: all part"
run_digest all 18000 < <(marker)
assert_eq "$(printf '%s\n' "$out" | head -n 1)" "$(head -n 1 "$CARD")" "starts with the card's first line"
card_line=$(printf '%s\n' "$out" | grep -nxF "## Run state" | head -n 1 | cut -d: -f1)
last_card_line=$(wc -l <"$CARD" | tr -d ' ')
if [ "$card_line" -gt "$last_card_line" ]; then pass "state comes after the card"; else fail "state is not after the card"; fi
assert_le "$(printf '%s\n' "$out" | wc -c | tr -d ' ')" 18000 "all fits its budget"

echo "run-digest: budget trimming"
run_digest state 40 < <(marker)
assert_le "$(printf '%s' "$out" | wc -c | tr -d ' ')" 40 "state trimmed to small budget"
assert_has "$out" "## Run state" "heading survives a small budget"

echo "run-digest: missing fields"
run_digest state 9000 < <(printf 'key: S1\nskill: super-code\nharness: claude\nworktree: %s\n' "$T/wt")
assert_lacks "$out" "state dir:" "incomplete marker does not supply a guessed state dir"
assert_hasp "$out" "phase super-code" "standalone phase"
run_digest state 9000 </dev/null
assert_eq "$out" "Run state: no marker on stdin" "empty stdin"
run_digest all 18000 </dev/null
assert_eq "$(printf '%s\n' "$out" | head -n 1)" "$(head -n 1 "$CARD")" "card still prints for empty stdin"
assert_has "$out" "Run state: no marker on stdin" "state line after the card"

echo "run-digest: bad arguments"
set +e; bash "$S/run-digest" --part nope --budget 9000 </dev/null >/dev/null 2>&1; c1=$?
bash "$S/run-digest" --part state </dev/null >/dev/null 2>&1; c2=$?
bash "$S/run-digest" --budget 9000 </dev/null >/dev/null 2>&1; c3=$?
bash "$S/run-digest" --part state --budget abc </dev/null >/dev/null 2>&1; c4=$?
set -e
assert_eq "$c1" 2 "bad --part exits 2"
assert_eq "$c2" 2 "missing --budget exits 2"
assert_eq "$c3" 2 "missing --part exits 2"
assert_eq "$c4" 2 "non-numeric --budget exits 2"

echo "coordinator-card: size and contents"
REAL="$SC/coordinator-card.md"
size=$(wc -c <"$REAL" | tr -d ' ')
assert_le "$size" 1800 "the compact card fits within 1800 bytes"
assert_eq "$(head -n 1 "$REAL")" "# Coordinator card (re-injected after compaction)" "card heading"
card=$(cat "$REAL")
for needle in '## Run state' 'wf next' '--state-dir' '--run-id' "the person's reply" 'finding handling'; do
  assert_hasp "$card" "$needle" "card mentions $needle"
done
for obsolete in 'Legacy coordinator loop' ready-in-tree 'sleep 2700' 'run-state.md'; do
  assert_lacks "$card" "$obsolete" "card omits $obsolete"
done

echo "compaction hooks: exact workflow identity"
marker_script="$SC/scripts/run-marker"
workspace="$T/repo with spaces"
state_dir="$T/custom state"
run_md="$state_dir/runs/active-run/records/run.md"
other_run_md="$state_dir/runs/other-run/records/run.md"
mkdir -p "$workspace" "$(dirname "$run_md")" "$(dirname "$other_run_md")"
printf 'phase: code\n' >"$run_md"
printf 'phase: code\n' >"$other_run_md"
# Mirror top-level registration and the nested Code Launch refresh.
marker_store="$T/markers"
register() {
  env -u CLAUDE_CODE_SESSION_ID -u CODEX_THREAD_ID XDG_STATE_HOME="$marker_store" \
    bash "$marker_script" register --workspace "$workspace" --worktree "$T/wt" "$@" >/dev/null
}
register --skill super-auto --session S1 --run-md "$run_md" --run-tag same-slug
register --skill super-code --session S1 --run-md "$run_md" --run-tag same-slug --epic E
register --skill super-auto --session S2 --run-md "$other_run_md" --run-tag same-slug
hook_state() {
  local session="$1" cwd="$2" script="$3"
  shift 3
  printf '{"session_id":"%s","cwd":"%s","source":"compact"}\n' "$session" "$cwd" |
    env XDG_STATE_HOME="$marker_store" bash "$REPO_ROOT/hooks/$script" "$@" |
    node -e 'const input = require("fs").readFileSync(0, "utf8"); if (input) process.stdout.write(JSON.parse(input).hookSpecificOutput.additionalContext)'
}
for entry in 'session-start-runblock state' 'session-start-codex'; do
  # Split the fixed entry (script name and optional mode), never the workspace paths.
  read -r -a hook <<<"$entry"
  out=$(hook_state S1 "$T/wt" "${hook[@]}")
  assert_has "$out" "workspace: $workspace" "$entry restores the launch workspace"
  assert_has "$out" "state dir: $state_dir" "$entry restores the custom state dir"
  assert_has "$out" "run: active-run" "$entry recovers the registered run ID"
  assert_hasp "$out" "skill super-auto" "$entry preserves parent ownership through nested code"
  assert_lacks "$out" "other-run" "$entry ignores a newer marker in the same worktree"
  assert_eq "$(hook_state S9 "$T/wt" "${hook[@]}")" "" "$entry does not attach another session by cwd"
done
echo "compaction hooks: engine marker without workspace"
old_run_md="$state_dir/runs/old-run/records/run.md"
mkdir -p "$(dirname "$old_run_md")"
printf 'phase: code\n' >"$old_run_md"
old_register() {
  env -u CLAUDE_CODE_SESSION_ID -u CODEX_THREAD_ID XDG_STATE_HOME="$marker_store" \
    bash "$marker_script" register --worktree "$T/wt" "$@" >/dev/null
}
old_register --skill super-auto --session S4 --run-md "$old_run_md" --ledger "$FX/progress.md"
assert_eq "$(hook_state S9 "$T/wt" session-start-runblock state)" "" "Claude does not pick an older engine marker by cwd"
for entry in 'session-start-runblock state' 'session-start-codex'; do
  read -r -a hook <<<"$entry"
  out=$(hook_state S4 "$T/wt" "${hook[@]}")
  assert_has "$out" "state dir: $state_dir" "$entry recovers the old engine state dir"
  assert_has "$out" "run: old-run" "$entry recovers the old engine run ID"
  assert_lacks "$out" "workspace:" "$entry does not guess the old engine workspace"
  assert_lacks "$out" "ledger:" "$entry omits retired legacy ledger output"
done
for entry in 'session-start-runblock card' 'session-start-codex'; do
  read -r -a hook <<<"$entry"
  out=$(hook_state S4 "$T/wt" "${hook[@]}")
  assert_hasp "$out" "wf next" "$entry gives the engine marker its engine card"
done
marker_store="$T/unwritable-marker-store"
: >"$marker_store"
mkdir -p "$workspace/.superpowers"
printf '# existing workspace ignore rules\n' >"$workspace/.superpowers/.gitignore"
cp "$workspace/.superpowers/.gitignore" "$T/workspace.gitignore"
register --skill super-auto --session S3 --run-md "$run_md" --run-tag same-slug
register --skill super-code --session S3 --run-md "$run_md" --run-tag same-slug --epic E
if [ -f "$workspace/.superpowers/state/run-markers/S3" ]; then
  pass "engine fallback lives under the ignored state directory"
else
  fail "engine fallback is missing from the ignored state directory"
fi
if cmp -s "$T/workspace.gitignore" "$workspace/.superpowers/.gitignore"; then
  pass "engine fallback leaves the workspace's ignore file untouched"
else
  fail "engine fallback changed the workspace's ignore file"
fi
out=$(hook_state S3 "$workspace" session-start-codex)
assert_has "$out" "run: active-run" "storage fallback resumes from the original workspace"
assert_hasp "$out" "skill super-auto" "storage fallback preserves the top-level skill"
env -u CLAUDE_CODE_SESSION_ID -u CODEX_THREAD_ID XDG_STATE_HOME="$marker_store" \
  bash "$marker_script" clear --session S3 --worktree "$workspace" >/dev/null
assert_eq "$(hook_state S3 "$workspace" session-start-codex)" "" "clear removes the workspace fallback"

echo
if [ "$FAILURES" -gt 0 ]; then echo "run-digest: $FAILURES failure(s)"; exit 1; fi
echo "run-digest: all tests passed"
