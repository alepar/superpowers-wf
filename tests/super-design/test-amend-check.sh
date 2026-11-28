#!/usr/bin/env bash
# Tests for skills/super-design/scripts/amend-check. Each case builds a throwaway git repo: the base
# spec is committed, the case's edited spec is left in the working tree, and amend-check runs inside it.
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
REPO_ROOT="$(cd "$SCRIPT_DIR/../.." && pwd)"
S="$REPO_ROOT/skills/super-design/scripts"
F="$SCRIPT_DIR/fixtures/amend-check"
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
  if grep -qF -- "$2" <<<"$1"; then pass "$3"; else
    fail "$3"
    echo "    expected a line containing: $2"
    echo "    got:"; printf '%s\n' "$1" | sed 's/^/      /'
  fi
}

# case NAME LOOP RECORD SPEC-EDIT [extra amend-check args...]: sets $out (stdout+stderr) and $code.
# Optional env: BASE_SPEC (fixture committed as docs/spec.md, default spec-base.md), SPECS (the --specs
# paths, default docs/spec.md), OPEN (the --open fixture, default open.tsv), EXTRA_BASE / EXTRA_WT ("dest=fixture ..." pairs committed in the base
# commit / copied into the working tree afterwards, left untracked).
case_run() {
  local name=$1 loop=$2 record=$3 spec=$4; shift 4
  local d="$TMPROOT/$name"
  mkdir -p "$d/docs"
  git -C "$d" init -q
  git -C "$d" config user.email t@example.com
  git -C "$d" config user.name t
  cp "$F/${BASE_SPEC:-spec-base.md}" "$d/docs/spec.md"
  local pair
  for pair in ${EXTRA_BASE:-}; do cp "$F/${pair#*=}" "$d/${pair%%=*}"; done
  git -C "$d" add -A
  git -C "$d" commit -q -m base
  cp "$F/$spec" "$d/docs/spec.md"
  for pair in ${EXTRA_WT:-}; do cp "$F/${pair#*=}" "$d/${pair%%=*}"; done
  set +e
  out=$(cd "$d" && bash "$S/amend-check" --loop "$loop" --amend "$F/$record" --open "$F/${OPEN:-open.tsv}" --specs ${SPECS:-docs/spec.md} "$@" 2>&1)
  code=$?
  set -e
}

echo "amend-check: ok and parsing"
case_run ok code ok-code.json spec-edit-ok.md
assert_eq "$out" "ok" "ok record under --loop code"
assert_eq "$code" 0 "exit 0"

case_run okd design ok-code.json spec-edit-ok.md
assert_eq "$out" "ok" "the same record under --loop design"

case_run sp code covers-spaces.json spec-edit-ok.md
assert_eq "$out" "ok" "covers: spaces around an id are trimmed"

echo "amend-check: requirement baseline"
BASE_SPEC=spec-baseline-base.md case_run bq code req-ok.json spec-baseline-ok.md
assert_eq "$out" "ok" "a record accounting for the affected row passes"
BASE_SPEC=spec-baseline-base.md case_run bn code req-none.json spec-baseline-ok.md
assert_eq "$out" "ok" "requirements: none affected passes"
BASE_SPEC=spec-baseline-base.md case_run bm code ok-code.json spec-baseline-ok.md
assert_eq "$code" 3 "a baseline with no requirements: field: exit 3"
assert_has "$out" "reject: requirements: the root spec has a requirement baseline and the record has no requirements" "missing accounting named"
BASE_SPEC=spec-baseline-base.md case_run bb code req-bad.json spec-baseline-ok.md
assert_has "$out" "reject: requirements: no baseline row B9" "unknown row named"
assert_has "$out" "reject: requirements: no baseline row S2" "scope-shaped text outside the scope section grants no approval"
assert_has "$out" "reject: requirements: empty reason: S1" "missing reason named"
assert_has "$out" 'reject: requirements: not {id: B<n>|S<n>, status: preserved|changed|unmet, reason}: {"id":"B1 kept"' "malformed row named"
BASE_SPEC=spec-baseline-base.md case_run be code req-ok.json spec-baseline-edited.md
assert_eq "$code" 3 "an edited baseline: exit 3"
assert_has "$out" "reject: baseline: ## Requirement baseline changed in docs/spec.md" "an edited baseline row rejects"
BASE_SPEC=spec-baseline-base.md case_run bx code req-ok.json spec-baseline-removed.md
assert_eq "$code" 3 "a removed baseline: exit 3"
assert_has "$out" "reject: baseline: ## Requirement baseline changed in docs/spec.md" "a removed baseline rejects"
case_run bi code req-ok.json spec-baseline-ok.md
assert_eq "$code" 3 "a baseline the amendment inserts: exit 3"
assert_has "$out" "reject: baseline: ## Requirement baseline added to docs/spec.md; only the root brainstorm writes it" "an inserted baseline rejects"
BASE_SPEC=spec-baseline-base.md case_run bs code req-none-space.json spec-baseline-ok.md
assert_eq "$out" "ok" "requirements: none affected with a trailing space passes"
BASE_SPEC=spec-baseline-base.md case_run ba code req-ascii.json spec-baseline-ok.md
assert_eq "$out" "ok" "an ASCII dash before the reason passes"
case_run bl code ok-code.json spec-edit-ok.md
assert_eq "$out" "ok" "a spec with no baseline needs no requirements: field"

echo "amend-check: owners both ways"
case_run mo code missing-open.json spec-edit-ok.md
assert_eq "$code" 3 "missing open key: exit 3"
assert_has "$out" "reject: owners: open item missing from owners: [Nit] a | b" "missing open key named"

case_run mr code missing-returned.json spec-edit-ok.md
assert_eq "$code" 3 "missing open item F3: exit 3"
assert_has "$out" "owners: open item missing from owners: [Should-fix] src/d.sh:3" "missing item named by its display key"

case_run mf code missing-final-review.json spec-edit-ok.md
assert_eq "$code" 3 "missing final-review row: exit 3"
assert_has "$out" "owners: open item missing from owners: [Must-fix] reviewer item, with comma" "final-review key named"

# An owners: id that is not open is harmless: the line is ignored with a warning, never a reject.
case_run no code owners-not-open.json spec-edit-ok.md
assert_eq "$code" 0 "owners: id that is not open: exit 0"
assert_has "$out" "warning: owners: not an open ledger key: F6 (line ignored)" "an id outside the open set: a warning"
assert_eq "$(printf '%s\n' "$out" | grep -v '^warning:')" "ok" "the record passes"

# Items are named by id only: an owners: line naming an open item by its prose key owns nothing.
case_run obk code owners-by-key.json spec-edit-ok.md
assert_eq "$code" 3 "owners: an open item named by its key: exit 3"
assert_has "$out" "warning: owners: not an open ledger key: [Blocking] src/a.sh:10 (line ignored)" "the key line is ignored with a warning"
assert_has "$out" "reject: owners: open item missing from owners: [Blocking] src/a.sh:10" "... so the item it meant is missing from owners"
case_run okd2 code open-duplicate.json spec-edit-ok.md
assert_has "$out" "warning: owners: not an open ledger key: [Blocking] src/a.sh:10 (line ignored)" "a key line beside the item's id line is ignored"
assert_eq "$(printf '%s\n' "$out" | grep -v '^warning:')" "ok" "... and is not a duplicate of the id line"

echo "amend-check: work lines and the reverse rule"
case_run wn code work-no-covers.json spec-edit-ok.md
assert_eq "$code" 3 "work: line without covers: exit 3"
assert_has "$out" "reject: work: no covers: Orphan item" "orphan work line named"


case_run we code work-empty-title.json spec-edit-ok.md
assert_eq "$code" 3 "work: item with an empty title: exit 3"
assert_has "$out" "reject: work: empty title: W1" "empty-title item named"

case_run wd code work-duplicate-title.json spec-edit-ok.md
assert_eq "$code" 3 "work: duplicate title: exit 3"
assert_has "$out" "reject: work: duplicate title: Same title" "duplicate title named"
assert_eq "$(printf '%s\n' "$out" | grep -cF 'reject: work: duplicate title: Same title')" 1 "duplicate title reported once"

case_run wp code work-padded-title.json spec-edit-ok.md
assert_eq "$out" "ok" "padded title is trimmed, not rejected"
assert_eq "$code" 0 "padded title: exit 0"

case_run rl code reverse-local.json spec-edit-ok.md
assert_eq "$code" 3 "open local key with no work: covers: exit 3"
assert_has "$out" "reject: reverse: open item not covered by a work: line: [Should-fix] src/d.sh:3" "local key named"

case_run rr design reverse-rule.json spec-edit-ok.md
assert_eq "$code" 3 "owner key whose section is not in amended:, no work: covers: exit 3 (design)"
assert_has "$out" "reject: reverse: open item not covered by a work: line: [Blocking] src/a.sh:10" "owner key named"

case_run oc code owner-section-only.json spec-edit-ok.md
assert_eq "$code" 3 "--loop code: key covered only by an amended owner section: exit 3"
assert_has "$out" "reverse: open item not covered by a work: line: [Blocking] src/a.sh:10" "code loop needs a work: line"
case_run od design owner-section-only.json spec-edit-ok.md
assert_eq "$out" "ok" "the same record passes under --loop design"
case_run odd design owner-section-dot-slash.json spec-edit-ok.md
assert_eq "$out" "ok" "--loop design: owner ./docs/spec.md matches amended: docs/spec.md for the reverse rule"

echo "amend-check: spec diff"
# The amended: list is the designer's attestation: it is not re-verified against the diff. A
# mismatch is a warning on stderr and the record passes.
case_run au code amended-untouched.json spec-edit-ok.md
assert_eq "$code" 0 "amended: section the diff does not touch: exit 0"
assert_has "$out" "warning: amended: no changed line in section: docs/spec.md §Unchanged behavior" "untouched section named in a warning"
assert_eq "$(printf '%s\n' "$out" | grep -v '^warning:')" "ok" "the record passes"
set +e
quiet=$(cd "$TMPROOT/au" && bash "$S/amend-check" --loop code --amend "$F/amended-untouched.json" --open "$F/open.tsv" --specs docs/spec.md 2>/dev/null)
set -e
assert_eq "$quiet" "ok" "warnings go to stderr: stdout is ok alone"
case_run aw code amended-unknown.json spec-edit-ok.md
assert_eq "$code" 0 "amended: a spec outside --specs and a section that does not exist: exit 0"
assert_has "$out" "warning: amended: spec is not in --specs: docs/other.md §Retry policy" "unknown spec named in a warning"
assert_has "$out" "warning: amended: section not found in docs/spec.md: §No such section" "unknown section named in a warning"
assert_eq "$(printf '%s\n' "$out" | grep -c '^reject:')" 0 "no reject"

case_run gd code ok-code.json spec-edit-goal.md
assert_eq "$code" 3 "root ## Goal diff: exit 3"
assert_has "$out" "reject: goal: ## Goal changed in docs/spec.md" "goal change named"

case_run nu code ok-code.json spec-no-unchanged.md
assert_eq "$code" 3 "missing ## Unchanged behavior: exit 3"
assert_has "$out" "reject: unchanged: root spec docs/spec.md has no ## Unchanged behavior section" "missing section named"

echo "amend-check: normalised content"
case_run gi code ok-code.json spec-goal-heading-inserted.md
assert_eq "$code" 3 "heading inserted right after ## Goal: exit 3"
assert_has "$out" "reject: goal: ## Goal changed in docs/spec.md" "moved Goal body named"

BASE_SPEC=spec-base-fenced-goal.md case_run fg code ok-code.json spec-edit-fenced-goal.md
assert_eq "$out" "ok" "edit inside a fenced '## Goal' example is not a Goal change"

case_run od2 code owners-duplicate.json spec-edit-ok.md
assert_eq "$code" 3 "duplicate owners: id: exit 3"
assert_has "$out" "reject: owners: duplicate key: F3" "duplicate id named"

case_run ds code ok-dot-slash.json spec-edit-ok.md
assert_eq "$out" "ok" "./docs/spec.md in amended: matches --specs docs/spec.md"
SPECS=./docs/spec.md case_run sd code ok-code.json spec-edit-ok.md
assert_eq "$out" "ok" "docs/spec.md in amended: matches --specs ./docs/spec.md"

case_run dl design design-local-no-work.json spec-edit-ok.md
assert_eq "$code" 3 "design loop: local key with no work: line: exit 3"
assert_has "$out" "reject: reverse: open item not covered by a work: line: [Should-fix] src/d.sh:3" "uncovered local key named"

SPECS="docs/spec.md docs/nested.md" EXTRA_WT="docs/nested.md=spec-nested-new.md" case_run un code amend-nested-new.json spec-edit-ok.md
assert_eq "$out" "ok" "untracked new nested spec: its amended section counts as changed"

SPECS="docs/nested.md docs/spec.md" EXTRA_BASE="docs/nested.md=spec-nested-base.md" case_run mu code ok-code.json spec-edit-ok.md
assert_eq "$code" 3 "multi --specs: first spec is the root"
assert_has "$out" "reject: unchanged: root spec docs/nested.md has no ## Unchanged behavior section" "root choice follows --specs order"

# Only the root Goal is the person's words. A redesign that replaces a subepic's decision may
# restate that subepic's Goal; the root Goal still rejects beside it.
SPECS="docs/spec.md docs/nested.md" EXTRA_BASE="docs/nested.md=spec-nested-base.md" EXTRA_WT="docs/nested.md=spec-nested-goal-edit.md" case_run mg code ok-code.json spec-edit-ok.md
assert_eq "$out" "ok" "## Goal change in a nested spec passes"
assert_eq "$code" 0 "nested Goal change: exit 0"
SPECS="docs/spec.md docs/nested.md" EXTRA_BASE="docs/nested.md=spec-nested-base.md" EXTRA_WT="docs/nested.md=spec-nested-goal-edit.md" case_run mgr code ok-code.json spec-edit-goal.md
assert_eq "$code" 3 "root ## Goal change beside a nested one: exit 3"
assert_eq "$(printf '%s\n' "$out" | grep '^reject:')" "reject: goal: ## Goal changed in docs/spec.md" "only the root Goal is named"

echo "amend-check: bad input and git failure"
case_run gf code ok-code.json spec-edit-ok.md --base no-such-rev
assert_eq "$code" 2 "unknown --base: exit 2, never a reject"
case_run nf code ok-code.json spec-edit-ok.md
set +e
(cd "$TMPROOT/nf" && bash "$S/amend-check" --loop code --amend "$F/nope.md" --open "$F/open.tsv" --specs docs/spec.md >/dev/null 2>&1)
code=$?
(cd "$TMPROOT/nf" && bash "$S/amend-check" --loop sideways --amend "$F/ok-code.json" --open "$F/open.tsv" --specs docs/spec.md >/dev/null 2>&1)
code2=$?
(cd "$TMPROOT" && bash "$S/amend-check" --loop code --amend "$F/ok-code.json" --open "$F/open.tsv" --specs "$TMPROOT/nf/docs/spec.md" >/dev/null 2>&1)
code3=$?
(cd "$TMPROOT/nf" && bash "$S/amend-check" --loop code --amend "$F/ok-code.json" --ledger "$F/ledger.md" --specs docs/spec.md >/dev/null 2>&1)
code4=$?
out5=$(cd "$TMPROOT/nf" && bash "$S/amend-check" --loop code --amend "$F/ok-code.json" --open "$F/open.tsv" --ledger "$F/no-such-ledger.md" --specs docs/spec.md 2>&1)
code5=$?
set -e
assert_eq "$code" 2 "missing amend file: exit 2"
assert_eq "$code2" 2 "bad --loop: exit 2"
assert_eq "$code3" 2 "not in a git repository: exit 2"
assert_eq "$code4" 2 "--ledger without --open: exit 2 (the ledger fallback is gone)"
assert_eq "$code5:$out5" "0:ok" "--ledger beside --open is accepted and not read"

echo
echo "amend-check: --open, the canonical open set (items named by id)"
OPEN=open-stale.tsv case_run open-stale code ok-code.json spec-edit-ok.md
assert_has "$out" "warning: owners: not an open ledger key: F5 (line ignored)" "--open decides: an item it does not list is not open"
assert_eq "$code" 0 "... and naming it is a warning, not a reject"
case_run open-absent code ok-code.json spec-edit-ok.md --open "$TMPROOT/no-such.tsv"
assert_eq "$code" 2 "--open: an absent file is bad input, exit 2 (no ledger fallback)"
assert_has "$out" "open set not found: $TMPROOT/no-such.tsv" "... naming the missing file"
printf '#\tamend open set: one open item per line, its id then its keys\n' > "$TMPROOT/header-only.tsv"
case_run open-none code ok-code.json spec-edit-ok.md --open "$TMPROOT/header-only.tsv"
assert_has "$out" "warning: owners: not an open ledger key: F1 (line ignored)" "--open: a header-only set has no items; the header is a comment"
assert_eq "$(printf '%s\n' "$out" | grep -c '^reject: owners: open item missing')" 0 "... and no comment line is an open item"
: > "$TMPROOT/empty.tsv"
case_run open-empty code ok-code.json spec-edit-ok.md --open "$TMPROOT/empty.tsv"
assert_has "$out" "warning: owners: not an open ledger key: F5 (line ignored)" "--open: an empty file is an empty set"
OPEN=open-idonly.tsv case_run open-idonly code open-idonly.json spec-edit-ok.md
assert_has "$out" "reject: reverse: open item not covered by a work: line: F9" "--open: an id-only item is open (owned by its id, here left uncovered)"
OPEN=open-idonly.tsv case_run open-idonly-missing code ok-code.json spec-edit-ok.md
assert_has "$out" "reject: owners: open item missing from owners: F9" "--open: omitting an id-only item rejects, named by its id"

echo "amend-check: covers: is a list of open item ids"
case_run cv-key code covers-key.json spec-edit-ok.md
assert_eq "$code" 3 "covers: naming an item by its prose key: exit 3"
assert_has "$out" "reject: work: W1: covers: not an item id: [Blocking] src/a.sh:10: each entry is one id" "the prose key is named"
assert_has "$out" "reject: reverse: open item not covered by a work: line: [Should-fix] src/b.sh:5; src/c.sh:7" "... and the line credits nothing, so F2 stays uncovered"
OPEN=open-typo.tsv case_run cv-typo code covers-typo.json spec-edit-ok.md
assert_has "$out" "reject: work: W1: covers: not an item id: [Nit] typo" "a key that is no item's is not an id either"
assert_has "$out" "reject: reverse: open item not covered by a work: line: [Nit] second" "... so F2 stays uncovered"
case_run cv-malformed code covers-malformed.json spec-edit-ok.md
assert_eq "$code" 3 "covers: a malformed id token: exit 3"
assert_has "$out" "reject: work: W1: covers: not an item id: F1 F2" "ids joined by a space are one malformed token"
case_run cv-double code covers-double-comma.json spec-edit-ok.md
assert_eq "$code" 3 "covers: F1,,F2: exit 3"
assert_has "$out" "reject: work: W1: covers: not an item id: : each entry is one id" "an empty token between commas rejects"
case_run cv-trailing code covers-trailing-comma.json spec-edit-ok.md
assert_eq "$code" 3 "covers: F1, (trailing comma): exit 3"
assert_has "$out" "reject: work: W1: covers: not an item id: : each entry is one id" "a trailing comma is an empty token"
OPEN=open-typo.tsv case_run cv-empty code covers-empty.json spec-edit-ok.md
assert_has "$out" "reject: work: W1: covers: not an item id: : each entry is one id" "a trailing comma and space is an empty token"
case_run cv-notopen code covers-not-open.json spec-edit-ok.md
assert_eq "$code" 3 "covers: an id not in the open set: exit 3"
assert_has "$out" "reject: work: covers: not an open item id: F6 (in: F1, F6)" "the unknown id is named"
OPEN=open-typo.tsv case_run cv-ghost code covers-ghost.json spec-edit-ok.md
assert_has "$out" "reject: work: covers: not an open item id: ghost" "a well-formed id no item holds is named"
case_run cv-tab code covers-tab.json spec-edit-ok.md
assert_eq "$code" 3 "covers: a tab inside the list: exit 3"
assert_has "$out" "reject: work: W1: covers: not an item id: \tF2" "a tab in an id rejects it, never a silently dropped id"
case_run cv-tab-comma code covers-tab-before-comma.json spec-edit-ok.md
assert_eq "$code" 3 "covers: a tab before a comma: exit 3, never a silently dropped id"
assert_has "$out" "reject: work: W1: covers: not an item id: F1\t" "the tab before the comma is named"

echo "amend-check: the JSON record"
case_run wid code work-bad-id.json spec-edit-ok.md
assert_has "$out" 'reject: work: id must be W<n>: "item-1"' "a work id that is not W<n> rejects"
case_run wdup code work-duplicate-id.json spec-edit-ok.md
assert_has "$out" "reject: work: duplicate id: W1" "two items with one id reject"
case_run wbl code work-blocked-unknown.json spec-edit-ok.md
assert_has "$out" "reject: work: W2: blockedBy names no work item: W9" "blockedBy naming no item rejects"
case_run rv2 code record-v2.json spec-edit-ok.md
assert_has "$out" "reject: record: v must be 1" "an unknown record version rejects"
case_run rnj code record-not-json.json spec-edit-ok.md
assert_eq "$code" 3 "a record that is not JSON (the old line grammar): exit 3"
assert_has "$out" "reject: record: not a JSON object" "a legacy line record is named, never half-read"

if [ "$FAILURES" -eq 0 ]; then echo "All amend-check tests passed"; else echo "$FAILURES amend-check test(s) failed"; exit 1; fi
