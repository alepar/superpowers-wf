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
  if printf '%s\n' "$1" | grep -qF -- "$2"; then pass "$3"; else
    fail "$3"
    echo "    expected a line containing: $2"
    echo "    got:"; printf '%s\n' "$1" | sed 's/^/      /'
  fi
}

# case NAME LOOP RECORD SPEC-EDIT [extra amend-check args...]: sets $out (stdout+stderr) and $code.
# Optional env: BASE_SPEC (fixture committed as docs/spec.md, default spec-base.md), SPECS (the --specs
# paths, default docs/spec.md), EXTRA_BASE / EXTRA_WT ("dest=fixture ..." pairs committed in the base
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
  out=$(cd "$d" && bash "$S/amend-check" --loop "$loop" --amend "$F/$record" --ledger "$F/${LEDGER:-ledger.md}" --specs ${SPECS:-docs/spec.md} "$@" 2>&1)
  code=$?
  set -e
}

echo "amend-check: ok and parsing"
case_run ok code ok-code.md spec-edit-ok.md
assert_eq "$out" "ok" "ok record under --loop code"
assert_eq "$code" 0 "exit 0"

case_run okd design ok-code.md spec-edit-ok.md
assert_eq "$out" "ok" "the same record under --loop design"

case_run cp code comma-pipe-keys.md spec-edit-ok.md
assert_eq "$out" "ok" "covers: key containing ', ' and key containing ' | ' parsed whole, rN prefix stripped"
assert_eq "$code" 0 "comma/pipe record exit 0"

echo "amend-check: requirement baseline"
BASE_SPEC=spec-baseline-base.md case_run bq code req-ok.md spec-baseline-ok.md
assert_eq "$out" "ok" "a record accounting for the affected row passes"
BASE_SPEC=spec-baseline-base.md case_run bn code req-none.md spec-baseline-ok.md
assert_eq "$out" "ok" "requirements: none affected passes"
BASE_SPEC=spec-baseline-base.md case_run bm code ok-code.md spec-baseline-ok.md
assert_eq "$code" 3 "a baseline with no requirements: field: exit 3"
assert_has "$out" "reject: requirements: the root spec has a requirement baseline and the record has no requirements: field" "missing accounting named"
BASE_SPEC=spec-baseline-base.md case_run bb code req-bad.md spec-baseline-ok.md
assert_has "$out" "reject: requirements: no baseline row B9" "unknown row named"
assert_has "$out" "reject: requirements: no baseline row S2" "scope-shaped text outside the scope section grants no approval"
assert_has "$out" "reject: requirements: not <id>: preserved|changed|unmet — <reason>: S1: changed" "missing reason named"
assert_has "$out" "reject: requirements: not <id>: preserved|changed|unmet — <reason>: B1 kept" "malformed row named"
BASE_SPEC=spec-baseline-base.md case_run be code req-ok.md spec-baseline-edited.md
assert_eq "$code" 3 "an edited baseline: exit 3"
assert_has "$out" "reject: baseline: ## Requirement baseline changed in docs/spec.md" "an edited baseline row rejects"
BASE_SPEC=spec-baseline-base.md case_run bx code req-ok.md spec-baseline-removed.md
assert_eq "$code" 3 "a removed baseline: exit 3"
assert_has "$out" "reject: baseline: ## Requirement baseline changed in docs/spec.md" "a removed baseline rejects"
case_run bi code req-ok.md spec-baseline-ok.md
assert_eq "$code" 3 "a baseline the amendment inserts: exit 3"
assert_has "$out" "reject: baseline: ## Requirement baseline added to docs/spec.md; only the root brainstorm writes it" "an inserted baseline rejects"
BASE_SPEC=spec-baseline-base.md case_run bs code req-none-space.md spec-baseline-ok.md
assert_eq "$out" "ok" "requirements: none affected with a trailing space passes"
BASE_SPEC=spec-baseline-base.md case_run bmx code req-none-mixed.md spec-baseline-ok.md
assert_has "$out" "reject: requirements: none affected beside listed rows" "none affected beside rows rejects"
BASE_SPEC=spec-baseline-base.md case_run ba code req-ascii.md spec-baseline-ok.md
assert_eq "$out" "ok" "an ASCII dash before the reason passes"
case_run bl code ok-code.md spec-edit-ok.md
assert_eq "$out" "ok" "a spec with no baseline needs no requirements: field"

echo "amend-check: owners both ways"
case_run mo code missing-open.md spec-edit-ok.md
assert_eq "$code" 3 "missing open key: exit 3"
assert_has "$out" "reject: owners: open item missing from owners: [Nit] a | b" "missing open key named"

case_run mr code missing-returned.md spec-edit-ok.md
assert_eq "$code" 3 "missing 'open (returned rN)' key: exit 3"
assert_has "$out" "owners: open item missing from owners: [Should-fix] src/d.sh:3" "returned key named"
LEDGER=ledger-unlanded.md case_run mu code missing-returned.md spec-edit-ok.md
assert_eq "$code" 3 "missing 'open (fix not landed)' key: exit 3"
assert_has "$out" "owners: open item missing from owners: [Should-fix] src/d.sh:3" "a key whose fix never landed is open (spw-dcs)"

case_run mf code missing-final-review.md spec-edit-ok.md
assert_eq "$code" 3 "missing final-review row: exit 3"
assert_has "$out" "owners: open item missing from owners: [Must-fix] reviewer item, with comma" "final-review key named"

# An owners: key that is not open is harmless: the line is ignored with a warning, never a reject.
case_run no code owners-not-open.md spec-edit-ok.md
assert_eq "$code" 0 "owners: key that is not open: exit 0"
assert_has "$out" "warning: owners: not an open ledger key: [Blocking] src/e.sh:1 (line ignored)" "disputed-in-ledger key is not open: a warning"
assert_eq "$(printf '%s\n' "$out" | grep -v '^warning:')" "ok" "the record passes"

echo "amend-check: work lines and the reverse rule"
case_run wn code work-no-covers.md spec-edit-ok.md
assert_eq "$code" 3 "work: line without covers: exit 3"
assert_has "$out" "reject: work: no covers: Orphan item" "orphan work line named"

case_run ws code work-stray-pipe.md spec-edit-ok.md
assert_eq "$code" 3 "work: title with a stray pipe: exit 3"
assert_has "$out" 'reject: work: malformed title (stray "|"): Title |desc' "stray-pipe title named"

case_run we code work-empty-title.md spec-edit-ok.md
assert_eq "$code" 3 "work: item with an empty title: exit 3"
assert_has "$out" "reject: work: empty title: | desc | scripts/x.sh | covers:" "empty-title item named"

case_run wd code work-duplicate-title.md spec-edit-ok.md
assert_eq "$code" 3 "work: duplicate title: exit 3"
assert_has "$out" "reject: work: duplicate title: Same title" "duplicate title named"
assert_eq "$(printf '%s\n' "$out" | grep -cF 'reject: work: duplicate title: Same title')" 1 "duplicate title reported once"

case_run wp code work-padded-title.md spec-edit-ok.md
assert_eq "$out" "ok" "padded title is trimmed, not rejected"
assert_eq "$code" 0 "padded title: exit 0"

case_run rl code reverse-local.md spec-edit-ok.md
assert_eq "$code" 3 "open local key with no work: covers: exit 3"
assert_has "$out" "reject: reverse: open item not covered by a work: line: [Should-fix] src/d.sh:3" "local key named"

case_run rr design reverse-rule.md spec-edit-ok.md
assert_eq "$code" 3 "owner key whose section is not in amended:, no work: covers: exit 3 (design)"
assert_has "$out" "reject: reverse: open item not covered by a work: line: [Blocking] src/a.sh:10" "owner key named"

case_run oc code owner-section-only.md spec-edit-ok.md
assert_eq "$code" 3 "--loop code: key covered only by an amended owner section: exit 3"
assert_has "$out" "reverse: open item not covered by a work: line: [Blocking] src/a.sh:10" "code loop needs a work: line"
case_run od design owner-section-only.md spec-edit-ok.md
assert_eq "$out" "ok" "the same record passes under --loop design"
case_run odd design owner-section-dot-slash.md spec-edit-ok.md
assert_eq "$out" "ok" "--loop design: owner ./docs/spec.md matches amended: docs/spec.md for the reverse rule"

echo "amend-check: spec diff"
# The amended: list is the designer's attestation: it is not re-verified against the diff. A
# mismatch is a warning on stderr and the record passes.
case_run au code amended-untouched.md spec-edit-ok.md
assert_eq "$code" 0 "amended: section the diff does not touch: exit 0"
assert_has "$out" "warning: amended: no changed line in section: docs/spec.md §Unchanged behavior" "untouched section named in a warning"
assert_eq "$(printf '%s\n' "$out" | grep -v '^warning:')" "ok" "the record passes"
set +e
quiet=$(cd "$TMPROOT/au" && bash "$S/amend-check" --loop code --amend "$F/amended-untouched.md" --ledger "$F/ledger.md" --specs docs/spec.md 2>/dev/null)
set -e
assert_eq "$quiet" "ok" "warnings go to stderr: stdout is ok alone"
case_run aw code amended-unknown.md spec-edit-ok.md
assert_eq "$code" 0 "amended: a spec outside --specs and a section that does not exist: exit 0"
assert_has "$out" "warning: amended: spec is not in --specs: docs/other.md §Retry policy" "unknown spec named in a warning"
assert_has "$out" "warning: amended: section not found in docs/spec.md: §No such section" "unknown section named in a warning"
assert_eq "$(printf '%s\n' "$out" | grep -c '^reject:')" 0 "no reject"

case_run gd code ok-code.md spec-edit-goal.md
assert_eq "$code" 3 "root ## Goal diff: exit 3"
assert_has "$out" "reject: goal: ## Goal changed in docs/spec.md" "goal change named"

case_run nu code ok-code.md spec-no-unchanged.md
assert_eq "$code" 3 "missing ## Unchanged behavior: exit 3"
assert_has "$out" "reject: unchanged: root spec docs/spec.md has no ## Unchanged behavior section" "missing section named"

echo "amend-check: normalised content"
case_run gi code ok-code.md spec-goal-heading-inserted.md
assert_eq "$code" 3 "heading inserted right after ## Goal: exit 3"
assert_has "$out" "reject: goal: ## Goal changed in docs/spec.md" "moved Goal body named"

BASE_SPEC=spec-base-fenced-goal.md case_run fg code ok-code.md spec-edit-fenced-goal.md
assert_eq "$out" "ok" "edit inside a fenced '## Goal' example is not a Goal change"

case_run od2 code owners-duplicate.md spec-edit-ok.md
assert_eq "$code" 3 "duplicate owners: key: exit 3"
assert_has "$out" "reject: owners: duplicate key: [Should-fix] src/d.sh:3" "duplicate key named"

case_run ds code ok-dot-slash.md spec-edit-ok.md
assert_eq "$out" "ok" "./docs/spec.md in amended: matches --specs docs/spec.md"
SPECS=./docs/spec.md case_run sd code ok-code.md spec-edit-ok.md
assert_eq "$out" "ok" "docs/spec.md in amended: matches --specs ./docs/spec.md"

case_run dl design design-local-no-work.md spec-edit-ok.md
assert_eq "$code" 3 "design loop: local key with no work: line: exit 3"
assert_has "$out" "reject: reverse: open item not covered by a work: line: [Should-fix] src/d.sh:3" "uncovered local key named"

SPECS="docs/spec.md docs/nested.md" EXTRA_WT="docs/nested.md=spec-nested-new.md" case_run un code amend-nested-new.md spec-edit-ok.md
assert_eq "$out" "ok" "untracked new nested spec: its amended section counts as changed"

SPECS="docs/nested.md docs/spec.md" EXTRA_BASE="docs/nested.md=spec-nested-base.md" case_run mu code ok-code.md spec-edit-ok.md
assert_eq "$code" 3 "multi --specs: first spec is the root"
assert_has "$out" "reject: unchanged: root spec docs/nested.md has no ## Unchanged behavior section" "root choice follows --specs order"

# Only the root Goal is the person's words. A redesign that replaces a subepic's decision may
# restate that subepic's Goal; the root Goal still rejects beside it.
SPECS="docs/spec.md docs/nested.md" EXTRA_BASE="docs/nested.md=spec-nested-base.md" EXTRA_WT="docs/nested.md=spec-nested-goal-edit.md" case_run mg code ok-code.md spec-edit-ok.md
assert_eq "$out" "ok" "## Goal change in a nested spec passes"
assert_eq "$code" 0 "nested Goal change: exit 0"
SPECS="docs/spec.md docs/nested.md" EXTRA_BASE="docs/nested.md=spec-nested-base.md" EXTRA_WT="docs/nested.md=spec-nested-goal-edit.md" case_run mgr code ok-code.md spec-edit-goal.md
assert_eq "$code" 3 "root ## Goal change beside a nested one: exit 3"
assert_eq "$(printf '%s\n' "$out" | grep '^reject:')" "reject: goal: ## Goal changed in docs/spec.md" "only the root Goal is named"

echo "amend-check: bad input and git failure"
case_run gf code ok-code.md spec-edit-ok.md --base no-such-rev
assert_eq "$code" 2 "unknown --base: exit 2, never a reject"
case_run nf code ok-code.md spec-edit-ok.md
set +e
(cd "$TMPROOT/nf" && bash "$S/amend-check" --loop code --amend "$F/nope.md" --ledger "$F/${LEDGER:-ledger.md}" --specs docs/spec.md >/dev/null 2>&1)
code=$?
(cd "$TMPROOT/nf" && bash "$S/amend-check" --loop sideways --amend "$F/ok-code.md" --ledger "$F/${LEDGER:-ledger.md}" --specs docs/spec.md >/dev/null 2>&1)
code2=$?
(cd "$TMPROOT" && bash "$S/amend-check" --loop code --amend "$F/ok-code.md" --ledger "$F/${LEDGER:-ledger.md}" --specs "$TMPROOT/nf/docs/spec.md" >/dev/null 2>&1)
code3=$?
set -e
assert_eq "$code" 2 "missing amend file: exit 2"
assert_eq "$code2" 2 "bad --loop: exit 2"
assert_eq "$code3" 2 "not in a git repository: exit 2"

echo
echo "amend-check: --open, the canonical open set (items named by id)"
case_run open-ok code open-ok.md spec-edit-ok.md --open "$F/open-ok.tsv"
assert_eq "$out" "ok" "--open: owners by exact whole key, covers: a list of ids"
case_run open-by-id code open-by-id.md spec-edit-ok.md --open "$F/open-ok.tsv"
assert_eq "$out" "ok" "--open: owners and covers by id"
case_run open-stale code open-ok.md spec-edit-ok.md --open "$F/open-stale.tsv"
assert_has "$out" "warning: owners: not an open ledger key: [Nit] a | b (line ignored)" "--open decides: a ledger row it does not list is not open"
assert_eq "$code" 0 "... and naming it is a warning, not a reject"
case_run open-quotes code open-quotes.md spec-edit-ok.md --open "$F/open-quotes.tsv"
assert_has "$out" "warning: owners: not an open ledger key: [Blocking]" "--open: keys are not normalised; a quote variant names no item"
assert_has "$out" "reject: owners: open item missing from owners: " "... so the item it meant is missing from owners"
case_run open-covers-ids code open-covers-ids.md spec-edit-ok.md --open "$F/open-ok.tsv"
assert_eq "$out" "ok" "--open: a covers: field that is one exact whole key keeps its comma"
case_run open-comma-id code comma-id.md spec-edit-ok.md --open "$F/open-comma-id.tsv"
assert_has "$out" "reject: reverse: open item not covered by a work: line: [Nit] second" "--open: a whole key ending in ', e2' covers its own item, not e2"
assert_has "$out" "reject: reverse: open item not covered by a work: line: [Nit] first" "--open: ... nor the item whose key is its prefix"
case_run open-covers-typo code covers-typo.md spec-edit-ok.md --open "$F/open-typo.tsv"
assert_has "$out" "reject: work: covers: not an open item id: [Nit] typo" "--open: a covers: field neither a whole key nor all ids credits nothing (typo of a key)"
assert_has "$out" "reject: reverse: open item not covered by a work: line: [Nit] second" "--open: ... so e2 stays uncovered"
case_run open-covers-ghost code covers-ghost.md spec-edit-ok.md --open "$F/open-typo.tsv"
assert_has "$out" "reject: work: covers: not an open item id: ghost" "--open: an unknown id names the token"
case_run open-covers-empty code covers-empty.md spec-edit-ok.md --open "$F/open-typo.tsv"
assert_has "$out" "reject: work: covers: an empty id in: e2," "--open: an empty id rejects"
case_run open-quoted-pair code quoted-pair.md spec-edit-ok.md --open "$F/open-quoted-pair.tsv"
assert_eq "$out" "ok" "--open: keys distinguished only by their quotes resolve exactly"
case_run open-shared code open-ok.md spec-edit-ok.md --open "$F/open-shared.tsv"
assert_has "$out" "reject: owners: ambiguous key, held by e1, e6 (name the item by its id): [Blocking] src/a.sh:10" "--open: a key two items share is ambiguous, with both ids"
case_run open-absent code ok-code.md spec-edit-ok.md --open "$TMPROOT/no-such.tsv"
assert_eq "$out" "ok" "--open: an absent file falls back to the ledger"
printf '#\tamend open set\n' > "$TMPROOT/header-only.tsv"
case_run open-none code ok-code.md spec-edit-ok.md --open "$TMPROOT/header-only.tsv"
assert_has "$out" "warning: owners: not an open ledger key: [Blocking] src/a.sh:10" "--open: a set with no items is authoritative, the ledger's rows stay closed"
: > "$TMPROOT/empty.tsv"
case_run open-empty code ok-code.md spec-edit-ok.md --open "$TMPROOT/empty.tsv"
assert_has "$out" "warning: owners: not an open ledger key: [Nit] a | b" "--open: an empty file is an empty set, not an absent one"
case_run open-idonly code open-idonly.md spec-edit-ok.md --open "$F/open-idonly.tsv"
assert_has "$out" "reject: reverse: open item not covered by a work: line: e9" "--open: an id-only item is open (owned by its id, here left uncovered)"
case_run open-idonly-missing code open-ok.md spec-edit-ok.md --open "$F/open-idonly.tsv"
assert_has "$out" "reject: owners: open item missing from owners: e9" "--open: omitting an id-only item rejects"
case_run open-duplicate code open-duplicate.md spec-edit-ok.md --open "$F/open-ok.tsv"
assert_has "$out" "reject: owners: duplicate key: e1" "--open: one item named twice (by key and by id) is a duplicate"

echo "amend-check: the ledger fallback, normalised"
case_run legacy-quotes code open-quotes.md spec-edit-ok.md --ledger "$F/ledger-quoted.md"
assert_eq "$out" "ok" "fallback: quote variants and whitespace runs normalised"
case_run legacy-nits code nits-ambiguous.md spec-edit-ok.md --ledger "$F/ledger-nits.md"
assert_has "$out" "reject: owners: ambiguous key, held by [Nit] 'path', [Nit] \"path\"" "fallback: a backtick alias of two rows is ambiguous (each index keeps its own seen pairs)"
case_run legacy-curly code nit-curly.md spec-edit-ok.md --ledger "$F/ledger-nit-one.md"
assert_eq "$out" "ok" "fallback: curly quotes normalise to the one row"

if [ "$FAILURES" -eq 0 ]; then echo "All amend-check tests passed"; else echo "$FAILURES amend-check test(s) failed"; exit 1; fi
