#!/usr/bin/env bash
# Contract lint for skills/super-auto: (a) run-state.md's worked run.md example against its
# §Field table; (b) every §<Heading>, <file> §<Heading> and run-state.md item <N> (<label>)
# pointer resolves, except pointers into a super-* SKILL.md (a driver skill; its prose is no
# longer pinned here); (c) no numeric count in runtime prose points at a list; (R7) the field
# table's names and line formats match the pre-epic baseline (fixtures from 2bf1d53 with
# explicit added-fields/formats for finding continuity; appended redesign fields and formats
# pin the ledger, budget, replay states and decision vocabulary); example status lines match
# report-status; (findings) projection, collection recovery and null reviewPath rules remain
# present in report-prompt.md/resume.md; (step1) run-state.md spells the effective cap one way;
# (abort) resume.md's replay bullets. The SKILL.md procedure checks moved to the Go driver
# (see the spw-ebz.11.2 change-log section); check_counts still reads SKILL.md. Then it
# mutates a copy of the skill and checks each mutation is caught. Pure bash and awk.
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
REPO_ROOT="$(cd "$SCRIPT_DIR/../.." && pwd)"
FIX="$SCRIPT_DIR/fixtures/contract-lint"
RSF="$SCRIPT_DIR/fixtures/report-status"
T=$(mktemp -d)
trap 'rm -rf "$T"' EXIT
FAILURES=0
TAB=$(printf '\t')
RUNTIME="SKILL.md run-state.md resume.md report-prompt.md scope-filter-prompt.md"

pass() { echo "  [PASS] $1"; }
fail() { echo "  [FAIL] $1"; FAILURES=$((FAILURES + 1)); }

headings() {
  awk '/^[ \t]*(```|~~~)/ { f = !f; next } !f && /^#+ / { h = $0; sub(/^#+ +/, "", h); sub(/[ \t#]+$/, "", h); print h }' "$1"
}
field_names() {
  awk '/^## / { t = ($0 == "## Field table"); next } t && /^\| `/ { c = $0; sub(/^\| `/, "", c); print substr(c, 1, index(c, "`") - 1) }' "$1"
}
field_table_text() {
  awk '/^## / { t = ($0 == "## Field table"); next } t { gsub(/\\\|/, "|"); printf "%s ", $0 }' "$1" | tr -s ' \t' ' '
}
collapse() { tr -s ' \t\n' ' ' | sed 's/^ //; s/ $//'; }
shape() { sed -E 's/\[degraded: [^]]*\]/[degraded: Q]/; s/phase (<phase>|[a-z-]+)/phase P/; s/<[NM]>|[0-9]+/N/g'; }

check_example() { # SKILL_DIR
  local rs="$1/run-state.md" kinds
  field_names "$rs" > "$T/fields"
  [ -s "$T/fields" ] || { echo "super-auto/run-state.md: no §Field table rows found"; return; }
  awk '/^## File format — worked example/ { s = 1; next } s && /^## / { s = 0 } s && /^```/ { if (b) exit; b = 1; next } b' "$rs" > "$T/example.md"
  [ -s "$T/example.md" ] || { echo "super-auto/run-state.md: no fenced block under §File format — worked example"; return; }
  kinds=" $(awk '/^\| `parked`/' "$rs" | sed 's/[`|\;,()]/ /g') "
  awk -v fields="$T/fields" -v kinds="$kinds" -v F="super-auto/run-state.md" '
    BEGIN {
      while ((getline l < fields) > 0) {
        if (index(l, " · ")) { split(l, a, " · "); rec[a[2]] = 1 }
        else if (index(l, ".")) { split(l, a, "."); bucket[a[2]] = 1 }
        else top[l] = 1
      }
    }
    function norm(s) { gsub(/-round-[0-9]+/, "-round-<N>", s); sub(/-(code|design)-[0-9]+$/, "-<loop>-<K>", s); return s }
    /^#/ || /^[ \t]*$/ { next }
    /^[A-Za-z][A-Za-z0-9-]*:/ {
      k = norm(substr($0, 1, index($0, ":") - 1)); block = k
      if (!(k in top)) print F ": worked example field `" k "` is not in §Field table"
      next
    }
    block == "codeBuckets" && /^[ \t]+[A-Za-z]+:/ {
      k = $0; sub(/^[ \t]+/, "", k); k = substr(k, 1, index(k, ":") - 1); seen[k] = 1
      if (!(k in bucket)) print F ": worked example bucket `" k "` is not in §Field table"
      next
    }
    block == "approvals" && /^- / {
      k = substr($0, 3); i = index(k, " · "); if (i) k = substr(k, 1, i - 1); k = norm(k)
      if (!(k in rec)) print F ": worked example approvals record `" k "` is not in §Field table"
      next
    }
    block == "parked" && /^- / {
      n = split($0, p, " · "); kind = p[2]; gsub(/^[ \t]+|[ \t]+$/, "", kind)
      if (n < 3 || kind == "" || index(kinds, " " kind " ") == 0) print F ": worked example parked line has no known kind: " $0
      next
    }
    { print F ": worked example line not covered by §Field table: " $0 }
    END { for (b in bucket) if (!(b in seen)) print F ": worked example codeBuckets block lacks `" b "`" }
  ' "$T/example.md"
}

resolve() { # TOKEN CURRENT_FILE SKILLS_ROOT REPO_ROOT
  local t=$1 cur=$2 skills=$3 repo=$4
  case "$t" in
    ./*.md) echo "$(dirname "$cur")/${t#./}" ;;
    skills/*.md) echo "$repo/$t" ;;
    */*.md) echo "$skills/$t" ;;
    *.md) echo "$(dirname "$cur")/$t" ;;
    super-design|super-code|super-roast|super-auto|upstream-feedback|finishing-a-development-branch|brainstorming|using-git-worktrees|subagent-driven-development|writing-plans|using-superpowers)
      echo "$skills/$t/SKILL.md" ;;
    *) echo "$cur" ;;
  esac
}

check_pointers() { # SKILLS_ROOT REPO_ROOT
  local skills=$1 repo=$2 f rel line tok rest target ok h nxt n lab
  for f in "$skills"/super-auto/*.md; do
    rel="super-auto/$(basename "$f")"
    awk -v q="'" '
      /^[ \t]*(```|~~~)/ { fence = !fence; next }
      fence { next }
      {
        s = $0; pre = ""
        while ((i = index(s, "§")) > 0) {
          pre = pre substr(s, 1, i - 1); rest = substr(s, i + length("§")); s = rest
          ticks = pre; nt = gsub(/`/, "", ticks)
          if (nt % 2 == 1 || rest ~ /^[<0-9]/) { pre = pre "§"; continue }
          tok = pre; sub(/[ \t(]+$/, "", tok); n = split(tok, w, /[ \t(]+/); t = (n ? w[n] : "")
          gsub(/`/, "", t); if (substr(t, length(t) - 1) == q "s") t = substr(t, 1, length(t) - 2)
          sub(/^superpowers:/, "", t); if (t == "") t = "-"
          printf "%d\t%s\t%s\n", FNR, t, rest
          pre = pre "§"
        }
      }' "$f" > "$T/ptrs"
    while IFS="$TAB" read -r line tok rest; do
      target=$(resolve "$tok" "$f" "$skills" "$repo")
      case "$target" in */super-auto/SKILL.md|*/super-code/SKILL.md|*/super-design/SKILL.md|*/super-roast/SKILL.md) continue ;; esac
      if [ ! -f "$target" ]; then echo "$rel:$line: pointer target file not found for '$tok'"; continue; fi
      ok=0
      while IFS= read -r h; do
        [ -n "$h" ] || continue
        case "$rest" in
          "$h") ok=1; break ;;
          "$h"*) nxt=${rest:${#h}:1}; case "$nxt" in [A-Za-z0-9]) ;; *) ok=1; break ;; esac ;;
        esac
      done < <(headings "$target")
      [ "$ok" = 1 ] || echo "$rel:$line: pointer §${rest%%[.,;:)|]*} matches no heading in ${target#"$repo"/}"
    done < "$T/ptrs"
    awk '/^[ \t]*(```|~~~)/ { f = !f; next } f { next } {
      s = $0
      while (match(s, /run-state\.md`? item [0-9]+/)) {
        m = substr(s, RSTART, RLENGTH); s = substr(s, RSTART + RLENGTH); n = m; sub(/.* item /, "", n)
        lab = "-"; if (match(s, /^ \([^)]+\)/)) lab = substr(s, 3, RLENGTH - 3)
        printf "%d\t%s\t%s\n", FNR, n, lab
      }
    }' "$f" > "$T/items"
    while IFS="$TAB" read -r line n lab; do
      if [ "$lab" = "-" ]; then echo "$rel:$line: run-state.md item $n has no (<label>)"; continue; fi
      awk -v want="$n. **$lab**" 'index($0, want) == 1 { found = 1 } END { exit !found }' "$skills/super-auto/run-state.md" \
        || echo "$rel:$line: run-state.md item $n ($lab) matches no numbered item"
    done < "$T/items"
  done
}

check_counts() { # SKILL_DIR
  local b
  for b in $RUNTIME; do
    [ -f "$1/$b" ] || continue
    awk -v F="super-auto/$b" '
      BEGIN {
        num = "(two|three|four|five|six|seven|eight|nine|ten|eleven|twelve|second|third|fourth|fifth|sixth|seventh|eighth|ninth|tenth|[2-9]|[1-9][0-9]+)"
        noun = "(things?|items?|fields?|flags?|states?|phases?|sections?|conditions?|kinds?|stops?|sources?|forms?|contents|buckets?|rules?|steps?|values?|requirements?|roles?|parts?|commands?|questions?|checks?|columns?|rows?|status(es)?)"
        re1 = "(^|[^a-z0-9-])" num "[ -](of (these|the|those) )?(required |optional )?" noun "([^a-z]|$)"
        re2 = "(^|[^a-z])all " num "([^a-z0-9]|$)"
      }
      /^[ \t]*(```|~~~)/ { f = !f; next }
      f { next }
      {
        s = tolower($0); gsub(/`[^`]*`/, "", s)
        if (match(s, re1) || match(s, re2)) print F ":" FNR ": numeric count points at a list: \"" substr(s, RSTART, RLENGTH) "\""
      }' "$1/$b"
  done
}

check_baseline() { # SKILL_DIR
  local l
  field_names "$1/run-state.md" | LC_ALL=C sort -u > "$T/now-fields"
  cat "$FIX/run-state-fields-2bf1d53.txt" "$FIX/run-state-added-fields.txt" | LC_ALL=C sort -u > "$T/base-fields"
  LC_ALL=C comm -23 "$T/base-fields" "$T/now-fields" | sed 's|^|super-auto/run-state.md: §Field table lost baseline field: |'
  LC_ALL=C comm -13 "$T/base-fields" "$T/now-fields" | sed 's|^|super-auto/run-state.md: §Field table adds a field not in the baseline: |'
  field_table_text "$1/run-state.md" > "$T/table.txt"
  while IFS= read -r l; do
    [ -n "$l" ] || continue
    l=$(printf '%s' "$l" | collapse)
    grep -qF -- "$l" "$T/table.txt" || echo "super-auto/run-state.md: §Field table lacks baseline line format: $l"
  done < <(cat "$FIX/run-state-formats-2bf1d53.txt" "$FIX/run-state-added-formats.txt")
}

check_status_examples() { # SKILL_DIR
  local rs="$1/scripts/report-status" f b l st out
  [ -f "$rs" ] || { echo "super-auto/scripts/report-status: missing"; return; }
  bash "$rs" "$T/example.md" > /dev/null 2>&1 || echo "super-auto/run-state.md: report-status rejects the worked example"
  : > "$T/shapes"
  for f in "$RSF"/*.md; do
    if out=$(bash "$rs" "$f" 2>/dev/null); then printf '%s\n' "$out" | head -1 | shape >> "$T/shapes"; fi
  done
  bash "$rs" --stalled code "$RSF/clean.md" | head -1 | shape >> "$T/shapes"
  for b in report-prompt.md run-state.md; do
    [ -f "$1/$b" ] || continue
    awk '{ s = $0; while (match(s, /status: (clean|completed|stalled)[^`]*/)) { print FNR "\t" substr(s, RSTART, RLENGTH); s = substr(s, RSTART + RLENGTH) } }' "$1/$b" > "$T/sx"
    while IFS="$TAB" read -r l st; do
      st=$(printf '%s' "$st" | sed -E 's/[ ]+$//' | shape)
      grep -qxF -- "$st" "$T/shapes" || echo "super-auto/$b:$l: example status line has a shape report-status never prints: $st"
    done < "$T/sx"
  done
}

check_keys_rule() { # SKILL_DIR
  local b
  grep -qF 'scope-dispositions --project' "$1/report-prompt.md" || echo "report-prompt.md: Remaining does not consume projection"
  grep -qF 'report-status --collect' "$1/resume.md" || echo "resume.md: pending collection recovery is absent"
  for b in report-prompt.md; do
    { grep -qF 'null `reviewPath`' "$1/$b" && grep -qF '[Must-fix] untested: whole-epic review' "$1/$b"; } || echo "$b: no null reviewPath rule"
  done
}

check_disputed() { # SKILL_DIR
  local para
  para=$(awk '/^## / { s = ($0 == "## Disputed Blocking findings"); next } s' "$1/report-prompt.md")
  [ -n "$para" ] || { echo "(disputed) report-prompt.md: no §Disputed Blocking findings paragraph"; return; }
  printf '%s' "$para" | grep -qF 'roastCodeCapped:' || echo "(disputed) report-prompt.md: disputed route does not name roastCodeCapped:"
  printf '%s' "$para" | grep -qF 'roastDesignCapped:' || echo "(disputed) report-prompt.md: disputed route does not name roastDesignCapped:"
  printf '%s' "$para" | grep -qF 'counts every Blocking row of either findings ledger whose status is `disputed`' || echo "(disputed) report-prompt.md: disputed route does not count disputed ledger rows"
}

check_report_rows() { # SKILL_DIR
  local rp="$1/report-prompt.md" row t
  row=$(grep '^| Remaining |' "$rp" || true)
  [ -n "$row" ] || { echo "(report rows) report-prompt.md: no Remaining row"; return; }
  for t in '`disputed`' 'redesign budget spent' 'redesign gate not computable' 'redesign declined by human' 'redesign aborted' 'redesign incomplete' 'amend roast finding not fixed'; do
    printf '%s' "$row" | grep -qF -- "$t" || echo "(report rows) report-prompt.md: Remaining row lacks $t"
  done
  row=$(grep '^| Gotchas & surprises |' "$rp" || true)
  [ -n "$row" ] || { echo "(report rows) report-prompt.md: no Gotchas & surprises row"; return; }
  for t in 'redesign-<code|design>-<K>' '`state`' '`designRoast`'; do
    printf '%s' "$row" | grep -qF -- "$t" || echo "(report rows) report-prompt.md: Gotchas & surprises row lacks $t"
  done
}

# (step1) run-state.md spells the effective cap one way.
section() { # FILE START_REGEX END_REGEX
  awk -v a="$2" -v b="$3" 's == 0 && $0 ~ a { s = 1; print; next } s && $0 ~ b { exit } s { print }' "$1"
}
check_step1() { # SKILLS_ROOT
  grep -oE '3 *\+ *`?redesignCycles[^ ]*' "$1/super-auto/run-state.md" | sed 's/[`,.;:)]*$//' | grep -vE '^3 \+ `?redesignCycles-(code|design)$' \
    | sed 's|^|(step1) super-auto/run-state.md: effective cap is not spelled 3 + redesignCycles-<loop>: |' || true
}

# (abort) Every abort route writes `aborted` before it removes the round's dissolved override lines
# and parks `redesign aborted`, and the `aborted` replay repeats both, so a crash anywhere in the
# abort resumes into a replay that finishes it.
bullet_text() { # FILE START_REGEX -> the bullet from its first line to the next bullet or blank line
  awk -v a="$2" 's == 0 && $0 ~ a { s = 1; print; next } s && (/^- / || /^$/) { exit } s { print }' "$1" | collapse
}
abort_has() { # LABEL TEXT KEY...
  local label=$1 txt=$2 k; shift 2
  [ -n "$txt" ] || { echo "(abort) $label: bullet is missing"; return; }
  for k in "$@"; do
    case "$txt" in *"$k"*) ;; *) echo "(abort) $label: lacks '$k'" ;; esac
  done
}
abort_before() { # LABEL TEXT FIRST SECOND
  local a=${2%%"$3"*} b=${2%%"$4"*}
  case "$2" in *"$3"*"$4"*) ;; *) echo "(abort) $1: '$3' does not come before '$4'"; return ;; esac
  [ "${#a}" -lt "${#b}" ] || echo "(abort) $1: '$3' does not come before '$4'"
}
check_abort() { # SKILLS_ROOT
  local rs="$1/super-auto/resume.md" f txt
  f="$T/ab-resume"; section "$rs" '^## Redesign cycle replay$' '^## ' > "$f"
  txt=$(bullet_text "$f" '^- `amend-checked`')
  abort_has "resume.md amend-checked bullet" "$txt" 'dissolved@r<N>' 'redesign aborted' 'lastGood'
  abort_before "resume.md amend-checked bullet" "$txt" 'aborted — amend rejected on resume' 'dissolved@r<N>'
  txt=$(bullet_text "$f" '^- `aborted — <reason>`')
  abort_has "resume.md aborted bullet" "$txt" 'dissolved@r<N>' 'rebuild' 'redesign aborted' 'unless'
  f="$T/ab-phase"; section "$rs" '^## Resuming at a phase$' '^## ' > "$f"
  txt=$(grep -F 'dissolved' "$f" | collapse)
  case "$txt" in *aborted*) ;; *) echo "(abort) resume.md: the dissolved-skip rule does not name a non-aborted record" ;; esac
}

check_continuity() { # SKILL_DIR
  local f k
  f="$T/cont-rs"; section "$1/run-state.md" '^\*\*Routing\.\*\*' '^\*\*Supported disposition' | collapse > "$f"
  grep -qF -- 'pending human decision:' "$f" || echo "(continuity) run-state.md Routing paragraph lacks: pending human decision:"
}

lint() { # SKILLS_ROOT REPO_ROOT -> one "file[:line]: message" per problem
  check_example "$1/super-auto"
  check_pointers "$1" "$2"
  check_counts "$1/super-auto"
  check_baseline "$1/super-auto"
  check_status_examples "$1/super-auto"
  check_keys_rule "$1/super-auto"
  check_continuity "$1/super-auto"
  check_disputed "$1/super-auto"
  check_report_rows "$1/super-auto"
  check_abort "$1"
}

echo "contract lint: live tree"
out=$(lint "$REPO_ROOT/skills" "$REPO_ROOT")
if [ -z "$out" ]; then pass "skills/super-auto has no contract problems"
else fail "skills/super-auto has contract problems:"; printf '%s\n' "$out" | sed 's/^/    /'; fi

copy() {
  rm -rf "$T/skills"; mkdir -p "$T/skills"
  cp -R "$REPO_ROOT/skills/super-auto" "$T/skills/"
  for d in "$REPO_ROOT"/skills/*/; do
    n=$(basename "$d"); [ "$n" = super-auto ] || ln -s "$d" "$T/skills/$n"
  done
}
expect_caught() { # DESCRIPTION EXPECTED_SUBSTRING
  local got; got=$(lint "$T/skills" "$REPO_ROOT")
  if printf '%s\n' "$got" | grep -qF -- "$2"; then pass "$1"; else fail "$1"; echo "    expected a problem containing: $2"; fi
}
expect_not_caught() { # DESCRIPTION UNEXPECTED_SUBSTRING
  local got; got=$(lint "$T/skills" "$REPO_ROOT")
  if printf '%s\n' "$got" | grep -qF -- "$2"; then fail "$1"; echo "    unexpected problem containing: $2"; else pass "$1"; fi
}
SA="$T/skills/super-auto"

echo
echo "contract lint: mutations are caught"
copy; printf '\nSee §No such heading here.\n' >> "$SA/run-state.md"
expect_caught "a broken § pointer fails" "No such heading here"
copy; printf '\nSee run-state.md item 5 (No such label).\n' >> "$SA/resume.md"
expect_caught "a mislabelled run-state item pointer fails" "item 5 (No such label)"
copy; awk '{ print } /^phase: roast-code$/ { print "bogusField: 1" }' "$REPO_ROOT/skills/super-auto/run-state.md" > "$SA/run-state.md"
expect_caught "an unknown worked-example field fails" "bogusField"
copy; awk '/^  slowness:/ && !d { d = 1; next } { print }' "$REPO_ROOT/skills/super-auto/run-state.md" > "$SA/run-state.md"
expect_caught "a worked example missing a codeBuckets bucket fails" 'lacks `slowness`'
copy; printf '\nSee SKILL.md §Gone.\n' >> "$SA/run-state.md"
expect_not_caught "a pointer into a driver SKILL.md is not resolved" "Gone"
copy; printf '\nCollect all seven flags at once.\n' >> "$SA/run-state.md"
expect_caught "a numeric list count fails" "numeric count points at a list"
copy; sed 's/^| `roastCodeRound` |/| `roastCodeRounds` |/' "$REPO_ROOT/skills/super-auto/run-state.md" > "$SA/run-state.md"
expect_caught "a renamed field-table field fails the baseline" "lost baseline field: roastCodeRound"
copy; grep -vF 'whole-epic review' "$REPO_ROOT/skills/super-auto/report-prompt.md" > "$SA/report-prompt.md"
expect_caught "report-prompt without the null reviewPath rule fails" "report-prompt.md: no null reviewPath rule"

copy
# Put an unapproved row inside the table, where field_names reads it.
awk '{print} /^## Field table$/ {print "| `unapproved` | `unapproved: anything` | 7 | test |"}' "$REPO_ROOT/skills/super-auto/run-state.md" > "$SA/run-state.md"
expect_caught "unapproved added field still fails" "adds a field not in the baseline: unapproved"
copy; sed 's/flags: planOneShot=/flags: changed=/' "$REPO_ROOT/skills/super-auto/run-state.md" > "$SA/run-state.md"
expect_caught "changed legacy line format fails" "lacks baseline line format: flags: planOneShot="
copy; sed '/^| `approvals · finding-source` |/d' "$REPO_ROOT/skills/super-auto/run-state.md" > "$SA/run-state.md"
expect_caught "dropping an approved added field fails" "lost baseline field: approvals · finding-source"
copy; sed 's/<complete extraction JSON>/<unapproved replacement>/' "$REPO_ROOT/skills/super-auto/run-state.md" > "$SA/run-state.md"
expect_caught "changed approved added format fails" "lacks baseline line format: - finding-source · <complete extraction JSON>"
copy; sed 's/^| `redesign-<loop>-<K>` |\(.*\)beads-filed\\|/| `redesign-<loop>-<K>` |\1/' "$REPO_ROOT/skills/super-auto/run-state.md" > "$SA/run-state.md"
expect_caught "a redesign record row missing the beads-filed state fails the baseline" "lacks baseline line format: redesign-<code|design>-<K>"
copy; sed 's/`local \\| redesign`/`patch \\| redesign`/g' "$REPO_ROOT/skills/super-auto/run-state.md" > "$SA/run-state.md"
expect_caught "a step-back decision vocabulary without local fails the baseline" 'lacks baseline line format: its decision `local | redesign`'
copy; sed '/^## Disputed Blocking findings/,/^## Smells/s/ or `roastDesignCapped:`//' "$REPO_ROOT/skills/super-auto/report-prompt.md" > "$SA/report-prompt.md"
expect_caught "a disputed route that drops roastDesignCapped fails" "disputed route does not name roastDesignCapped:"
copy; sed '/^## Disputed Blocking findings/,/^## Smells/s/of either findings ledger/of the code ledger/' "$REPO_ROOT/skills/super-auto/report-prompt.md" > "$SA/report-prompt.md"
expect_caught "a disputed route that stops counting disputed ledger rows fails" "disputed route does not count disputed ledger rows"
copy; sed 's/`redesign incomplete`/`redesign unfinished`/' "$REPO_ROOT/skills/super-auto/report-prompt.md" > "$SA/report-prompt.md"
expect_caught "a Remaining row that drops redesign incomplete fails" "Remaining row lacks redesign incomplete"
copy; sed '/^| Gotchas/s/ and its `designRoast`//' "$REPO_ROOT/skills/super-auto/report-prompt.md" > "$SA/report-prompt.md"
expect_caught "a Gotchas row that drops designRoast fails" 'Gotchas & surprises row lacks `designRoast`'

copy; sed '/^- `amend-checked`/s/dissolved@r<N>/dropped/g' "$REPO_ROOT/skills/super-auto/resume.md" > "$SA/resume.md"
expect_caught "a resume amend-checked bullet without the removal fails" "resume.md amend-checked bullet: lacks 'dissolved@r<N>'"

copy; sed '/^- `aborted — <reason>`: the round runs/s/redesign aborted/redesign dropped/' "$REPO_ROOT/skills/super-auto/resume.md" > "$SA/resume.md"
expect_caught "a resume aborted bullet without the park fails" "resume.md aborted bullet: lacks 'redesign aborted'"
copy; sed '/^- `amend-checked`/s/lastGood/pre-amendment base/g' "$REPO_ROOT/skills/super-auto/resume.md" > "$SA/resume.md"
expect_caught "a resume amend-checked bullet that re-checks against HEAD fails" "resume.md amend-checked bullet: lacks 'lastGood'"

copy; sed 's|pending human decision:|human pending:|g' "$REPO_ROOT/skills/super-auto/run-state.md" > "$SA/run-state.md"
expect_caught "a run-state Routing paragraph without the reserved prefix fails" "run-state.md Routing paragraph lacks"

echo
if [ "$FAILURES" -eq 0 ]; then
  echo "All super-auto contract lint tests passed"
  exit 0
else
  echo "$FAILURES super-auto contract lint test(s) failed"
  exit 1
fi
