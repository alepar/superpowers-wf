#!/usr/bin/env bash
# Tests for skills/super-design/scripts/step-back-check. Runs against the fixtures beside this file.
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
REPO_ROOT="$(cd "$SCRIPT_DIR/../.." && pwd)"
SBC="$REPO_ROOT/skills/super-design/scripts/step-back-check"
SF="$SCRIPT_DIR/fixtures/step-back-check"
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

echo "step-back-check"

run bash "$SBC" --step-back "$SF/valid-patch.md" --keys "$SF/keys.txt"
assert_eq "$code:$out" "0:ok" "valid patch record (no scope:) is ok"
run bash "$SBC" --step-back "$SF/valid-redesign.md" --keys "$SF/keys.txt"
assert_eq "$code:$out" "0:ok" "valid redesign with rN-prefixed, comma-bearing keys is ok"
run bash "$SBC" --step-back "$SF/unknown-key.md" --keys "$SF/keys.txt"
assert_eq "$code" 3 "unknown key exits 3"
assert_eq "$out" "reject: dissolves: unknown key 'r3 [Blocking] nowhere.ts:1'" "only the unknown key gets a reject line (unprefixed canonical key matches)"
run bash "$SBC" --step-back "$SF/missing-decision.md" --keys "$SF/keys.txt"
assert_eq "$code:$out" "3:reject: decision: missing" "missing decision: is rejected"
run bash "$SBC" --step-back "$SF/redesign-no-scope.md" --keys "$SF/keys.txt"
assert_eq "$code:$out" "3:reject: scope: missing (required for redesign)" "redesign without scope: is rejected"

run bash "$SBC" --step-back "$SF/missing.md" --keys "$SF/keys.txt"
assert_eq "$code" 2 "missing step-back file exits 2"
run bash "$SBC" --step-back "$SF/valid-patch.md"
assert_eq "$code" 2 "missing --keys exits 2"

echo "step-back-check: the seat's judgment of local stands, whatever the ledger's triggers"

run bash "$SBC" --step-back "$SF/local-no-triggers.md" --keys "$SF/keys.txt" --ledger "$SF/ledger-none.md"
assert_eq "$code:$out" "0:ok" "local with a ledger showing triggers: none is ok"
run bash "$SBC" --step-back "$SF/local-no-triggers.md" --keys "$SF/keys.txt" --ledger "$SF/ledger-no-progress.md"
assert_eq "$code:$out" "0:ok" "local under a mechanical trigger is ok: the seat decides"
run bash "$SBC" --step-back "$SF/local-under-trigger.md" --keys "$SF/keys.txt" --ledger "$SF/ledger-no-progress.md"
assert_eq "$code:$out" "0:ok" "local citing the ledger's mechanical trigger is ok"
run bash "$SBC" --step-back "$SF/local-no-triggers.md" --keys "$SF/keys.txt" --ledger "$SF/ledger-both.md"
assert_eq "$code:$out" "0:ok" "local under both mechanical triggers is ok"
run bash "$SBC" --step-back "$SF/patch-as-local.md" --keys "$SF/keys.txt" --ledger "$SF/ledger-recurrence.md"
assert_eq "$code:$out" "0:ok" "patch is read as local and is ok under a mechanical trigger"
run bash "$SBC" --step-back "$SF/patch-as-local.md" --keys "$SF/keys.txt" --ledger "$SF/ledger-none.md"
assert_eq "$code:$out" "0:ok" "patch is accepted as local"

echo "step-back-check: triggers: is optional and its content is not checked"

run bash "$SBC" --step-back "$SF/valid-patch.md" --keys "$SF/keys.txt" --ledger "$SF/ledger-none.md"
assert_eq "$code:$out" "0:ok" "with --ledger a local record without triggers: is ok"
run bash "$SBC" --step-back "$SF/valid-redesign.md" --keys "$SF/keys.txt" --ledger "$SF/ledger-both.md"
assert_eq "$code:$out" "0:ok" "with --ledger a redesign record without triggers: is ok, whatever the ledger lists"
run bash "$SBC" --step-back "$SF/valid-patch.md" --keys "$SF/keys.txt"
assert_eq "$code:$out" "0:ok" "without --ledger a record without triggers: is ok"
run bash "$SBC" --step-back "$SF/redesign-triggers-none.md" --keys "$SF/keys.txt" --ledger "$SF/ledger-none.md"
assert_eq "$code:$out" "0:ok" "redesign with triggers: none is ok"
run bash "$SBC" --step-back "$SF/redesign-cites-recurrence.md" --keys "$SF/keys.txt" --ledger "$SF/ledger-no-progress.md"
assert_eq "$code:$out" "0:ok" "a cited mechanical trigger the ledger lacks, and a ledger trigger the record drops, are ok: the copy is not re-verified"
run bash "$SBC" --step-back "$SF/redesign-cites-recurrence.md" --keys "$SF/keys.txt" --ledger "$SF/ledger-recurrence.md"
assert_eq "$code:$out" "0:ok" "a cited mechanical trigger the ledger lists is ok"
run bash "$SBC" --step-back "$SF/redesign-semantic.md" --keys "$SF/keys.txt" --ledger "$SF/ledger-none.md"
assert_eq "$code:$out" "0:ok" "semantic-only redesign is ok with a ledger showing triggers: none"
run bash "$SBC" --step-back "$SF/redesign-mech-ok.md" --keys "$SF/keys.txt" --ledger "$SF/ledger-no-progress.md"
assert_eq "$code:$out" "0:ok" "mechanical plus semantic triggers are ok"
run bash "$SBC" --step-back "$SF/redesign-evidence-commas.md" --keys "$SF/keys.txt" --ledger "$SF/ledger-both.md"
assert_eq "$code:$out" "0:ok" "triggers copied verbatim with their evidence are ok"
run bash "$SBC" --step-back "$SF/redesign-drops-trigger.md" --keys "$SF/keys.txt" --ledger "$SF/ledger-both.md"
assert_eq "$code:$out" "0:ok" "a redesign record that lists none of the ledger's triggers is ok"
run bash "$SBC" --step-back "$SF/redesign-misspelled-semantic.md" --keys "$SF/keys.txt" --ledger "$SF/ledger-no-progress.md"
assert_eq "$code:$out" "0:ok" "an unknown trigger name is ok: the field's content is ignored"

echo "step-back-check: form rejects with --ledger"

run bash "$SBC" --step-back "$SF/missing-decision.md" --keys "$SF/keys.txt" --ledger "$SF/ledger-no-progress.md"
assert_eq "$code:$out" "3:reject: decision: missing" "missing decision: is rejected"
run bash "$SBC" --step-back "$SF/bad-decision.md" --keys "$SF/keys.txt" --ledger "$SF/ledger-none.md"
assert_eq "$code:$out" "3:reject: decision: 'defer' is not local, redesign or product-done" "a decision that is neither local nor redesign is rejected"
run bash "$SBC" --step-back "$SF/redesign-no-scope.md" --keys "$SF/keys.txt" --ledger "$SF/ledger-none.md"
assert_eq "$code:$out" "3:reject: scope: missing (required for redesign)" "redesign without scope: is rejected"
run bash "$SBC" --step-back "$SF/redesign-bad-scope.md" --keys "$SF/keys.txt" --ledger "$SF/ledger-none.md"
assert_eq "$code:$out" "3:reject: scope: 'partly — some of it' does not start with inside or outside" "a scope that is neither inside nor outside is rejected"
run bash "$SBC" --step-back "$SF/unknown-key.md" --keys "$SF/keys.txt" --ledger "$SF/ledger-none.md"
assert_eq "$code:$out" "3:reject: dissolves: unknown key 'r3 [Blocking] nowhere.ts:1'" "an unknown key in dissolves: is rejected"
run bash "$SBC" --step-back "$SF/redesign-unknown-remains.md" --keys "$SF/keys.txt" --ledger "$SF/ledger-none.md"
assert_eq "$code:$out" "3:reject: remains: unknown key 'r9 [Blocking] nowhere.ts:1'" "an unknown key in remains: is rejected"

echo "step-back-check: bad input"

run bash "$SBC" --step-back "$SF/local-no-triggers.md" --keys "$SF/keys.txt" --ledger "$SF/missing.md"
assert_eq "$code" 2 "missing ledger file exits 2"
nt=$(mktemp)
printf 'round: 2\n' > "$nt"
run bash "$SBC" --step-back "$SF/local-no-triggers.md" --keys "$SF/keys.txt" --ledger "$nt"
assert_eq "$code" 2 "ledger without a triggers: line exits 2"
rm -f "$nt"
run bash "$SBC" --step-back "$SF/local-no-triggers.md" --keys "$SF/missing.txt"
assert_eq "$code" 2 "missing keys file exits 2"
run bash "$SBC" --step-back "$SF/local-no-triggers.md" --keys "$SF/keys.txt" --sideways
assert_eq "$code" 2 "an unknown flag exits 2"

echo "step-back-check: key forms"

run bash "$SBC" --step-back "$SF/dissolves-canonical.md" --keys "$SF/keys.txt"
assert_eq "$code:$out" "0:ok" "unprefixed canonical keys match rN-prefixed keys-file lines"
run bash "$SBC" --step-back "$SF/dissolves-prefixed.md" --keys "$SF/keys.txt"
assert_eq "$code:$out" "0:ok" "rN-prefixed keys match too"
run bash "$SBC" --step-back "$SF/dissolves-comma-key.md" --keys "$SF/keys-comma.txt"
assert_eq "$code:$out" "0:ok" "a key containing ', ' is split only on ', [' into the right keys"
run bash "$SBC" --step-back "$SF/dissolves-comma-key.md" --keys "$SF/keys.txt"
assert_eq "$out" "reject: dissolves: unknown key '[Should-fix] §3 Step 1 item 2, item 5'" "the comma-bearing key stays whole when it is unknown"

echo "step-back-check: redesign-only fields are ignored under a local decision"

run bash "$SBC" --step-back "$SF/local-with-dissolves.md" --keys "$SF/keys.txt" --ledger "$SF/ledger-none.md"
assert_eq "$code:$out" "0:ok" "dissolves: keys on a local record are ignored"
run bash "$SBC" --step-back "$SF/local-with-remains.md" --keys "$SF/keys.txt" --ledger "$SF/ledger-none.md"
assert_eq "$code:$out" "0:ok" "remains: keys on a local record are ignored"
run bash "$SBC" --step-back "$SF/patch-with-dissolves.md" --keys "$SF/keys.txt" --ledger "$SF/ledger-none.md"
assert_eq "$code:$out" "0:ok" "dissolves: keys on a patch record are ignored (patch is read as local)"
run bash "$SBC" --step-back "$SF/local-with-unknown-keys.md" --keys "$SF/keys.txt" --ledger "$SF/ledger-no-progress.md"
assert_eq "$code:$out" "0:ok" "even unknown keys on a local record are ignored: they are not read"
run bash "$SBC" --step-back "$SF/local-dissolves-none.md" --keys "$SF/keys.txt" --ledger "$SF/ledger-none.md"
assert_eq "$code:$out" "0:ok" "dissolves: none and remains: none on a local record are ok"

echo "step-back-check: no jq"
nojq=$(mktemp -d)
ln -s "$(command -v bash)" "$nojq/bash"
ln -s "$(command -v awk)" "$nojq/awk"
run env PATH="$nojq" bash "$SBC" --step-back "$SF/valid-redesign.md" --keys "$SF/keys.txt" --ledger "$SF/ledger-both.md"
assert_eq "$code:$out" "0:ok" "step-back-check runs with only bash and awk on PATH (no jq), --ledger included"
rm -rf "$nojq"

echo
if [ "$FAILURES" -eq 0 ]; then echo "All step-back-check tests passed"; else echo "$FAILURES failure(s)"; exit 1; fi
