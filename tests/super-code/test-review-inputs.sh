#!/usr/bin/env bash
# Tests for skills/super-code/scripts/review-inputs (standalone captured-Git review input selection).
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
REPO_ROOT="$(cd "$SCRIPT_DIR/../.." && pwd)"
RI="$REPO_ROOT/skills/super-code/scripts/review-inputs"
IT="$REPO_ROOT/skills/super-code/scripts/import-trees"
T=$(mktemp -d)
trap 'rm -rf "$T"' EXIT

FAILURES=0
pass() { echo "  [PASS] $1"; }
fail() { echo "  [FAIL] $1"; FAILURES=$((FAILURES + 1)); }
assert_eq() { [ "$1" = "$2" ] && pass "$3" || fail "$3 (got '$1', want '$2')"; }
assert_has() { printf '%s\n' "$1" | grep -qF -- "$2" && pass "$3" || fail "$3 (missing '$2')"; }

run() { set +e; out=$("$@" 2>&1); code=$?; set -e; }

echo "review-inputs: syntax and help"
node --check "$REPO_ROOT/skills/super-code/scripts/review-inputs.mjs" && pass "review-inputs.mjs parses" || fail "review-inputs.mjs syntax"
run bash "$RI" --help
assert_eq "$code" 0 "--help exits 0"
assert_has "$out" "usage: review-inputs" "--help prints usage"

echo "review-inputs: fixture repo"
REPO="$T/repo"
mkdir -p "$REPO/src" "$REPO/vendor/lib"
git -C "$REPO" init -q
git -C "$REPO" config user.email t@t
git -C "$REPO" config user.name t
printf 'a\n' > "$REPO/src/app.js"
printf 'v1\n' > "$REPO/vendor/lib/dep.js"
git -C "$REPO" add -A
git -C "$REPO" commit -q -m base
BASE=$(git -C "$REPO" rev-parse HEAD)

printf 'a\nb\n' > "$REPO/src/app.js"
printf 'v2\n' > "$REPO/vendor/lib/dep.js"
git -C "$REPO" add -A
git -C "$REPO" commit -q -m change
HEAD=$(git -C "$REPO" rev-parse HEAD)

echo "review-inputs: bad args"
run bash "$RI" --base "$BASE" --head "$HEAD"
assert_eq "$code" 2 "missing --out-dir exits 2"
run bash "$RI" --base "$BASE" --head "$HEAD" --out-dir "$T/out-nowt"
assert_eq "$code" 2 "missing --worktree and --ledger exits 2"
run bash "$RI" --worktree "$REPO" --base notasha --head "$HEAD" --out-dir "$T/out-badsha"
assert_eq "$code" 2 "non-commit --base exits 2"
run bash "$RI" --worktree "$REPO" --base "$BASE" --head "$HEAD" --out-dir "$T/out-noex" --import-trees "$IT"
assert_eq "$code" 2 "--import-trees without --exclude-trees exits 2"

echo "review-inputs: standalone --worktree selection with --exclude-trees"
OUT="$T/out-wt"
mkdir -p "$OUT/slices"
run bash "$RI" --worktree "$REPO" --base "$BASE" --head "$HEAD" --out-dir "$OUT" --exclude-trees vendor,third_party
assert_eq "$code" 0 "standalone selection exits 0"
assert_has "$out" '"status":"complete"' "stdout reports complete"
[ -f "$OUT/diffstat.txt" ] && pass "diffstat.txt written" || fail "diffstat.txt missing"
[ -f "$OUT/review-inputs.json" ] && pass "review-inputs.json written" || fail "review-inputs.json missing"
[ -f "$OUT/generated-input-provenance.md" ] && pass "generated-input-provenance.md written" || fail "generated-input-provenance.md missing"
[ -f "$OUT/slices/000001.diff" ] && pass "first slice written" || fail "first slice missing"
checked=$(node -e '
const r = JSON.parse(require("node:fs").readFileSync(process.argv[1], "utf8"));
if (r.status !== "complete") process.exit(1);
if (JSON.stringify(r.changed) !== JSON.stringify(["src/app.js"])) process.exit(2);
if (r.excludedTrees.length !== 1 || r.excludedTrees[0].root !== "vendor" || r.excludedTrees[0].files !== 1) process.exit(3);
console.log("ok");
' "$OUT/review-inputs.json" 2>&1 || true)
assert_eq "$checked" "ok" "changed selects src/app.js and excludes vendor/"

echo "review-inputs: --import-trees brings patched files under excluded trees back"
OUT_IT="$T/out-it"
run bash "$RI" --worktree "$REPO" --base "$BASE" --head "$HEAD" --out-dir "$OUT_IT" --exclude-trees vendor,third_party --import-trees "$IT"
assert_eq "$code" 0 "selection with --import-trees exits 0"
checked_it=$(node -e '
const r = JSON.parse(require("node:fs").readFileSync(process.argv[1], "utf8"));
if (r.status !== "complete") process.exit(1);
if (!Array.isArray(r.patchedImports) || !r.patchedImports.includes("vendor/lib/dep.js")) process.exit(2);
if (!r.changed.includes("src/app.js") || !r.changed.includes("vendor/lib/dep.js")) process.exit(3);
console.log("ok");
' "$OUT_IT/review-inputs.json" 2>&1 || true)
assert_eq "$checked_it" "ok" "--import-trees selects patched vendor/lib/dep.js"

echo "review-inputs: refuses existing partial output"
run bash "$RI" --worktree "$REPO" --base "$BASE" --head "$HEAD" --out-dir "$OUT"
assert_eq "$code" 2 "existing output refused with exit 2"
assert_has "$out" "refuses existing partial output" "refusal explains partial output"

echo "review-inputs: --ledger fallback resolves worktree"
mkdir -p "$T/ws"
printf 'Launch: mechanism engine · epic ep-1 · branch b · integrationWorktree %s · runTag rt-1 · invocationId inv-1 · mergeCheck none\n' "$REPO" > "$T/ws/progress.md"
OUT2="$T/out-ledger"
run bash "$RI" --ledger "$T/ws/progress.md" --base "$BASE" --head "$HEAD" --out-dir "$OUT2"
assert_eq "$code" 0 "--ledger resolves worktree and exits 0"
[ -f "$OUT2/review-inputs.json" ] && pass "ledger-resolved review-inputs.json written" || fail "ledger-resolved review-inputs.json missing"

if [ "$FAILURES" -eq 0 ]; then
  echo "review-inputs: all tests passed"
else
  echo "review-inputs: $FAILURES failure(s)"
  exit 1
fi
