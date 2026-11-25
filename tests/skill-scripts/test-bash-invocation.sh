#!/usr/bin/env bash
# Skill helper scripts can lose their exec bit on install (marketplace unpacking, copied skill
# dirs), so every helper-to-helper call goes through an interpreter: `bash <path>`,
# `"${BASH:-bash}" <path>`, or `node <path>` — never a direct `"$dir/<helper>"` exec.
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
REPO_ROOT="$(cd "$SCRIPT_DIR/../.." && pwd)"
FAILURES=0
checked=0
names=$(for h in "$REPO_ROOT"/skills/*/scripts/*; do b=${h##*/}; case "$b" in (*.*) ;; (*) echo "$b" ;; esac; done | sort -u)

# direct <name>: the ERE of a direct exec of helper <name> (an alternation of names for the
# whole-file prefilter).
direct() { printf '%s' "(^|[;&|(\`]|\\\$\\(|then|do|else)[[:space:]]*\"?\\\$[A-Za-z_{}]*[^ ]*/($1)\\b"; }
any=$(direct "$(printf '%s\n' "$names" | paste -sd'|' -)")

for f in "$REPO_ROOT"/skills/*/scripts/*; do
  [ -f "$f" ] || continue
  head -1 "$f" | grep -q 'bash' || continue
  checked=$((checked + 1))
  # One grep per file finds the candidate lines (comment lines excluded); only those are
  # matched name by name, to say which helper each one executes directly.
  while IFS= read -r line; do
    for n in $names; do
      if grep -Eq "$(direct "$n")" <<<"$line"; then
        echo "  [FAIL] ${f#"$REPO_ROOT"/}: direct exec of $n: $line"
        FAILURES=$((FAILURES + 1))
      fi
    done
  done < <(grep -v '^#' "$f" | grep -E "$any" || true)
done

echo "  checked $checked bash helper scripts"
if [ "$FAILURES" -eq 0 ]; then echo "All helper invocations go through an interpreter"; else echo "$FAILURES direct invocation(s)"; exit 1; fi
