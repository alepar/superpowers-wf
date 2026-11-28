package superauto

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// codeRepairOut is ExternalRepair's output: the unsettled tasks changed
// outside the run, as space-separated pairs "id=closed" or
// "id=in_progress=<hex assignee>" (the claim holder the person is shown, and
// the only holder their reopen may release), empty when none. RepairKey names
// the round.
type codeRepairOut struct {
	Surface   string `json:"surface" pattern:"^([A-Za-z0-9][A-Za-z0-9._:-]*=(closed|in_progress=[0-9a-f]*)( [A-Za-z0-9][A-Za-z0-9._:-]*=(closed|in_progress=[0-9a-f]*))*)?$"`
	RepairKey string `json:"repairKey" pattern:"^[A-Za-z0-9][A-Za-z0-9._:/-]*$"`
}

// treeRow is one bead of the epic's tree as externalTreeScript prints it.
type treeRow struct {
	ID    string `json:"id"`
	Title string `json:"title,omitempty"`
	// ClosedAt is a closed bead's bd closed_at.
	ClosedAt string   `json:"closedAt,omitempty"`
	Status   string   `json:"status"`
	Assignee string   `json:"assignee"`
	Type     string   `json:"type"`
	Labels   []string `json:"labels"`
	// Deps are the ids this bead depends on by a blocks edge (ParkTasks's
	// dependency closure).
	Deps []string `json:"deps,omitempty"`
	// Entry is the ledger entry a fix-loop fix bead covers, from its record
	// (the entry line of a bead filed before the record); "" for any other
	// bead.
	Entry string `json:"entry,omitempty"`
	// Covers are the keys the bead's record covers (the Covers: lines of a
	// bead filed before the record): what the run's work items filed the bead
	// for (a Nit drop's evidence).
	Covers []string `json:"covers,omitempty"`
}

// externalChanges lists the unsettled tasks whose bead left the ready set
// through a lifecycle write the run never made (the run never claims a bead,
// and closes one only on a task's Close, which settles the task): any work
// task claimed, and any task the run withdrew (pendingRetry) now closed.
//
// None is reopened here. Nothing the run can read today shows who made the
// change: a hand-out followed by a withdrawal proves timing, not authorship;
// bd keeps no actor per transition by default; and a child runs as the run's
// own bd actor. So every change goes to a person (the ExternalChange gate),
// or is left as it is and parked in an autonomous run. A closed task the run
// never offered is not listed: nothing tells it from one closed before the
// run started.
func externalChanges(pending, settled []string, tree []treeRow, round int) codeRepairOut {
	var pairs []string
	for _, r := range tree {
		if !workTask(r) || slices.Contains(settled, r.ID) {
			continue
		}
		switch {
		case r.Status == string(bd.InProgress):
			pairs = append(pairs, r.ID+"=in_progress="+hex.EncodeToString([]byte(r.Assignee)))
		case r.Status == string(bd.Closed) && slices.Contains(pending, r.ID):
			pairs = append(pairs, r.ID+"=closed")
		}
	}
	slices.Sort(pairs)
	out := codeRepairOut{Surface: strings.Join(pairs, " ")}
	out.RepairKey = fmt.Sprintf("r%d-%x", round, sha256.Sum256([]byte(out.Surface)))[:20]
	return out
}

// workTask reports whether a tree bead is work bd ready could offer: not an
// epic or gate, and none of the labels the ready read excludes.
func workTask(r treeRow) bool {
	if r.Type == "epic" || r.Type == "gate" {
		return false
	}
	for _, l := range r.Labels {
		switch l {
		case "blocker", "sp:review", "sp:gate", "human-gate", "human":
			return false
		}
	}
	return true
}

// externalTreeScript prints the epic's tree ($1) with each bead's assignee,
// which bd.ListByLabel does not carry. An unreadable record halts it (exit
// 4): parseTree's error, never a bead without one.
const externalTreeScript = `set -o pipefail
bd list --label "sp:$1" --all --limit 0 --json |
  jq -ce '` + spDataJQ + ` [.[] | spdata as $s | { id, title: (.title // ""), closedAt: (.closed_at // ""), status, assignee: (.assignee // ""), type: (.issue_type // ""), labels: (.labels // []), deps: [(.dependencies // [])[] | select(.type == "blocks") | .depends_on_id],
    entry: (if $s != null then ($s.entry.ref // "") else ([(.description // "") | match("(?m)^entry: (\\S+) seq: [0-9]+$") | .captures[0].string] | first // "") end),
    covers: (if $s != null then ($s.covers // []) else [(.description // "") | match("(?m)^Covers: (.+)$"; "g") | .captures[0].string] end) }]'`

// externalTree is ExternalRepair's tree read.
func externalTree() wf.Observation[shell.Result] {
	return shell.Observe(shell.Run("bash", "-c", externalTreeScript, "external-tree", "{epic}").In("{integrationWorktree}"))
}

// parseTree decodes externalTreeScript's output; a failed or garbled read is
// an error, never an empty tree.
func parseTree(r shell.Result) ([]treeRow, error) {
	if r.Exit != 0 {
		return nil, fmt.Errorf("external-tree exited %d: %s", r.Exit, strings.TrimSpace(r.Stderr))
	}
	var rows []treeRow
	if err := json.Unmarshal([]byte(r.Stdout), &rows); err != nil {
		return nil, fmt.Errorf("external-tree: %w", err)
	}
	return rows, nil
}

// externalRepairScript acts on each pair of $3 and keeps the record of every
// task changed outside the run and what became of it: external-change.json
// beside run.md ($2), a JSON array of {task, seen, holder, outcome}, the
// latest per task in order of first appearance (sw-xjwn slice 5c). run.md's
// codeBuckets externalChange line is rendered from it for people and never
// read back: nothing splits it. record notes the observation only, and a
// reopen replaces that note with its outcome.
//
//	record  leave each task as it is and note what was seen, with its claim
//	        holder
//	person  a person chose to reopen them: a close is reopened only while it
//	        is still closed, a claim released only while the holder shown
//	        to the person still holds it
//
// A guard that no longer holds (bd exit 13) writes nothing: a valid outcome,
// exit 0. A bead now open and unclaimed was reopened by an earlier attempt of
// this effect and is noted as reopened; any other change since it was shown
// (a new holder, a deferral) is noted as left as it is. Any
// other bd or record-write failure exits non-zero, which the state routes to
// a stop: a failed repair is never swallowed.
//
// A run.md a run wrote before the record (an externalChange line, no
// external-change.json) has its line split once, on "; ", into notes kept
// verbatim ({task, note}): the record starts from them.
const externalRepairScript = runRecordArg + `set -o pipefail
mode=$1 runmd=$2 pairs=$3
rec="$(dirname "$runmd")/` + externalChangePath + `"
notes=$(mktemp) || exit 1
trap 'rm -f "$notes"' EXIT
# note TASK SEEN HOLDER OUTCOME: one record entry, built by jq.
note() { jq -cn --arg t "$1" --arg s "$2" --arg h "$3" --arg o "$4" '{task: $t, seen: $s, holder: $h, outcome: $o}' >> "$notes" || exit 1; }
unhex() { printf '%b' "$(printf '%s' "$1" | sed 's/../\\x&/g')"; }
for pair in $pairs; do
  id=${pair%%=*} rest=${pair#*=}
  st=${rest%%=*} who= what=closed seen=closed
  if [ "$st" = in_progress ]; then who=$(unhex "${rest#*=}"); what="claimed by ${who:-nobody}"; seen=claimed; fi
  case $mode in
    record) note "$id" "$seen" "$who" recorded; continue ;;
    person) if [ "$st" = in_progress ]; then set -- --assignee "" --if-assignee "$who"; else set --; fi ;;
    *) echo "external-repair: unknown mode $mode" >&2; exit 2 ;;
  esac
  bd update "$id" --status open --if-status "$st" "$@" >/dev/null
  rc=$?
  case $rc in
    0) echo "reopened $id (was $what)"; note "$id" "$seen" "$who" reopened ;;
    13) # Already open and unclaimed: an earlier attempt of this reopen
      # applied it (a replay). Anything else changed after it was shown.
      now=$(bd show "$id" --json 2>/dev/null | jq -er '(if type == "array" then .[0] else . end) | "\(.status)/\(.assignee // "")"' 2>/dev/null)
      if [ "$now" = open/ ]; then note "$id" "$seen" "$who" reopened
      else note "$id" "$seen" "$who" left; fi ;;
    *) echo "external-repair: bd update $id exited $rc" >&2; exit 1 ;;
  esac
done
[ -s "$notes" ] || exit 0
[ -f "$runmd" ] || : > "$runmd" || exit 1
old=$(mktemp) || exit 1
trap 'rm -f "$notes" "$old"' EXIT
if [ -f "$rec" ]; then
  jq -e 'type == "array"' "$rec" >/dev/null || { echo "external-repair: $rec is not a JSON array" >&2; exit 1; }
  cp "$rec" "$old" || exit 1
else
  legacy=$(awk '/^codeBuckets:/ { i=1; next } i && /^[^ \t]/ { i=0 } i && /^  externalChange:/ { sub(/^  externalChange: ?/, ""); print; exit }' "$runmd") || exit 1
  printf '%s' "$legacy" | jq -Rsc 'if . == "" then [] else [split("; ")[] | select(. != "") | {task: (split(" ")[0]), note: .}] end' > "$old" || exit 1
fi
t=$(mktemp "$rec.XXXXXX") || exit 1
jq -c --slurpfile new "$notes" 'reduce (. + $new)[] as $e ([]; (map(.task) | index($e.task)) as $i | if $i == null then . + [$e] else .[$i] = $e end)' "$old" > "$t" && chmod 644 "$t" && mv "$t" "$rec" || { rm -f "$t"; exit 1; }
line=$(jq -r '[.[] | if .note then .note
  else (if .seen == "claimed" then "claimed by \(if .holder == "" then "nobody" else .holder end)" else "closed" end) as $w
    | if .outcome == "reopened" then "\(.task) (\($w) outside the run, reopened by a person)"
      elif .outcome == "left" then "\(.task) (changed again after it was shown, left as it is)"
      else "\(.task) (\($w) outside the run)" end end] | join("; ")' "$rec") || exit 1
if [ -n "$RR" ]; then node "$RR" bucket --run "$runmd" --key externalChange --value "$line"; rc=$?; [ "$rc" = 7 ] || exit "$rc"; fi
t=$(mktemp "$runmd.XXXXXX") || exit 1
if grep -q '^codeBuckets:' "$runmd"; then
  awk -v line="  externalChange: $line" '
    /^codeBuckets:/ { print; print line; i=1; next }
    i && /^[^ \t]/ { i=0 }
    i && /^  externalChange:/ { next }
    { print }' "$runmd" > "$t"
else
  { cat "$runmd"; printf 'codeBuckets:\n  externalChange: %s\n' "$line"; } > "$t"
fi && chmod 644 "$t" && mv "$t" "$runmd" || { rm -f "$t"; exit 1; }`

// externalChangePath is the record of tasks changed outside the run, beside
// run.md in the records directory.
const externalChangePath = "external-change.json"

// externalRepairArgv is the argv of a state that runs externalRepairScript in
// mode over ExternalRepair's surfaced pairs.
func externalRepairArgv(mode string) []string {
	return []string{"bash", "-c", externalRepairScript, "external-repair", mode, inRecords(RunMDPath), "{surface}", runRecordAsset}
}
