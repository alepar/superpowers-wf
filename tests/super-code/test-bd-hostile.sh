#!/usr/bin/env bash
# Hostile-input tests for the super-code scripts that hand values to bd or build JSON from its
# dump: review-bead (stored labels back through -l), ready-in-tree (the sp:<epic> label) and
# tree-deps (its JSON output). Inputs mirror the engine's wftest/hostile corpus. Runs a real bd in
# a temp repo; every bd database stays under $T.
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
REPO_ROOT="$(cd "$SCRIPT_DIR/../.." && pwd)"
SC="$REPO_ROOT/skills/super-code/scripts"
T=$(mktemp -d)
trap 'rm -rf "$T"' EXIT
FAILURES=0

pass() { echo "  [PASS] $1"; }
fail() { echo "  [FAIL] $1"; FAILURES=$((FAILURES + 1)); }
assert_eq() { if [ "$1" = "$2" ]; then pass "$3"; else fail "$3"; echo "    expected: $2"; echo "    got:      $1"; fi; }
run() { set +e; out=$("$@" 2>"$T/err"); code=$?; set -e; }

echo "bd-hostile: ready-in-tree's label encoding (no bd needed)"
# bd_label must match the engine's sink.NewLabel on the corpus inputs bd's CSV parse would split,
# unquote or trim.
enc() { bash -c 'source <(sed -n "/^bd_label() {/,/^}/p" "$1"); bd_label "$2"' _ "$SC/ready-in-tree" "$1"; }
assert_eq "$(enc 'plain value')" 'plain value' "a plain value is unchanged"
assert_eq "$(enc 'a,b,,c')" 'a%2Cb%2C%2Cc' "commas are encoded"
assert_eq "$(enc '100% %2C %s %d')" '100%25 %252C %25s %25d' "% itself is encoded, so 100% %2C and 100% , differ"
assert_eq "$(enc 'say "hi" and "bye')" 'say %22hi%22 and %22bye' "double quotes are encoded"
assert_eq "$(enc $'line one\r\nline two\nline three\r')" 'line one%0D%0Aline two%0Aline three%0D' "CR and LF are encoded"
assert_eq "$(enc '  padded  ')" '%20 padded %20' "only the edge spaces are encoded"
assert_eq "$(enc 'naïve café 日本 🙂')" 'naïve café 日本 🙂' "unicode is unchanged"

if ! command -v bd >/dev/null 2>&1; then echo "[SKIP] bd not installed"; [ "$FAILURES" -eq 0 ] && exit 0 || exit 1; fi
if ! command -v jq >/dev/null 2>&1; then echo "[SKIP] jq not installed"; [ "$FAILURES" -eq 0 ] && exit 0 || exit 1; fi

unset BEADS_DIR BEADS_DB BEADS_DOLT_SERVER_HOST BEADS_DOLT_SERVER_PORT BD_NON_INTERACTIVE 2>/dev/null || true
for v in $(env | sed -n 's/^\(BEADS_[A-Za-z_]*\)=.*/\1/p'); do unset "$v"; done
export HOME="$T/home" XDG_CONFIG_HOME="$T/home" XDG_DATA_HOME="$T/home" XDG_STATE_HOME="$T/home" XDG_CACHE_HOME="$T/home"
mkdir -p "$HOME" "$T/repo"
cd "$T/repo"
git init -q .
bd init --prefix t --non-interactive --quiet >/dev/null 2>&1 || { echo "[SKIP] bd init failed"; [ "$FAILURES" -eq 0 ] && exit 0 || exit 1; }
mk() { bd create "$@" --silent | tail -n 1; }

echo "bd-hostile: review-bead keeps stored labels exactly"
E=$(mk "epic" -t epic -l sp:E)
# Stored labels holding a comma and a double quote (bd keeps them when given as quoted CSV).
X=$(mk "task x" --parent "$E" --no-inherit-labels -t task -l 'sp:E,"sp:a,b","sp:say ""hi"""')
assert_eq "$(bd show "$X" --json | jq -c '.[0].labels | sort')" '["sp:E","sp:a,b","sp:say \"hi\""]' "fixture: the task holds the hostile labels"
run bash "$SC/review-bead" split "$X"
assert_eq "$code" 0 "review-bead split exits 0"
RV=$(printf '%s' "$out" | jq -r '.reviewBead')
assert_eq "$(bd show "$RV" --json | jq -c '.[0].labels | sort')" '["sp:E","sp:a,b","sp:review","sp:say \"hi\""]' "the review bead carries each stored label whole"

echo "bd-hostile: ready-in-tree treats the epic id as one label"
O=$(mk "other" --parent "$E" --no-inherit-labels -t task -l sp:E,sp:other)
run bash "$SC/ready-in-tree" "$E"
assert_eq "$code" 0 "ready-in-tree on the real epic exits 0"
assert_eq "$(printf '%s' "$out" | jq -c --arg o "$O" '.ids | index($o) != null')" true "the real epic lists its ready task"
run bash "$SC/ready-in-tree" "$E,sp:other"
assert_eq "$code" 2 "an epic id holding a comma is an unknown epic, not two label filters"

echo "bd-hostile: tree-deps output is JSON built by an encoder"
run bash "$SC/tree-deps" "$E"
assert_eq "$code" 0 "tree-deps exits 0"
assert_eq "$(printf '%s' "$out" | jq -c --arg o "$O" '[.beads[] | select(.id == $o) | .opaque]')" '[false]' "tree-deps lists the leaf"
# A hand-made dump whose ids carry JSON syntax: the output must parse and keep each id.
cat > "$T/dump.json" <<'JSON'
[{"id":"q\"e","issue_type":"epic","status":"open"},
 {"id":"q\\a","issue_type":"task","status":"open","parent":"q\"e","dependencies":[{"type":"parent-child","depends_on_id":"q\"e"}]},
 {"id":"q,b}","issue_type":"task","status":"open","parent":"q\"e","dependencies":[{"type":"parent-child","depends_on_id":"q\"e"},{"type":"blocks","depends_on_id":"q\\a"}]}]
JSON
mkdir -p "$T/fake"
printf '#!/usr/bin/env bash\ncat %q\n' "$T/dump.json" > "$T/fake/bd"
chmod +x "$T/fake/bd"
run env PATH="$T/fake:$PATH" bash "$SC/tree-deps" 'q"e'
assert_eq "$code" 0 "tree-deps on quote- and backslash-bearing ids exits 0"
assert_eq "$(printf '%s' "$out" | jq -c '.beads')" '[{"id":"q\\a","deps":[],"opaque":false},{"id":"q,b}","deps":["q\\a"],"opaque":false}]' "the output parses and keeps every id"

echo
if [ "$FAILURES" -eq 0 ]; then echo "bd-hostile: all tests passed"; else echo "bd-hostile: $FAILURES failure(s)"; exit 1; fi
