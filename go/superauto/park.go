package superauto

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// Parking sets work aside without ending the run (fix-loop-depth.md §5, §7):
// the bead goes to bd status deferred, stays under its epic with the cause in
// its notes, and is listed in records/parked.json, which every reporter renders
// under Needs your decision. One helper serves every caller: Code's blocked and
// stranded tasks, and the kept findings scope admission could not brief or
// size. Un-parking brings a bead back to open with its notes intact.

// ParkedPath is the run's record of parked beads, under its records directory.
const ParkedPath = "parked.json"

// The kinds of parked bead.
const (
	ParkTaskBlocked  = "task-blocked"  // a task that stayed blocked after its repair attempt
	ParkTaskStranded = "task-stranded" // a task left behind a blocked one
	ParkTaskRedesign = "task-redesign" // a blocked task with open dependents its re-fix rounds did not clear
	// ParkNitDropped records a Nit or FYI fix that cannot land. Its bead is
	// closed or, if blocked, deferred without changing its blockers.
	ParkNitDropped = "nit-dropped"
	// ParkNitDropConflict is a Nit drop that did not happen: the bead failed
	// revalidation (not the run's Nit fix bead any more) or a guard (status,
	// assignee). It is left as it is, on its normal path; no drop is listed.
	ParkNitDropConflict = "nit-drop-conflict"
	ParkKeptUnbriefed   = "kept-unbriefed" // a kept finding no brief could be written for
	ParkKeptUnsized     = "kept-unsized"   // a kept finding briefed whose size stayed unusable
)

// ParkSpec is one bead to park. ID, Kind and Step are tokens (argv); Reason is
// free text and rides stdin, so it may be a {placeholder} bound to agent text.
// The title is read from the tracker. Unclaimed adds --if-assignee ”: only an
// unclaimed bead is parked.
type ParkSpec struct {
	ID, Kind, Step, Reason string
	Unclaimed              bool
	// Key and Epic are a Nit drop's creation key label and active epic,
	// revalidated on the bead before closing.
	Key, Epic string
}

// ParkedEntry is one record of parked.json.
type ParkedEntry struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	Kind   string `json:"kind"`
	Step   string `json:"step"`
	Reason string `json:"reason"`
	// Parked is true while the bead is deferred by the run. A park whose guard
	// failed (the bead changed meanwhile) records false and NotParked why; an
	// un-park sets it false and Unparked.
	Parked    bool   `json:"parked"`
	NotParked string `json:"notParked,omitempty"`
	Unparked  string `json:"unparked,omitempty"`
	Prior     string `json:"prior"` // the status it was parked from
	// Data is the bead's record (sp_data) when it was parked, absent for a
	// bead without one: what the parked fix covers, read instead of its
	// title (unlandedFromParked).
	Data *spData `json:"data,omitempty"`
}

// parkedLockSH is the one lock every parked.json writer (park, unpark, a
// landing's clear) holds from its last read of the file through its rename:
// a writer that read before another's rename would otherwise replace the
// file with its stale copy. flock on <file>.lock where flock(1) exists, else
// an atomic mkdir of <file>.lock.d (SP_PARKED_LOCK=mkdir forces it, for the
// tests); either waits up to a minute. punlock releases it.
const parkedLockSH = `plock() {
  _lk="$1.lock"
  if [ "${SP_PARKED_LOCK:-}" != mkdir ] && command -v flock >/dev/null 2>&1; then
    exec 9>"$_lk" || return 1
    flock -w 60 9 || { echo "parked.json lock: timed out on $_lk" >&2; return 1; }
    return 0
  fi
  _n=0
  until mkdir "$_lk.d" 2>/dev/null; do
    _n=$((_n+1)); [ "$_n" -ge 600 ] && { echo "parked.json lock: timed out on $_lk.d" >&2; return 1; }
    sleep 0.1
  done
  _held=$_lk.d
}
punlock() { if [ -n "${_held:-}" ]; then rmdir "$_held" 2>/dev/null; _held=; fi; exec 9>&- 2>/dev/null; :; }
`

// nitIdentityJQ validates a Nit-only fix bead under the named epic: no
// ledger entry and covers that are all Nit or FYI, from its record (the
// prefix lines of a bead filed before the record).
const nitIdentityJQ = spDataJQ + `. as $r
    | ($r.description // "") as $d | ($r | spdata) as $s
    | (if $s != null then ($s.entry == null) else ($d | test("(?m)^entry: ") | not) end) as $noentry
    | (if $s != null then ($s.covers // []) else [$d | match("(?m)^Covers: (.+)$"; "g") | .captures[0].string] end) as $covers
    | [($r.parent // "") == $e, (($r.labels // []) | index("sp:" + $e)) != null,
       (($r.labels // []) | index($k)) != null, $noentry,
       ($covers | length > 0 and all(startswith("[Nit]") or startswith("[FYI]")))]
    | all`

// parkScript parks bead $1 (kind $2, parking step $3, $4 true for the
// unclaimed guard) and upserts its parked.json entry at $5; the reason is
// stdin. The parked entry keeps the bead's record (Data). The update is guarded by --if-status open (and --if-assignee ”): a
// bead that changed meanwhile (exit 13) is recorded as not parked, never
// forced, unless it is already deferred, which is an earlier attempt of this
// park. The record is written whole, through a temp file and a rename.
const parkScript = parkedLockSH + `set -o pipefail
id=$1 kind=$2 step=$3 unclaimed=$4 rec=$5 mark=$6 fixkey=${7:-} epic=${8:-}
tmp=$(mktemp -d) || exit 1
trap 'rm -rf "$tmp"; punlock' EXIT
cat > "$tmp/reason" || exit 1
reason=$(cat "$tmp/reason")
show() { bd show "$id" --json 2>/dev/null | jq --arg m "$mark" -r "(if type == \"array\" then .[0] else . end) | $1"; }
title=$(show '.title // ""') || { echo "park: cannot read $id" >&2; exit 1; }
data=$(bd show "$id" --json | jq -c '` + spDataJQ + ` (if type == "array" then .[0] else . end) | spdata') || { echo "park: cannot read $id's record" >&2; exit 1; }
target=deferred note="parked ($kind): $reason"
[ "$kind" = ` + ParkNitDropped + ` ] && target=closed note="dropped: nit: $reason"
parked=true why=
# A Nit drop revalidates the bead first: still the active epic's fix bead
# (filed under it, its run label and the creation key derived from it),
# linked to no ledger entry, and every Covers line Nit or FYI. Otherwise it is
# a drop conflict and the bead is left as it is.
nit_identity() {
  bd show "$id" --json | jq -r --arg k "$fixkey" --arg e "$epic" '(if type == "array" then .[0] else . end) | (` + nitIdentityJQ + `)'
}
if [ "$target" = closed ]; then
  ok=$(nit_identity) || { echo "park: cannot read $id" >&2; exit 1; }
  { [ -n "$fixkey" ] && [ -n "$epic" ] && [ "$ok" = true ]; } || { parked=false why="not the run's Nit fix bead any more: left as it is"; }
fi
update_task() {
  bd update "$id" "$@" --add-label "$mark" --append-notes "$note" >/dev/null 2>"$tmp/update-error"
}
close_blocked() { grep -qF "cannot close blocked issue: $1 is blocked by [" "$2"; }
rc=0
if [ -z "$why" ]; then
  set -- --status "$target" --if-status open
  [ "$unclaimed" = true ] && set -- "$@" --if-assignee ''
  update_task "$@" || rc=$?
  if [ "$kind" = ` + ParkNitDropped + ` ] && [ "$rc" = 1 ] && close_blocked "$id" "$tmp/update-error"; then
    # Leave the blocker in place. A guarded defer removes the Nit from ready.
    ok=$(nit_identity) || exit 1
    rc=skip
    if [ "$ok" = true ]; then
      target=deferred
      rc=0
      update_task --status deferred --if-status open --if-assignee '' || rc=$?
      if [ "$rc" != 0 ] && [ "$rc" != 13 ]; then
        why="tracker refused to defer the blocked Nit: $(head -n 1 "$tmp/update-error")"
        rc=skip
      fi
    else
      why="Nit fix changed before it could be deferred"
    fi
  fi
else
  rc=skip
fi
case $rc in
  skip) ;;
  0|13) now=$(show '"\(.status)/\([.labels // [] | .[] | select(. == $m)] | length)/\(.assignee // "")"') || { echo "park: cannot read $id" >&2; exit 1; }
      case $kind:$now in
        *:"$target"/1/*|` + ParkNitDropped + `:deferred/1/*) ;;
        *) parked=false why="changed meanwhile: $now" ;;
      esac ;;
  *) cat "$tmp/update-error" >&2; echo "park: bd update $id exited $rc" >&2; exit 1 ;;
esac
# A successful Nit drop is recorded independently of the tracker status.
if [ "$kind" = ` + ParkNitDropped + ` ]; then
  [ -z "$why" ] || kind=` + ParkNitDropConflict + `
  parked=false
fi
mkdir -p "$(dirname "$rec")" || exit 1
plock "$rec" || exit 1
old='[]'
if [ -s "$rec" ]; then old=$(cat "$rec") || exit 1; fi
t=$(mktemp "$rec.XXXXXX") || exit 1
printf '%s' "$title" > "$tmp/title" && printf '%s' "$why" > "$tmp/why" || exit 1
printf '%s' "$data" > "$tmp/data" || exit 1
printf '%s' "$old" | jq --arg id "$id" --rawfile title "$tmp/title" --arg kind "$kind" --arg step "$step" --rawfile reason "$tmp/reason" --argjson parked "$parked" --rawfile why "$tmp/why" --slurpfile data "$tmp/data" \
  '[.[] | select(.id != $id)] + [{id: $id, title: $title, kind: $kind, step: $step, reason: $reason, parked: $parked, prior: "open"} + (if $why == "" then {} else {notParked: $why} end) + (if $data[0] == null then {} else {data: $data[0]} end)]' > "$t" &&
  chmod 644 "$t" && mv "$t" "$rec" || { rm -f "$t"; exit 1; }
punlock
echo "$([ "$parked" = true ] && echo parked || echo "not parked ($why)") $id ($kind)"`

// unparkScript brings parked bead $1 back to open, guarded by --if-status
// deferred, appending stdin's reason to its notes, removes the run's marker
// label $3, and marks its parked.json entry ($2) unparked. Its notes, parking
// cause included, stay. Only a bead carrying the marker is the run's park to
// undo: one deferred without it (a person's) is refused. A bead already open
// without the marker is an earlier attempt of this un-park.
const unparkScript = parkedLockSH + `set -o pipefail
id=$1 rec=$2 mark=$3
tmp=$(mktemp -d) || exit 1
trap 'rm -rf "$tmp"; punlock' EXIT
cat > "$tmp/why" || exit 1
why=$(cat "$tmp/why")
state() { bd show "$id" --json 2>/dev/null | jq --arg m "$mark" -r '(if type == "array" then .[0] else . end) | "\(.status)/\([.labels // [] | .[] | select(. == $m)] | length)"'; }
now=$(state) || { echo "unpark: cannot read $id" >&2; exit 1; }
case $now in
  deferred/1)
    rc=0
    bd update "$id" --status open --if-status deferred --remove-label "$mark" --append-notes "unparked: $why" >/dev/null || rc=$?
    [ $rc = 0 ] || { echo "unpark: bd update $id exited $rc" >&2; exit 1; } ;;
  open/0) ;;
  *) echo "unpark: $id is $now (status/run marker): not this run's park" >&2; exit 1 ;;
esac
[ -s "$rec" ] || exit 0
plock "$rec" || exit 1
t=$(mktemp "$rec.XXXXXX") || exit 1
jq --arg id "$id" --rawfile why "$tmp/why" 'map(if .id == $id then .parked = false | .unparked = $why else . end)' "$rec" > "$t" &&
  chmod 644 "$t" && mv "$t" "$rec" || { rm -f "$t"; exit 1; }
punlock
echo "unparked $id"`

// parkLandedScript clears task $1's record in parked.json ($2) once the task
// has landed: a park record is current only while its task has not (r3-sonnet
// successor .2 carried its predecessor's parks of two tasks it then landed).
// The record stays, parked false, with the landing as why. It is report
// bookkeeping: a failure is reported and never fails the landing.
const parkLandedScript = parkedLockSH + `id=$1 rec=$2
[ -s "$rec" ] || exit 0
trap punlock EXIT
plock "$rec" || { echo "park-landed: $id's record in $rec not cleared: no lock" >&2; exit 0; }
has=$(jq --arg id "$id" 'any(.[]; .id == $id and .parked == true)' "$rec" 2>&1) || { echo "park-landed: cannot read $rec: $has" >&2; exit 0; }
[ "$has" = true ] || exit 0
t=$(mktemp "$rec.XXXXXX") || { echo "park-landed: cannot write beside $rec" >&2; exit 0; }
if jq --arg id "$id" 'map(if .id == $id and .parked == true then .parked = false | .unparked = "landed: the task closed with its work integrated" else . end)' "$rec" > "$t" && chmod 644 "$t" && mv "$t" "$rec"; then
  echo "park-landed: $id"
else
  rm -f "$t"; echo "park-landed: could not clear $id in $rec" >&2
fi
exit 0`

// parkLanded clears the landed task's park record (parkLandedScript).
func parkLanded() wf.Effect {
	return shell.Effect(wf.KeyOf("park-landed", "{id}"), shell.RunWith("bash", "-c", parkLandedScript, "park-landed", "{id}", effectRecordPath(ParkedPath)).In("{integrationWorktree}"))
}

// parkBeadEffect parks p.ID (see parkScript), keyed so a retry applies it once.
// It has a second caller outside the code phase: the design set-aside parks
// the children filed under a level it sets aside (levelChildPark,
// design_setaside.go).
func parkBeadEffect(key wf.Key, p ParkSpec) wf.Effect {
	unclaimed := strconv.FormatBool(p.Unclaimed)
	return shell.Effect(key, shell.RunWith("bash", "-c", parkScript, "park", p.ID, p.Kind, p.Step, unclaimed, effectRecordPath(ParkedPath), wf.Template(parkMarker), p.Key, p.Epic).WithStdin(p.Reason))
}

// parkMarker is the run-specific label a park adds in its guarded update: a
// park counts only when the bead carries it afterwards, and an un-park undoes
// only a bead that carries it.
const parkMarker = "sp:parked:{runTag}"

// unparkBeadEffect brings id back to open (see unparkScript); why rides stdin.
func unparkBeadEffect(key wf.Key, id, why string) wf.Effect {
	return shell.Effect(key, shell.RunWith("bash", "-c", unparkScript, "unpark", id, effectRecordPath(ParkedPath), parkMarker).WithStdin(why))
}

// parkedReadScript prints parked.json ($1), or nothing when it is absent; a
// path that exists but is not a readable regular file is a read failure.
const parkedReadScript = `[ -e "$1" ] || [ -L "$1" ] || exit 0
[ -f "$1" ] || { echo "parked-read: $1 is not a regular file" >&2; exit 1; }
cat "$1"`

// parkedObs is the reports' read of parked.json: empty when nothing was parked.
var parkedObs = shell.Observe(shell.Run("bash", "-c", parkedReadScript, "parked-read", inRecords(ParkedPath)))

// readParked decodes parkedObs's output; empty output is no entries.
func readParked(r shell.Result) ([]ParkedEntry, error) {
	if r.Exit != 0 {
		return nil, fmt.Errorf("parked read exited %d: %s", r.Exit, strings.TrimSpace(r.Stderr))
	}
	if strings.TrimSpace(r.Stdout) == "" {
		return nil, nil
	}
	var es []ParkedEntry
	if err := json.Unmarshal([]byte(r.Stdout), &es); err != nil {
		return nil, fmt.Errorf("parked.json: %w", err)
	}
	return es, nil
}

// parkedLines are report.md's lines for the beads still parked: a count, then
// one line per bead with its kind and cause and how to bring it back.
func parkedLines(es []ParkedEntry) []string {
	var lines []string
	for _, e := range es {
		if e.Parked {
			lines = append(lines, fmt.Sprintf("parked %s %s (%s): %s", e.ID, e.Title, e.Kind, e.Reason))
		}
	}
	if len(lines) == 0 {
		return nil
	}
	head := fmt.Sprintf("Parked: %d (bd status deferred, kept under the epic; `bd update <id> --status open` brings one back with its notes)", len(lines))
	out := []string{head}
	if n := parkedTasks(es); n > 0 {
		// A parked work task is unfinished work: the epic stays open.
		out = append(out, fmt.Sprintf("epic left open: %d tasks parked", n))
	}
	return append(out, lines...)
}

// parkedTasks counts the work tasks still parked (blocked, stranded or
// needing a redesign), not the kept findings.
func parkedTasks(es []ParkedEntry) int {
	n := 0
	for _, e := range es {
		if e.Parked && (e.Kind == ParkTaskBlocked || e.Kind == ParkTaskStranded || e.Kind == ParkTaskRedesign) {
			n++
		}
	}
	return n
}

// reportParkedBeads adds the parked beads to report.md's Needs your decision.
func reportParkedBeads(c wf.Ctx, in *ReportInput) error {
	r, err := wf.Observed(c, parkedObs)
	if err != nil {
		return err
	}
	es, err := readParked(r)
	if err != nil {
		return err
	}
	in.Escalations = append(in.Escalations, parkedLines(es)...)
	return nil
}

// epicCloseScript prints the live close facts of epic $1: its status and each
// direct child's id and status, read from the tracker now.
const epicCloseScript = `set -o pipefail
e=$(bd show "$1" --json | jq -r '(if type == "array" then .[0] else . end) | .status // ""') || exit 1
[ -n "$e" ] || { echo "epic-close: cannot read $1" >&2; exit 1; }
bd list --parent "$1" --all --limit 0 --json | jq -ce --arg e "$e" '{epic: $e, children: [.[] | {id, status}]}'`

// epicCloseObservation reads epic's live close facts (epicCloseScript).
func epicCloseObservation(epic string) wf.Observation[shell.Result] {
	return shell.Observe(shell.Run("bash", "-c", epicCloseScript, "epic-close", epic))
}

// epicCloseFacts is epicCloseScript's output.
type epicCloseFacts struct {
	Epic     string `json:"epic"`
	Children []struct {
		ID     string `json:"id"`
		Status string `json:"status"`
	} `json:"children"`
}

// epicCloseCheck decides whether a run may close its epic with --force
// although children remain (fix-loop-depth §8, park part E): only when the
// epic is still open, has at least one child not closed, and every child not
// closed is a kept finding this run parked (parked.json says parked, of a kept
// kind) and is deferred now. Any parked work task, any other open child, or a
// failed or garbled read keeps the epic open. r is epicCloseObservation's
// result; parked is readParked's.
func epicCloseCheck(r shell.Result, parked []ParkedEntry) (bool, error) {
	if r.Exit != 0 {
		return false, fmt.Errorf("epic-close read exited %d: %s", r.Exit, strings.TrimSpace(r.Stderr))
	}
	var f epicCloseFacts
	if err := json.Unmarshal([]byte(r.Stdout), &f); err != nil {
		return false, fmt.Errorf("epic-close: %w", err)
	}
	if f.Epic == "closed" || f.Epic == "" {
		return false, nil
	}
	kept := map[string]bool{}
	for _, e := range parked {
		if e.Parked && (e.Kind == ParkKeptUnbriefed || e.Kind == ParkKeptUnsized) {
			kept[e.ID] = true
		}
	}
	open := 0
	for _, c := range f.Children {
		if c.Status == "closed" {
			continue
		}
		open++
		if c.Status != "deferred" || !kept[c.ID] {
			return false, nil
		}
	}
	return open > 0, nil
}
