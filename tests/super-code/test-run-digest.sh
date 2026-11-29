#!/usr/bin/env bash
# Tests for skills/super-code/scripts/run-digest and skills/super-code/coordinator-card.md: the
# card/state/all parts, budget trimming, the shared source deadline, and the card's size and contents.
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

# A scripts dir next to a copy of the card, with the real ledger-digest/epic-tree and stubs.
S="$T/sc/scripts"
mkdir -p "$S" "$T/bin" "$T/wt"
cp "$SC/scripts/run-digest" "$SC/scripts/ledger-digest" "$SC/scripts/epic-tree" "$S/"
# The run record's readers beside it, where run-digest finds them (skills/super-auto/scripts).
mkdir -p "$T/super-auto/scripts" && cp "$SC/../super-auto/scripts/run-record.mjs" "$SC/../super-auto/scripts/run-legacy-facts.awk" "$T/super-auto/scripts/"
cp "$SC/coordinator-card.md" "$SC/coordinator-legacy-card.md" "$T/sc/"
CARD="$T/sc/coordinator-card.md"
LEGACY_CARD="$T/sc/coordinator-legacy-card.md"
set_profile() { printf '#!/usr/bin/env bash\n%s\n' "$1" >"$S/run-profile"; }
set_profile 'echo "in-flight: impl:E.2 · 25m"; echo "in-flight: review:E.3 · unknown"'
printf '#!/usr/bin/env bash\ncat "$BD_FIXTURE"\n' >"$T/bin/bd"
chmod +x "$T/bin/bd"
export BD_FIXTURE="$FX/bd-list.json"
export PATH="$T/bin:$PATH"

marker() { # ledger-fixture
  printf 'key: S1\nskill: super-auto\nharness: claude\nrun_md: %s/run.md\nledger: %s/%s\nepic: E\nsession: S1\nworktree: %s\nrunTag: E-20261015T120000\n' "$FX" "$FX" "$1" "$T/wt"
}
run_digest() { # part budget (marker on stdin)
  set +e; out=$(bash "$S/run-digest" --part "$1" --budget "$2" 2>"$T/err"); code=$?; set -e
}
now_ms() { node -e 'console.log(Date.now())'; }

echo "run-digest: card part"
set +e; marker progress.md | bash "$S/run-digest" --part card --budget 9000 >"$T/card.out"; code=$?; set -e
assert_eq "$code" 0 "exits 0"
if cmp -s "$T/card.out" "$LEGACY_CARD"; then pass "card is byte-identical to the legacy card file"; else fail "card differs from the legacy card file"; fi
set +e; marker progress.md | bash "$S/run-digest" --part card --budget 10 >"$T/card.out"; set -e
if cmp -s "$T/card.out" "$LEGACY_CARD"; then pass "card is never cut by a small budget"; else fail "card was cut"; fi

echo "run-digest: state part"
run_digest state 9000 < <(marker progress.md)
assert_eq "$code" 0 "exits 0"
assert_has "$out" "## Run state" "heading"
assert_has "$out" "skill super-auto · epic E · phase code · runTag E-20261015T120000" "header line"
assert_has "$out" "scripts: $S" "scripts dir"
assert_has "$out" "ledger: landed 3 · failed/BLOCKED 1 · pending retry 1 · cancelled 1" "last state per id wins in the counts"
assert_hasp "$out" "ledger tail (last " "ledger tail header"
assert_has "$out" "Task 6 (E.6): complete, commits eee555..fff666" "tail carries ledger-digest lines"
assert_has "$out" "open beads: 3 — E.2, E.3, E.5" "open in-tree beads, not the epic, not closed, not out-of-tree"
assert_has "$out" "in-flight: 2" "in-flight count"
assert_has "$out" "in-flight: impl:E.2 · 25m" "in-flight line verbatim"
assert_has "$out" "in-flight: review:E.3 · age unknown" "trailing unknown becomes age unknown"
assert_lacks "$out" "# ledger-digest:" "digest header is dropped"
assert_lacks "$out" "state dir:" "legacy marker does not invent a workflow pointer"

echo "run-digest: all part"
run_digest all 18000 < <(marker progress.md)
assert_eq "$(printf '%s\n' "$out" | head -n 1)" "$(head -n 1 "$CARD")" "starts with the card's first line"
card_line=$(printf '%s\n' "$out" | grep -nxF "## Run state" | head -n 1 | cut -d: -f1)
last_card_line=$(wc -l <"$LEGACY_CARD" | tr -d ' ')
if [ "$card_line" -gt "$last_card_line" ]; then pass "state comes after the card"; else fail "state is not after the card"; fi
assert_le "$(printf '%s\n' "$out" | wc -c | tr -d ' ')" 18000 "all fits its budget"

echo "run-digest: budgets with a maximal ledger"
set_profile 'i=0; while [ $i -lt 300 ]; do echo "in-flight: impl:E.$i · ${i}m"; i=$((i+1)); done'
export BD_FIXTURE="$FX/bd-list-max.json"
run_digest state 9000 < <(marker progress-max.md)
len=$(printf '%s\n' "$out" | wc -c | tr -d ' ')
assert_le "$len" 9000 "state within 9000"
assert_hasp "$out" "more, see ledger-digest" "dropped in-flight lines are summarised"
assert_has "$out" "in-flight: 300" "in-flight count survives trimming"
run_digest all 18000 < <(marker progress-max.md)
printf '%s\n' "$out" >"$T/all.out"
assert_le "$(wc -c <"$T/all.out" | tr -d ' ')" 18000 "all within 18000"
cardlen=$(wc -c <"$LEGACY_CARD" | tr -d ' ')
if [ "$(head -c "$cardlen" "$T/all.out")" = "$(cat "$LEGACY_CARD")" ]; then pass "all starts with the whole card"; else fail "card was cut inside all"; fi
run_digest state 2000 < <(marker progress-max.md)
assert_le "$(printf '%s\n' "$out" | wc -c | tr -d ' ')" 2000 "state within 2000"
assert_has "$out" "## Run state" "heading survives a small budget"
# bead ids are capped at 40 even with room to spare
set_profile 'true'
run_digest state 30000 < <(marker progress-max.md)
assert_hasp "$out" "open beads: 120 — " "120 open beads counted"
assert_hasp "$out" "+80 more" "ids capped at 40"
set_profile 'echo "in-flight: impl:E.2 · 25m"; echo "in-flight: review:E.3 · unknown"'
export BD_FIXTURE="$FX/bd-list.json"

echo "run-digest: missing fields"
run_digest state 9000 < <(printf 'key: S1\nskill: super-code\nharness: claude\nworktree: %s\n' "$T/wt")
assert_lacks "$out" "ledger:" "incomplete marker is not presumed legacy"
assert_lacks "$out" "state dir:" "incomplete marker does not supply a guessed state dir"
assert_hasp "$out" "phase super-code" "standalone phase"
run_digest state 9000 </dev/null
assert_eq "$out" "Run state: no marker on stdin" "empty stdin"
run_digest all 18000 </dev/null
assert_eq "$(printf '%s\n' "$out" | head -n 1)" "$(head -n 1 "$CARD")" "card still prints for empty stdin"
assert_has "$out" "Run state: no marker on stdin" "state line after the card"

echo "run-digest: a ledger with no Task lines"
printf '# Progress\nDetector: slow\nLaunch: x\nPlan: y\n' >"$T/ledger-launch.md"
: >"$T/ledger-empty.md"
printf '# SDD ledger — plan: x\n' >"$T/ledger-header.md"
for lf in ledger-launch ledger-empty ledger-header; do
  for part in state all; do
    budget=9000; [ "$part" = all ] && budget=18000
    run_digest "$part" "$budget" < <(printf 'key: S1\nskill: super-code\nharness: claude\nledger: %s\nepic: E\nsession: S1\nworktree: %s\n' "$T/$lf.md" "$T/wt")
    assert_eq "$code" 0 "$lf/$part: exits 0"
    assert_has "$out" "## Run state" "$lf/$part: heading prints"
    assert_has "$out" "ledger: landed 0 · failed/BLOCKED 0 · pending retry 0 · cancelled 0" "$lf/$part: zero counts"
    assert_lacks "$out" "ledger tail (last" "$lf/$part: no tail line"
    if [ "$part" = all ]; then
      assert_eq "$(printf '%s\n' "$out" | head -n 1)" "$(head -n 1 "$CARD")" "$lf/all: starts with the card's first line"
    fi
  done
done

echo "run-digest: a failing source degrades only its section"
printf '#!/usr/bin/env bash\nexit 1\n' >"$T/bin/bd"
run_digest state 9000 < <(marker progress.md)
assert_eq "$code" 0 "exits 0"
assert_has "$out" "open beads: unknown" "failing bd"
assert_has "$out" "in-flight: 2" "other sections still print"
set_profile 'echo "in-flight: unknown — cannot read /x: ENOENT"'
printf '#!/usr/bin/env bash\ncat "$BD_FIXTURE"\n' >"$T/bin/bd"
run_digest state 9000 < <(marker progress.md)
assert_has "$out" "in-flight: unknown — cannot read /x: ENOENT" "run-profile unknown line printed as the section"
assert_lacks "$out" "in-flight: 0" "no count line for it"
set_profile 'exit 3'
run_digest state 9000 < <(marker progress.md)
assert_has "$out" "in-flight: unknown" "failing run-profile"
set_profile 'echo "in-flight: impl:E.2 · 25m"; echo "in-flight: review:E.3 · unknown"'

echo "run-digest: slow sources share one deadline"
slow_case() { # label, slow sources (space-separated: ledger bd profile)
  cp "$SC/scripts/ledger-digest" "$S/ledger-digest"
  printf '#!/usr/bin/env bash\ncat "$BD_FIXTURE"\n' >"$T/bin/bd"
  set_profile 'echo "in-flight: impl:E.2 · 25m"; echo "in-flight: review:E.3 · unknown"'
  for s in $2; do
    case "$s" in
      ledger) printf '#!/usr/bin/env bash\nsleep 10\n' >"$S/ledger-digest" ;;
      bd) printf '#!/usr/bin/env bash\nsleep 10\n' >"$T/bin/bd" ;;
      profile) set_profile 'sleep 10' ;;
    esac
  done
  local t0 t1
  t0=$(now_ms)
  run_digest state 9000 < <(marker progress.md)
  t1=$(now_ms)
  local ms=$((t1 - t0))
  assert_le "$ms" 4500 "$1: finished in ${ms} ms"
  case " $2 " in *" ledger "*) assert_has "$out" "ledger: unknown" "$1: ledger unknown" ;; *) assert_hasp "$out" "ledger: landed" "$1: ledger real" ;; esac
  case " $2 " in *" bd "*) assert_has "$out" "open beads: unknown" "$1: beads unknown" ;; *) assert_hasp "$out" "open beads: 3" "$1: beads real" ;; esac
  case " $2 " in *" profile "*) assert_has "$out" "in-flight: unknown" "$1: in-flight unknown" ;; *) assert_has "$out" "in-flight: 2" "$1: in-flight real" ;; esac
}
slow_case "one slow source" "bd"
slow_case "two slow sources" "ledger profile"
slow_case "three slow sources" "ledger bd profile"
cp "$SC/scripts/ledger-digest" "$S/ledger-digest"

echo "run-digest: explicit ledger source availability"
printf '#!/usr/bin/env bash\ncat "$BD_FIXTURE"\n' >"$T/bin/bd"
set_profile 'echo "in-flight: impl:E.2 · 25m"'
for status in missing unreadable; do
  printf '#!/usr/bin/env bash\necho "# ledger-status: %s"\n' "$status" >"$S/ledger-digest"
  run_digest state 9000 < <(marker progress.md)
  assert_has "$out" "ledger: unknown — $status" "$status is retained independently from other sources"
  assert_lacks "$out" "ledger: landed 0" "$status never supplies zero totals"
  assert_has "$out" "open beads: 3 — E.2, E.3, E.5" "$status preserves available tracker facts"
done
printf '#!/usr/bin/env bash\necho "# ledger-digest: 3 of 4 lines"\necho "Task 1 (E.1): complete"\n' >"$S/ledger-digest"
run_digest state 9000 < <(marker progress.md)
assert_has "$out" "ledger: unknown — invalid transport" "truncated transport never supplies partial authoritative totals"
cp "$SC/scripts/ledger-digest" "$S/ledger-digest"

echo "run-digest: a ledger that keeps progress records"
# The writer beside run-digest summarises a records ledger; a view-only ledger still reads through
# ledger-digest (the sections above run with the writer absent; these with it present).
cp "$SC/scripts/progress-ledger.mjs" "$SC/scripts/progress-kinds.mjs" "$SC/scripts/format-marker.mjs" "$SC/scripts/vocabulary.json" "$S/"
REC="$T/rec/.superpowers/sdd/E-plan"
mkdir -p "$REC"
WRITER="$S/progress-ledger.mjs" LEDGER="$REC/progress.md" node --input-type=module -e '
  const L = await import(process.env.WRITER);
  const range = { base: "a".repeat(40), head: "b".repeat(40) };
  const e = (n, task, form, f = {}) => ({ v: 1, kind: "entry", task, ordinal: n, form, ...f });
  const m = task => ({ v: 1, kind: "merge-line", task, rebaseConflictFiles: [], seam: "none", check: "pass" });
  L.appendRecords(process.env.LEDGER, L.markerOf(process.env.LEDGER), "E-plan.md", [
    { v: 1, kind: "text", text: "Context: preflight" },
    m("E.1"), e(1, "E.1", "merged", { range }), e(2, "E.2", "landed", { range }), e(3, "E.3", "pending-retry", { cause: "flaky", detail: "d" }),
    e(4, "E.4", "blocked", { detail: "on thing" }), e(5, "E.5", "cancelled", { parent: "E.4", reason: "superseded" }),
    e(6, "E.6", "pending-retry", { detail: "d" }), m("E.6"), e(6, "E.6", "merged", { range, fixPass: true }),
    { v: 1, kind: "metrics", aspect: "merges", merges: 2, mergeFailed: 0, rebaseConflicts: 0, seamReviews: 0, seamFixed: 0, checkFails: 0, checkFixed: 0 },
  ]);
'
rmarker() { printf 'key: S1\nskill: super-auto\nharness: claude\nrun_md: %s/run.md\nledger: %s\nepic: E\nsession: S1\nworktree: %s\nrunTag: E-20261015T120000\n' "$FX" "$REC/progress.md" "$T/wt"; }
run_digest state 9000 < <(rmarker)
assert_eq "$code" 0 "exits 0"
assert_has "$out" "ledger: landed 3 · failed/BLOCKED 1 · pending retry 1 · cancelled 1" "the counts come from the records, last state per task"
assert_has "$out" "ledger tail (last 9 of the progress records):" "the tail is the records the coordinator acts on"
assert_has "$out" "Task 6 (E.6): complete (commits aaaaaaa..bbbbbbb, fix pass)" "tail lines are the view's lines"
assert_lacks "$out" "Metrics:" "a line no reader acts on is not in the tail"
assert_lacks "$out" "# ledger-summary:" "the summary header is dropped"
run_digest state 9000 < <(marker progress.md)
assert_has "$out" "ledger: landed 3 · failed/BLOCKED 1 · pending retry 1 · cancelled 1" "a view-only ledger still reads through ledger-digest with the writer present"
assert_hasp "$out" "ledger tail (last " "and keeps its tail"
rm -f "$REC/progress.jsonl"
run_digest state 9000 < <(rmarker)
assert_has "$out" "ledger: unknown — records-missing" "a marked ledger without its records is unknown, never its view"
rm -f "$S/progress-ledger.mjs" "$S/progress-kinds.mjs" "$S/format-marker.mjs" "$S/vocabulary.json"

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
echo "compaction hooks: distinguish old engine and legacy markers"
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
  assert_lacks "$out" "ledger:" "$entry keeps engine recovery separate from legacy state"
done
old_register --skill super-auto --session S5 --run-md "$FX/run.md"
old_register --skill super-code --session S6 --ledger "$FX/progress.md"
for entry in 'session-start-runblock card' 'session-start-codex'; do
  read -r -a hook <<<"$entry"
  out=$(hook_state S4 "$T/wt" "${hook[@]}")
  assert_hasp "$out" "wf next" "$entry gives the old engine marker its engine card"
  assert_lacks "$out" "coordinator-subagents.md" "$entry omits legacy instructions for the old engine marker"
  for sid in S5 S6; do
    out=$(hook_state "$sid" "$T/wt" "${hook[@]}")
    assert_hasp "$out" "coordinator-subagents.md" "$entry gives $sid the legacy recovery card"
    assert_lacks "$out" "wf next" "$entry gives $sid instructions for its own driver"
  done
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
marker_store="$T/markers"
old_register --skill super-code --session S7 --worktree "$workspace" --ledger "$FX/progress.md"
out=$(hook_state S3 "$workspace" session-start-runblock state)
assert_has "$out" "run: active-run" "Claude prefers its own fallback over another session's legacy cwd match"
env -u CLAUDE_CODE_SESSION_ID -u CODEX_THREAD_ID XDG_STATE_HOME="$marker_store" \
  bash "$marker_script" clear --session S3 --worktree "$workspace" >/dev/null
assert_eq "$(hook_state S3 "$workspace" session-start-codex)" "" "clear removes the workspace fallback"

echo
if [ "$FAILURES" -gt 0 ]; then echo "run-digest: $FAILURES failure(s)"; exit 1; fi
echo "run-digest: all tests passed"
