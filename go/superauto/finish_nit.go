package superauto

import "strings"

// finalizeDroppedNitsScript runs only at accepted finish. It closes an exact
// deferred drop only when every unfinished child is such a drop. Plain bd
// updates and the later plain epic close enforce blockers and open children
// again at write time. On refusal, stdout carries the reason the root stays open.
var finalizeDroppedNitsScript = keyLabelSH + `set -o pipefail
epic=$1 records=$2
[ -s "$records" ] || exit 0
children=$(bd list --parent "$epic" --all --include-gates --include-ephemeral --limit 0 --json |
  jq -er '[.[] | select(.status != "closed") | .id] | join(" ")') || exit 1
is_dropped_nit() {
  local row title k
  row=$(bd show "$id" --json | jq -ce 'if type == "array" then .[0] else . end') || return 1
  title=$(printf '%s' "$row" | jq -er .title) || return 1
  case "$title" in
    "` + strings.Join(structuralFixPrefixes, `"*|"`) + `"*) ;;
    *) return 1 ;;
  esac
  jq -e --arg id "$id" 'any(.[]; .id == $id and .kind == "` + ParkNitDropped + `" and .parked == false)' "$records" >/dev/null || return 1
  # The fix key in either form, as nitOnlyFixBead accepts it (hasKeptKeyLabel).
  for k in "$(keylabel "bd/sp:$epic/$title")" "$(legacykeylabel "bd/sp:$epic/$title")"; do
    [ -n "$k" ] || continue
    printf '%s' "$row" | jq -e --arg e "$epic" --arg k "$k" '
      .status == "deferred" and (.assignee // "") == "" and (` + nitIdentityJQ + `)' >/dev/null && return 0
  done
  return 1
}
for id in $children; do
  is_dropped_nit || exit 0
done
for id in $children; do
  is_dropped_nit || { echo "dropped Nit $id changed before close"; exit 0; }
  if ! problem=$(bd update "$id" --status closed --if-status deferred --if-assignee '' 2>&1); then
    blockers=$(bd dep list "$id" -t blocks --json | jq -r '[.[] | select(.status != "closed") | .id] | join(", ")') || exit 1
    if [ -n "$blockers" ]; then
      echo "dropped Nit $id is still blocked by $blockers"
    else
      echo "dropped Nit $id could not close: $(printf '%s\n' "$problem" | head -n 1)"
    fi
    exit 0
  fi
done`
