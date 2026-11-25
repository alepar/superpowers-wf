#!/usr/bin/env bash
# Tests for skills/super-design/scripts/: coverage-precheck, requirements-tally,
# coverage-divergence, graph-shape, coverage-inputs. Runs against the fixtures beside this file; no bd tracker needed.
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
REPO_ROOT="$(cd "$SCRIPT_DIR/../.." && pwd)"
S="$REPO_ROOT/skills/super-design/scripts"
F="$SCRIPT_DIR/fixtures"
FAILURES=0

pass() { echo "  [PASS] $1"; }
fail() { echo "  [FAIL] $1"; FAILURES=$((FAILURES + 1)); }

assert_eq() {
  if [ "$1" = "$2" ]; then pass "$3"; else
    fail "$3"
    echo "    expected:"; printf '%s\n' "$2" | sed 's/^/      /'
    echo "    got:";      printf '%s\n' "$1" | sed 's/^/      /'
  fi
}

run() { set +e; out=$("$@" 2>/dev/null); code=$?; set -e; }

echo "coverage-precheck"
if command -v jq >/dev/null 2>&1; then
  run bash "$S/coverage-precheck" --from "$F/tree.json" r "$F/ledger.md"
  assert_eq "$out" "flag-sweep: r.4 sp:frozen-promotion
unstated: r.3 <- r.2
citation: r.1 needs r.2 blocker
citation: r.2 needs r.3 dependent
citation: r.4 needs r.5 unwired
citation: r.4 needs r.99 unknown
citation: r.6.1 needs r.2 blocker
citation: r.7 needs r.2 blocker
summary: flag-sweep 1 · unstated 1 · citations 6 (dependent 1, unwired 1, unknown 1)" \
    "flags minus ledger, unstated edge, citations incl. inherited epic edge and transitive path"
  assert_eq "$code" 0 "exit 0"

  run bash "$S/coverage-precheck" --from "$F/tree.json" r "$F/no-ledger-yet.md"
  assert_eq "$(printf '%s\n' "$out" | grep -c '^flag-sweep:')" 2 "missing ledger excludes nothing"

  # Two flag-sweep entries put a newline in the key list; BSD awk (macOS /usr/bin/awk) rejects that
  # in a -v value, so run the system awk first on PATH when there is one.
  two=$(mktemp)
  { cat "$F/ledger.md"; echo "L2 · r1 · flag-sweep · r.4 · applied — kept"; } > "$two"
  awkdir=$(mktemp -d)
  [ -x /usr/bin/awk ] && ln -s /usr/bin/awk "$awkdir/awk"
  run env PATH="$awkdir:$PATH" bash "$S/coverage-precheck" --from "$F/tree.json" r "$two"
  assert_eq "$code" 0 "two ledger keys: exit 0 under the system awk"
  assert_eq "$(printf '%s\n' "$out" | grep -c '^flag-sweep:' || true)" 0 "two ledger keys: both flags excluded"
  rm -rf "$two" "$awkdir"

  run bash "$S/coverage-precheck" --from "$F/tree.json" nope "$F/ledger.md"
  assert_eq "$code" 2 "unknown root exits 2"
else
  echo "  [SKIP] jq not installed; only the no-jq path is tested"
fi

# No-jq path: a PATH holding only the tools the script needs besides jq.
nojq=$(mktemp -d)
trap 'rm -rf "$nojq"' EXIT
for b in bash awk cat grep; do ln -s "$(command -v "$b")" "$nojq/$b"; done
run env PATH="$nojq" bash "$S/coverage-precheck" --from "$F/tree.json" r "$F/ledger.md"
assert_eq "$code" 4 "no jq exits 4"
case "$out" in JQ_UNAVAILABLE:*) pass "no jq prints a JQ_UNAVAILABLE: instruction" ;;
  *) fail "no jq prints a JQ_UNAVAILABLE: instruction"; echo "    got: $out" ;; esac

run bash "$S/coverage-precheck" r
assert_eq "$code" 2 "missing argument exits 2"

echo "requirements-tally"
run bash "$S/requirements-tally" "$F/canonical.md" "$F/review-1.md" "$F/review-2.md" "$F/review-3.md"
assert_eq "$out" "requirements: 4 · mapped: 4 · unmapped: 3 (R2, R3, R4)
r-new: audit log of rejections
r-new: per-endpoint overrides
no-block: $F/review-3.md" \
  "union by id: mapped by any, unmapped (or unlisted) by any; R-new deduped; blockless review named"
assert_eq "$code" 0 "exit 0"

run bash "$S/requirements-tally" "$F/canonical.md" "$F/review-1.md"
assert_eq "$(printf '%s\n' "$out" | head -1)" "requirements: 4 · mapped: 3 · unmapped: 1 (R2)" "single reviewer"

run bash "$S/requirements-tally" "$F/canonical.md" "$F/missing.md"
assert_eq "$code" 2 "missing review file exits 2"

echo "coverage-divergence"
run bash "$S/coverage-divergence" "$F/findings-r1.md" "$F/findings-r2.md"
assert_eq "$out" "findings: 3 → 5
novel: 3/5 (60%)
widening: yes" "grew and mostly novel (type match is case-insensitive)"

run bash "$S/coverage-divergence" "$F/findings-r2.md" "$F/findings-r1.md"
assert_eq "$(printf '%s\n' "$out" | tail -1)" "widening: no" "shrinking round is not widening"

run bash "$S/coverage-divergence" "$F/findings-r1.md"
assert_eq "$code" 2 "missing argument exits 2"
# wftest/hostile percent/pipe: the definition writes each field percent-encoded (%, the middle
# dot and | as %XX), so a subject holding ` · ` stays one field and the identity compares whole.
dv=$(mktemp -d)
printf '%s\n' 'MISSING · a %C2%B7 b %7C c 100%25 · ev | fix: f' > "$dv/r1"
printf '%s\n' 'MISSING · a %C2%B7 b %7C c 100%25 · ev2 | fix: g' 'MISSING · a %C2%B7 z · ev | fix: f' > "$dv/r2"
run bash "$S/coverage-divergence" "$dv/r1" "$dv/r2"
assert_eq "$out" "findings: 1 → 2
novel: 1/2 (50%)
widening: no" "an encoded subject holding the field separator keeps its identity"
rm -rf "$dv"

echo "graph-shape"
if command -v jq >/dev/null 2>&1; then
  run bash "$S/graph-shape" --from "$F/graph.json" r
  assert_eq "$out" "shape: leaves 8 · depth 5 · width 1.6 · critical path: r.1.1 → r.1.2 → r.2.2 → r.3 → r.9
edge: r.1.2 <- r.1.1 · leaf · critical yes · depth 5→4
edge: r.2 <- r.1 · epic · critical yes · depth 5→3
edge: r.3 <- r.2.2 · leaf · critical yes · depth 5→4
summary: edges 11 · exempt 7 · candidates 3 (critical 3, epic-level 1)" \
    "epic edge waits for the subtree; sweep/contract edges count but are exempt; closed/blocker beads and off-path leaf edges dropped"
  assert_eq "$code" 0 "exit 0"

  cyc=$(mktemp)
  printf '%s' '[{"id":"c","issue_type":"epic","status":"open","labels":["sp:c"]},{"id":"c.1","issue_type":"task","status":"open","parent":"c","dependencies":[{"depends_on_id":"c.2","type":"blocks"}]},{"id":"c.2","issue_type":"task","status":"open","parent":"c","dependencies":[{"depends_on_id":"c.1","type":"blocks"}]}]' > "$cyc"
  run bash "$S/graph-shape" --from "$cyc" c
  assert_eq "$code" 0 "a wait cycle still exits 0"
  assert_eq "$(printf '%s\n' "$out" | head -1)" "shape: leaves 2 · depth 2 · width 1.0 · critical path: c.2 → c.1" "cycle edge ignored"
  rm -f "$cyc"

  split=$(mktemp)
  printf '%s' '[{"id":"s","issue_type":"epic","status":"open","labels":["sp:s"]},{"id":"s.0","issue_type":"task","status":"open","parent":"s","description":"Split file: src/app.rs"},{"id":"s.1","issue_type":"task","status":"open","parent":"s","description":"blocked-by s.0: consumes file split","dependencies":[{"depends_on_id":"s.0","type":"blocks"}]},{"id":"s.2","issue_type":"task","status":"open","parent":"s","description":"blocked-by s.0: consumes file split","dependencies":[{"depends_on_id":"s.0","type":"blocks"}]},{"id":"s.3","issue_type":"task","status":"open","parent":"s","description":"blocked-by s.0: consumes file split","dependencies":[{"depends_on_id":"s.0","type":"blocks"}]},{"id":"s.4","issue_type":"task","status":"open","parent":"s","description":"blocked-by s.1: consumes the router","dependencies":[{"depends_on_id":"s.1","type":"blocks"}]}]' > "$split"
  run bash "$S/graph-shape" --from "$split" s
  assert_eq "$out" "shape: leaves 5 · depth 3 · width 1.7 · critical path: s.0 → s.1 → s.4
edge: s.4 <- s.1 · leaf · critical yes · depth 3→2
summary: edges 4 · exempt 3 · candidates 1 (critical 1, epic-level 0)" "a file-split edge is exempt even on the critical path"
  rm -f "$split"

  run bash "$S/graph-shape" --from "$F/graph.json" nope
  assert_eq "$code" 2 "unknown root exits 2"
fi
run env PATH="$nojq" bash "$S/graph-shape" --from "$F/graph.json" r
assert_eq "$code" 4 "no jq exits 4"
case "$out" in JQ_UNAVAILABLE:*) pass "no jq prints a JQ_UNAVAILABLE: instruction" ;;
  *) fail "no jq prints a JQ_UNAVAILABLE: instruction"; echo "    got: $out" ;; esac

echo "coverage-inputs"
C="$F/cov-specs"
if command -v jq >/dev/null 2>&1; then
  run bash "$S/coverage-inputs" --from "$F/cov-tree.json" q "$C/root.md" "$C/q1.md"
  assert_eq "$out" "## Goals

### q (root)
Enforce a per-tenant request quota and tell callers how much remains.

### q.1 — Quota store
Store each tenant's quota durably.
summary: Persist per-tenant quotas.

## Task tree

\`\`\`text
- q · Per-tenant rate limiter (epic) · Root epic for the limiter. · deps: none
  - q.1 · Quota store (epic) · Persist per-tenant quotas. · deps: none
    - q.1.1 · Quota schema · Define the quota table and its migration. · deps: none
        owns: quota table schema
    - q.1.2 · Quota reads · Read the current quota for a tenant. · deps: q.1.1
        consumes: quota table schema
  - q.2 · Enforcement · Reject over-quota requests with 429. · deps: q.1
      boundary contract: q.3
  - q.10 · Usage endpoint · (no description) · deps: none
\`\`\`" \
    "goal sections only, one line per bead in numeric tree order, declarations kept, blocks deps only"
  assert_eq "$code" 0 "exit 0"
  case "$out" in *"must not reach"*|*"must not appear"*) fail "spec prose and description detail stay out" ;;
    *) pass "spec prose and description detail stay out" ;; esac

  run bash "$S/coverage-inputs" --from "$F/cov-tree-acceptance.json" o "$C/root-baseline.md"
  assert_eq "$out" "## Requirement baseline

Source: the human user in the planning session, 2026-11-03.

### Human request

> any driver can open today's route sheet even if the wifi is down

### Requirements

- B1 · \"open today's route sheet even if the wifi is down\" · source: approved design

### Human scope changes

- none

## Goals

### o (root)
Drivers open today's route sheet with no network.

## Task tree

\`\`\`text
- o · Offline sheets (epic) · Root epic. · deps: none
  - o.1 · Sheet cache · Cache sheets on the tablet. · deps: none
      owns: sheet cache
      - [ ] the night-before push writes the sheet to the cache
      - [ ] the viewer opens a cached sheet with the network off
\`\`\`" \
    "a root baseline is copied verbatim first, and every acceptance line follows its bead"
  fenced="$(mktemp)"
  { printf '# x\n\n## Goal\n\nGo.\n\n## Notes\n\n```md\n## Requirement baseline\nexample only\n```\n\n'; sed -n '/^## Requirement baseline/,$p' "$C/root-baseline.md"; } > "$fenced"
  run bash "$S/coverage-inputs" --from "$F/cov-tree-acceptance.json" o "$fenced"
  slot=$(printf '%s\n' "$out" | sed '/^## Goals/,$d')
  case "$slot" in *"example only"*) fail "a fenced example is not taken for the baseline" ;; *"Source: the human user"*) pass "a fenced example is not taken for the baseline" ;; *) fail "a fenced example is not taken for the baseline (real section missing)" ;; esac
  rm -f "$fenced"
  case "$out" in *"must not reach"*) fail "prose outside the baseline and acceptance lines stays out" ;;
    *) pass "prose outside the baseline and acceptance lines stays out" ;; esac

  set +e; err=$(bash "$S/coverage-inputs" --from "$F/cov-tree.json" q "$C/root.md" "$C/q1.md" "$C/stray.md" 2>&1 >/dev/null); set -e
  assert_eq "$(printf '%s\n' "$err" | grep -c '^unmatched-spec: .*stray.md$')" 1 "a spec naming no tree bead is reported"
  assert_eq "$(printf '%s\n' "$err" | grep -c '^coverage-inputs: [0-9]* bytes (target ≤ 60000)$')" 1 "byte count reported on stderr"

  O="$F/cov-ownership"
  for scenario in explicit prefix fallback conflict unknown single malformed empty non-id; do
    run bash "$S/coverage-inputs" --from "$O/tree.json" q "$C/root.md" "$O/$scenario.md"
    assert_eq "$code" 0 "$scenario ownership input exits 0"
    goals=$(printf '%s\n' "$out" | sed '/^## Task tree/,$d')
    case "$scenario" in
      explicit) owner=q.1; marker=EXPLICIT_GOAL ;;
      prefix) owner=q.10; marker=PREFIX_GOAL ;;
      fallback) owner=q.1; marker=FALLBACK_GOAL ;;
      single) owner=q.1.2; marker=SINGLE_GOAL ;;
      conflict|unknown|malformed|empty|non-id)
        assert_eq "$(printf '%s\n' "$goals" | grep -c '_GOAL' || true)" 0 "$scenario explicit owner never guesses a sibling"
        continue ;;
    esac
    assert_eq "$(printf '%s\n' "$goals" | awk -v marker="$marker" '/^### / { heading=$2 } $0 == marker { print heading }')" "$owner" "$scenario goal attaches to correct owner"
  done
  for scenario in fallback conflict; do
    err=$(bash "$S/coverage-inputs" --from "$O/tree.json" q "$C/root.md" "$O/$scenario.md" 2>&1 >/dev/null)
    assert_eq "$(printf '%s\n' "$err" | grep -c '^ambiguous-spec:' || true)" 1 "$scenario ambiguity is reported"
  done
  run bash "$S/coverage-inputs" --from "$O/tree.json" q "$C/root.md"
  fence_open=$(printf '%s\n' "$out" | grep -c '^```text$' || true)
  assert_eq "$fence_open" 1 "the task tree opens exactly one fenced block"
  assert_eq "$(printf '%s\n' "$out" | tail -n 1)" '```' "the fenced block closes the output"
  inside=$(printf '%s\n' "$out" | awk '/^```text$/ { on = 1; next } /^```$/ { on = 0 } on && /^ *(owns|consumes|boundary contract):/ { n++ } END { print n + 0 }')
  outside=$(printf '%s\n' "$out" | awk '/^```text$/ { on = 1; next } /^```$/ { on = 0 } !on && /^ *(owns|consumes|boundary contract):/ { n++ } END { print n + 0 }')
  assert_eq "$inside/$outside" "6/0" "every owns, consumes and boundary contract line sits inside the fence"
  declarations=$(printf '%s\n' "$out" | sed -n '/^      /s/^      //p')
  assert_eq "$declarations" "owns: AdapterConfig
consumes: RunnerSpec
boundary contract: q.9
owns: An interface description with detailed fields with detailed fields with detailed fields with detailed fields with detailed fields with detailed fields with detailed fields with detailed fields with detailed fields with detailed fields with detailed fields with detailed fields END_OF_OWNERSHIP
consumes: SharedContext
boundary contract: q.8" "inline and formatted declarations retain complete ownership and boundary pointers"

  malformed=$(mktemp)
  printf '{invalid' > "$malformed"
  run bash "$S/coverage-inputs" --from "$malformed" q "$C/root.md"
  assert_eq "$code" 2 "malformed dump exits 2"
  printf '{}' > "$malformed"
  run bash "$S/coverage-inputs" --from "$malformed" q "$C/root.md"
  assert_eq "$code" 2 "non-array dump exits 2"
  rm -f "$malformed"

  run bash "$S/coverage-inputs" --from "$F/cov-tree.json" nope "$C/root.md"
  assert_eq "$code" 2 "unknown root exits 2"
fi
run bash "$S/coverage-inputs" --from "$F/cov-tree.json" q
assert_eq "$code" 2 "missing root spec exits 2"
run env PATH="$nojq" bash "$S/coverage-inputs" --from "$F/cov-tree.json" q "$C/root.md"
assert_eq "$code" 4 "no jq exits 4"
case "$out" in JQ_UNAVAILABLE:*) pass "no jq prints a JQ_UNAVAILABLE: instruction" ;;
  *) fail "no jq prints a JQ_UNAVAILABLE: instruction"; echo "    got: $out" ;; esac

echo "prompt-text: shaped units"
SK="$REPO_ROOT/skills/super-design/decompose-prompt.md"
PR="$REPO_ROOT/skills/super-design/promotion-reviewer-prompt.md"
has() { grep -qF -- "$2" "$1"; }
for phrase in "one feature in one subsystem" "Tightly coupled" "checkable list" "- [ ]" "heavy mutual calls or imports"; do
  if has "$SK" "$phrase"; then pass "decompose prompt has: $phrase"; else fail "decompose prompt has: $phrase"; fi
done
# Promotion follows declared size; qualitative cohesion still guides decomposition.
for phrase in '[LEAF_MAX_FILES]' '[LEAF_MAX_CRITERIA]' '[LEAF_MAX_INTERFACES]' 'Any `open_questions`' 'Equality is within the caps.' 'engine computes the classification from the accepted size' 'COMPLETE `size` object'; do
  if has "$PR" "$phrase"; then pass "promotion prompt has: $phrase"; else fail "promotion prompt has: $phrase"; fi
done
if has "$PR" "~5+"; then fail "promotion prompt has no ~5+ number"; else pass "promotion prompt has no ~5+ number"; fi
# Metadata JSON goes through a file, never inside a quoted shell argument (a path holding a
# quote breaks it): no design prompt directs `--metadata '{...}'` or `--set-metadata 'sp_x=...'`.
bad=$(grep -lE -- "--metadata '\{|--set-metadata '(sp_size|sp_owns|sp_consumes|sp_needs)=" "$REPO_ROOT"/skills/super-design/*prompt*.md || true)
if [ -z "$bad" ]; then pass "no design prompt pastes metadata JSON into a quoted argument"; else fail "no design prompt pastes metadata JSON into a quoted argument: $bad"; fi
# The documented @file form merges keys and keeps unrelated metadata (real bd, temp repo).
if command -v bd >/dev/null 2>&1 && command -v jq >/dev/null 2>&1; then
  mdir=$(mktemp -d)
  (
    for v in $(env | sed -n 's/^\(BEADS_[A-Za-z_]*\)=.*/\1/p'); do unset "$v"; done
    export HOME="$mdir/home" XDG_CONFIG_HOME="$mdir/home" XDG_DATA_HOME="$mdir/home" XDG_STATE_HOME="$mdir/home" XDG_CACHE_HOME="$mdir/home"
    mkdir -p "$HOME" "$mdir/r" && cd "$mdir/r" && git init -q . && bd init --prefix m --non-interactive --quiet >/dev/null 2>&1 || exit 3
    printf '%s' '{"sp_owns":["a"],"sp_size":{"files":["old.go"],"criteria":1,"interfaces":[],"open_questions":[]}}' > "$mdir/c.json"
    id=$(bd create meta --metadata "@$mdir/c.json" --silent | tail -n 1)
    jq -n --arg f "it's \"q\".go" '{sp_size: {files: [$f], criteria: 2, interfaces: [], open_questions: []}}' > "$mdir/u.json"
    bd update "$id" --metadata "@$mdir/u.json" >/dev/null
    bd show "$id" --json | jq -c '.[0].metadata'
  ) > "$mdir/out" 2>/dev/null
  rc=$?
  if [ "$rc" = 3 ]; then echo "  [SKIP] bd init failed"
  else assert_eq "$(cat "$mdir/out")" '{"sp_owns":["a"],"sp_size":{"files":["it'"'"'s \"q\".go"],"criteria":2,"interfaces":[],"open_questions":[]}}' "bd update --metadata @file merges sp_size and keeps sp_owns (a quote-bearing path intact)"; fi
  rm -rf "$mdir"
fi
# SKILL.md's quoting example decodes to the command it names.
for f in "$REPO_ROOT/skills/super-auto/SKILL.md" "$REPO_ROOT/skills/super-code/SKILL.md"; do
  ex=$(grep -o -- "--param suite-command='grep -q '\\\\''ok'\\\\'' log'" "$f" || true)
  if [ -n "$ex" ] && [ "$(eval "printf '%s' ${ex#--param suite-command=}")" = "grep -q 'ok' log" ]; then pass "$(basename "$(dirname "$f")") SKILL.md quoting example is one shell word"; else fail "$(basename "$(dirname "$f")") SKILL.md quoting example is one shell word"; fi
done

# r3-hermes-flash finding 30: a verify-elsewhere follow-up (or a blocker bead) is filed with no
# parent, off the tree, but can carry the root's sp label and so appear in the listing. The
# deterministic readers project the tree without it; a material orphan stays visible.
echo "off-tree follow-up"
offdir=$(mktemp -d)
row_root='{"id":"o","title":"root","status":"open","issue_type":"epic","labels":["sp:o"],"description":"root"}'
row_task='{"id":"o.1","title":"build it","status":"open","issue_type":"task","parent":"o","labels":["sp:o"],"description":"Build it. owns: a.go","acceptance_criteria":"- [ ] builds"}'
row_follow='{"id":"v","title":"not verified: no host: the Windows smoke test","status":"open","issue_type":"task","labels":["sp:o","verify-elsewhere","verify-for:o"],"description":"Follow-up.","acceptance_criteria":"- [ ] Smoke test (needs: os:windows)"}'
row_blocker='{"id":"b","title":"blocker: o.1","status":"open","issue_type":"task","labels":["sp:o","blocker"],"description":"Blocked task: o.1"}'
row_orphan='{"id":"x","title":"lost task","status":"open","issue_type":"task","parent":"gone","labels":["sp:o"],"description":"Lost."}'
printf '[%s,%s]\n' "$row_root" "$row_task" > "$offdir/plain.json"
printf '[%s,%s,%s,%s]\n' "$row_root" "$row_task" "$row_follow" "$row_blocker" > "$offdir/off.json"
printf '[%s,%s,%s]\n' "$row_root" "$row_task" "$row_orphan" > "$offdir/orphan.json"
printf '# Coverage ledger\n' > "$offdir/ledger.md"
printf '# Root\n\n## Goal\ng\n' > "$offdir/root.md"
run bash "$S/coverage-precheck" --from "$offdir/plain.json" o "$offdir/ledger.md"; plain_pre=$out
run bash "$S/coverage-precheck" --from "$offdir/off.json" o "$offdir/ledger.md"
assert_eq "$out" "$plain_pre" "coverage-precheck reads the tree without the follow-up and the blocker"
run bash "$S/graph-shape" --from "$offdir/plain.json" o; plain_shape=$out
run bash "$S/graph-shape" --from "$offdir/off.json" o
assert_eq "$out" "$plain_shape" "graph-shape counts neither as a leaf"
run bash "$S/coverage-inputs" --from "$offdir/plain.json" o "$offdir/root.md"; plain_cov=$out
run bash "$S/coverage-inputs" --from "$offdir/off.json" o "$offdir/root.md"
assert_eq "$out" "$plain_cov" "coverage-inputs lists neither in the reviewer task tree"
run bash "$S/coverage-inputs" --from "$offdir/orphan.json" o "$offdir/root.md"
if printf '%s\n' "$out" | grep -q '(outside the root) - x'; then pass "a material orphan stays visible to the reviewers"; else fail "a material orphan stays visible to the reviewers"; fi
# Final review: only a parentless TASK with the label is off the tree. A labelled bug stays
# visible, and a blocker-labelled task that has a parent is material work everywhere.
row_bug='{"id":"g","title":"labelled bug","status":"open","issue_type":"bug","labels":["sp:o","blocker"],"description":"A bug."}'
row_attached='{"id":"o.2","title":"attached and labelled","status":"open","issue_type":"task","parent":"o","labels":["sp:o","blocker"],"description":"Attached. owns: b.go","acceptance_criteria":"- [ ] builds"}'
row_dep='{"id":"d","title":"parent by dependency","status":"open","issue_type":"task","labels":["sp:o","verify-elsewhere"],"dependencies":[{"type":"parent-child","depends_on_id":"o"}],"description":"Under the root by dependency."}'
printf '[%s,%s,%s]\n' "$row_root" "$row_task" "$row_bug" > "$offdir/bug.json"
printf '[%s,%s,%s]\n' "$row_root" "$row_task" "$row_attached" > "$offdir/attached.json"
printf '[%s,%s,%s]\n' "$row_root" "$row_task" "$row_dep" > "$offdir/dep.json"
run bash "$S/coverage-inputs" --from "$offdir/bug.json" o "$offdir/root.md"
if printf '%s\n' "$out" | grep -q '(outside the root) - g'; then pass "a labelled parentless bug stays visible"; else fail "a labelled parentless bug stays visible"; fi
run bash "$S/graph-shape" --from "$offdir/attached.json" o
assert_eq "$(printf '%s\n' "$out" | head -1 | cut -d'·' -f1)" "shape: leaves 2 " "graph-shape counts an attached blocker-labelled task as a leaf"
run bash "$S/coverage-inputs" --from "$offdir/attached.json" o "$offdir/root.md"
if printf '%s\n' "$out" | grep -q -- '- o.2 · attached and labelled'; then pass "coverage-inputs lists an attached labelled task"; else fail "coverage-inputs lists an attached labelled task"; fi
run bash "$S/graph-shape" --from "$offdir/dep.json" o
assert_eq "$(printf '%s\n' "$out" | head -1 | cut -d'·' -f1)" "shape: leaves 2 " "graph-shape keeps a labelled task whose parent is a dependency"
rm -rf "$offdir"

echo
if [ "$FAILURES" -eq 0 ]; then echo "All super-design script tests passed"; else echo "$FAILURES failure(s)"; exit 1; fi
