package superauto

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// parkAnswer is the ParkGate's answer: set the unlanded tasks aside and carry
// on, or stop so a person can give direction.
type parkAnswer string

const (
	parkSetAside  parkAnswer = "set-aside"
	parkDirection parkAnswer = "direction"
)

// codeParkItem is one task ParkTasks parks.
type codeParkItem struct {
	ID     string `json:"id" pattern:"^[A-Za-z0-9][A-Za-z0-9._:-]*$"`
	Kind   string `json:"kind"`
	Reason string `json:"reason"`
	// Unclaimed parks the task only while it is unassigned (every task
	// ParkTasks parks: one assigned after planning is left alone).
	Unclaimed bool `json:"unclaimed,omitempty"`
	// Key is a Nit drop's creation key label, which the drop revalidates on
	// the bead before closing it.
	Key string `json:"key,omitempty"`
}

// codeRefixItem is one blocked task that goes back to the fix loop instead of
// being parked: Attempt is its re-fix number (1-based, per task), Reason names
// its open dependents.
type codeRefixItem struct {
	ID      string `json:"id" pattern:"^[A-Za-z0-9][A-Za-z0-9._:-]*$"`
	Attempt int    `json:"attempt"`
	Reason  string `json:"reason"`
}

// openPrereq is one open blocks-prerequisite of a task, inside the epic's
// tree or not: Owned when it is the blocker this run filed for the task.
type openPrereq struct {
	ID    string `json:"id"`
	Owned bool   `json:"owned"`
	// Cause is an owned blocker's Cause: line, what the blocked step said it
	// needs.
	Cause string `json:"cause,omitempty"`
	// Prereqs are the owned blocker's structured "prerequisite: <id>"
	// lines: tasks the blocked step said must merge first.
	Prereqs []string `json:"prereqs,omitempty"`
	// Opened is the blocker's bd created_at.
	Opened string `json:"opened,omitempty"`
}

// refixLabelPrefix marks each re-fix a task had: the refix script adds
// refixLabelPrefix+<attempt> to the task when it sends it back, so the count
// is the task's own and survives a restart.
const refixLabelPrefix = "sp:refix-"

// refixCount is how many re-fixes the task had, by its labels.
func refixCount(r treeRow) int {
	n := 0
	for _, l := range r.Labels {
		if strings.HasPrefix(l, refixLabelPrefix) {
			n++
		}
	}
	return n
}

// codeParkPlan is ParkTasks's output: the tasks to park, in id order, how
// many landed, and the work tasks that are ready now (open, unassigned, every
// dependency closed): when there is one the round is not done, and nothing is
// parked. Refix lists the blocked tasks with open dependents that go back to
// the fix loop; nothing is parked then either.
type codeParkPlan struct {
	Items  []codeParkItem `json:"items"`
	Landed int            `json:"landed"`
	// EpicLanded counts the epic's closed work tasks, whichever launch landed
	// them: a re-entry that merged nothing itself still has landed work.
	EpicLanded int             `json:"epicLanded,omitempty"`
	Ready      []string        `json:"ready"`
	Refix      []codeRefixItem `json:"refix,omitempty"`
	// Unlanded are the blocked fix-loop fix beads nothing depends on: each is
	// closed unlanded with its blocker's cause, and its finding goes back to
	// the fix loop for a re-plan (never parked).
	Unlanded []codeUnlandedItem `json:"unlanded,omitempty"`
	// Dropped are the Nit or FYI fix beads that cannot land (blocked, or
	// stranded behind a stuck task): closed as "dropped: nit" and listed in
	// the report, never parked (vision's rule after r4-sonnet).
	Dropped []codeParkItem `json:"dropped,omitempty"`
	// Epic is the active epic a drop revalidates against (its parent, its
	// run label and its creation key).
	Epic string `json:"dropEpic,omitempty"`
}

// codeUnlandedItem is one fix bead RefixPlan closes unlanded: the ledger
// entry it covers and its blocker's cause.
type codeUnlandedItem struct {
	ID    string `json:"id"`
	Entry string `json:"entry"`
	Cause string `json:"cause"`
}

// parkable reports whether the plan may park its items and carry on: nothing
// is ready, and no task goes back to the fix loop.
func (p codeParkPlan) parkable() bool {
	return len(p.Ready) == 0 && len(p.Refix) == 0 && len(p.Unlanded) == 0
}

// planParking lists the tasks to park after a partial round, from the
// tracker's current facts. Only open, unassigned work tasks are parked: one the
// round left blocked or quarantined is task-blocked; one whose
// blocks-dependency closure reaches a stuck task (an open one the round left
// blocked, or one held outside the run; closed prerequisites end the walk) is
// task-stranded. Anything else (assigned, settled, or with no path to a stuck
// task) is left alone; if one of those is ready, the plan lists it in Ready
// and parks nothing, since the round has work left.
//
// A blocked task with open dependents is not parked while it has re-fixes
// left (RefixRoundCap, counted per task by its labels) and can dispatch (no
// open prerequisite in the tree): it is listed in Refix, to go back to the fix
// loop, the tasks behind it wait for it, and nothing is parked. Parking it
// would strand them, and the run would finish without what they build on.
// Once its re-fixes are spent it is parked as task-redesign, the cause the
// report names: Code finishes what it can and hands off partial. One that
// cannot dispatch waits while what it waits on is re-fixed, and otherwise
// parks as task-blocked with what it waits on.
func planParking(round codeRoundOut, tree []treeRow) codeParkPlan {
	return planParkingWith("", round, tree, nil, nil)
}

// planParkingWith is planParking over the run's facts: prereqs maps each open
// task to its open prerequisites with ownership (refixFactsScript), and merged
// is the set of tasks the progress ledger records as merged. A nil prereqs
// judges dispatch by the tree alone; EpicLanded counts only merged tasks.
func planParkingWith(epic string, round codeRoundOut, tree []treeRow, prereqs map[string][]openPrereq, merged map[string]bool) codeParkPlan {
	blocked := append(slices.Clone(round.Escalated), round.Parked...)
	slices.Sort(blocked)
	blocked = slices.Compact(blocked)
	plan := codeParkPlan{Items: []codeParkItem{}, Landed: len(round.Completed), Ready: []string{}}
	plan.Epic = epic
	byID := map[string]treeRow{}
	for _, r := range tree {
		byID[r.ID] = r
		if workTask(r) && r.Status == "closed" && merged[r.ID] {
			plan.EpicLanded++ // durable merge evidence, not a close alone
		}
	}
	// stuck is a task the run cannot move this round, by the tracker's
	// current facts: a closed task never is (whatever the round saw), an open
	// one the round left blocked is, and so is a work task held outside the
	// run (claimed by another actor, or deferred).
	stuck := func(id string) bool {
		r, ok := byID[id]
		if ok && r.Status == "closed" {
			return false
		}
		if slices.Contains(blocked, id) {
			return true
		}
		return ok && workTask(r) && (r.Status != "open" || r.Assignee != "")
	}
	// behind lists the stuck tasks id's blocks-dependency closure reaches.
	behind := func(id string) []string {
		var out []string
		seen := map[string]bool{id: true}
		queue := slices.Clone(byID[id].Deps)
		for len(queue) > 0 {
			d := queue[0]
			queue = queue[1:]
			if seen[d] {
				continue
			}
			seen[d] = true
			if byID[d].Status == "closed" {
				continue // a closed prerequisite strands nothing behind it
			}
			if stuck(d) {
				out = append(out, d)
				continue
			}
			queue = append(queue, byID[d].Deps...)
		}
		slices.Sort(out)
		return out
	}
	// dependents lists, per bead, the work tasks not closed that depend on it.
	dependents := map[string][]string{}
	for _, r := range tree {
		if !workTask(r) || r.Status == "closed" {
			continue
		}
		for _, d := range r.Deps {
			dependents[d] = append(dependents[d], r.ID)
		}
	}
	// dispatchable: r's open prerequisites are all the run's own blocker, so
	// closing it makes r ready. Without prereqs facts, no prerequisite of r in
	// the tree may be open.
	dispatchable := func(r treeRow) bool {
		if prereqs != nil {
			ps := prereqs[r.ID]
			return len(ps) > 0 && !slices.ContainsFunc(ps, func(p openPrereq) bool { return !p.Owned })
		}
		for _, d := range r.Deps {
			if dep, ok := byID[d]; ok && dep.Status != "closed" {
				return false
			}
		}
		return true
	}
	// holders names what keeps r from dispatching: its open prerequisites the
	// run does not own, else what its dependency closure reaches.
	holders := func(r treeRow) string {
		var ids []string
		for _, p := range prereqs[r.ID] {
			if !p.Owned {
				ids = append(ids, p.ID)
			}
		}
		if len(ids) == 0 {
			ids = behind(r.ID)
		}
		return strings.Join(ids, ", ")
	}
	// refix are the run's own blocked tasks that go back to the fix loop.
	refix := map[string]bool{}
	for _, r := range tree {
		if workTask(r) && r.Status == "open" && r.Assignee == "" && !slices.Contains(round.Completed, r.ID) &&
			slices.Contains(blocked, r.ID) && (len(dependents[r.ID]) > 0 || prereqMerged(r, prereqs[r.ID], merged, byID) != "") && refixCount(r) < RefixRoundCap && dispatchable(r) {
			refix[r.ID] = true
		}
	}
	waitsOnRefix := func(id string) bool {
		return slices.ContainsFunc(behind(id), func(b string) bool { return refix[b] })
	}
	for _, r := range tree {
		if !workTask(r) || r.Status != "open" || slices.Contains(round.Completed, r.ID) {
			continue
		}
		if r.Assignee != "" {
			continue // someone's: never parked by the run, blocked or not
		}
		if key := nitOnlyFixBead(r, epic); key != "" {
			switch {
			case slices.Contains(blocked, r.ID):
				plan.Dropped = append(plan.Dropped, codeParkItem{ID: r.ID, Kind: ParkNitDropped, Unclaimed: true, Key: key,
					Reason: "its Nit or FYI fix could not land (blocked; its blocker bead, bd dep list " + r.ID + ", names the cause)"})
				continue
			case len(behind(r.ID)) > 0:
				plan.Dropped = append(plan.Dropped, codeParkItem{ID: r.ID, Kind: ParkNitDropped, Unclaimed: true, Key: key,
					Reason: "its Nit or FYI fix could not land (stranded behind " + strings.Join(behind(r.ID), ", ") + ")"})
				continue
			}
		}
		if refix[r.ID] {
			reason := "blocked on " + prereqMerged(r, prereqs[r.ID], merged, byID) + ", which has merged since: back to the fix loop with its blocker's cause"
			if deps := slices.Sorted(slices.Values(dependents[r.ID])); len(deps) > 0 {
				reason = "blocked with open dependents (" + strings.Join(deps, ", ") + "): back to the fix loop with its blocker's cause"
			}
			plan.Refix = append(plan.Refix, codeRefixItem{ID: r.ID, Attempt: refixCount(r) + 1, Reason: reason})
			continue
		}
		if fixLoopBead(r) && slices.Contains(blocked, r.ID) && len(dependents[r.ID]) == 0 && onlyOwnPrereqs(prereqs[r.ID]) {
			// A fix bead that blocked with what it needs (r3-terra: a design
			// change) is a decision on its finding, not a park.
			cause := "its blocker bead (bd dep list " + r.ID + ") states no cause"
			for _, p := range prereqs[r.ID] {
				if p.Owned && p.Cause != "" {
					cause = p.Cause
				}
			}
			plan.Unlanded = append(plan.Unlanded, codeUnlandedItem{ID: r.ID, Entry: r.Entry, Cause: cause})
			continue
		}
		if slices.Contains(blocked, r.ID) && len(dependents[r.ID]) > 0 {
			deps := slices.Sorted(slices.Values(dependents[r.ID]))
			switch {
			case refixCount(r) >= RefixRoundCap:
				plan.Items = append(plan.Items, codeParkItem{ID: r.ID, Kind: ParkTaskRedesign, Unclaimed: true,
					Reason: "needs redesign: blocked with open dependents (" + strings.Join(deps, ", ") + ") through its re-fix rounds; its blocker bead (bd dep list " + r.ID + ") names the cause"})
			case waitsOnRefix(r.ID):
				// waits for its prerequisite's re-fix, then gets its own
			default:
				plan.Items = append(plan.Items, codeParkItem{ID: r.ID, Kind: ParkTaskBlocked, Unclaimed: true,
					Reason: "blocked, and waits on " + holders(r) + ", which the run cannot move; its blocker bead (bd dep list " + r.ID + ") names the cause"})
			}
			continue
		}
		if slices.Contains(blocked, r.ID) {
			plan.Items = append(plan.Items, codeParkItem{ID: r.ID, Kind: ParkTaskBlocked, Unclaimed: true,
				Reason: "blocked after its Triage repair attempt; its blocker bead (bd dep list " + r.ID + ") names the cause"})
			continue
		}
		if b := behind(r.ID); len(b) > 0 {
			if !waitsOnRefix(r.ID) { // else it waits for the re-fix
				plan.Items = append(plan.Items, codeParkItem{ID: r.ID, Kind: ParkTaskStranded, Unclaimed: true,
					Reason: "stranded behind " + strings.Join(b, ", ")})
			}
		} else if depsClosed(r, byID) {
			plan.Ready = append(plan.Ready, r.ID)
		}
	}
	slices.SortFunc(plan.Refix, func(a, b codeRefixItem) int { return strings.Compare(a.ID, b.ID) })
	slices.SortFunc(plan.Unlanded, func(a, b codeUnlandedItem) int { return strings.Compare(a.ID, b.ID) })
	if !plan.parkable() {
		slices.Sort(plan.Ready)
		plan.Items = []codeParkItem{}
		return plan
	}
	slices.SortFunc(plan.Items, func(a, b codeParkItem) int { return strings.Compare(a.ID, b.ID) })
	return plan
}

// prereqMerged is the recorded prerequisite of task id that newly unblocks
// it, "" for none (r3-sonnet: r1s-0ji.21 blocked on r1s-0ji.16, which merged
// later in the phase). A prerequisite is recorded by a blocks edge to a bead
// of the tree (Deps) or by a structured "prerequisite: <id>" line of the
// task's own blocker; a mention in the cause is not one. Every recorded
// prerequisite must have closed with merge evidence (an id the tree does
// not hold is not met), and at least one strictly after the blocker opened:
// bd's clock has whole seconds, so a close in the blocker's own second is
// indeterminate and spends no retry. A blocker with no open time compares
// with nothing.
func prereqMerged(r treeRow, ps []openPrereq, merged map[string]bool, byID map[string]treeRow) string {
	for _, p := range ps {
		if !p.Owned || p.Opened == "" {
			continue
		}
		opened, err := time.Parse(time.RFC3339, p.Opened)
		if err != nil {
			continue
		}
		var need []string
		for _, d := range r.Deps {
			if _, ok := byID[d]; ok && d != r.ID {
				need = append(need, d)
			}
		}
		for _, c := range p.Prereqs {
			if c != r.ID {
				need = append(need, c)
			}
		}
		slices.Sort(need)
		need = slices.Compact(need)
		newly, met := "", len(need) > 0
		for _, c := range need {
			pre, ok := byID[c]
			if !ok || pre.Status != "closed" || !merged[c] {
				met = false
				break
			}
			if closed, err := time.Parse(time.RFC3339, pre.ClosedAt); err == nil && closed.After(opened) && newly == "" {
				newly = c
			}
		}
		if met && newly != "" {
			return newly
		}
	}
	return ""
}

// blockerRetireScript closes task $1's open blockers of run $2 (blocker key
// ID $3 for the ones filed before the record) once the task has closed: a
// cause that no longer holds anything is not left open (r3-sonnet r1s-ixz).
// It closes only the run's own blockers (run_blockers: by record, or a
// pre-record blocker's exact match); when the lookups disagree or a record
// is unreadable it closes nothing. It is cleanup: what it cannot close is
// reported, and the landing stands.
const blockerRetireScript = keyLabelSH + runBlockersSH + `set -o pipefail
mine=$(run_blockers "$1" "$2" "$3" 2>&1) || { echo "blocker-retire: $1's blockers unreadable, nothing closed: $mine" >&2; exit 0; }
for b in $(printf '%s' "$mine" | jq -r '.[] | select(.status != "closed") | .id'); do
  bd close "$b" --reason "its task $1 closed" >/dev/null 2>&1 || echo "blocker-retire: could not close $b" >&2
done
exit 0`

// blockerRetire retires the task's own blockers on its close.
func blockerRetire() wf.Effect {
	return shell.Effect(wf.KeyOf("blocker-retire", "{id}"), shell.RunWith("bash", "-c", blockerRetireScript, "blocker-retire", wf.Template("{id}"), wf.Template("{run}"), wf.Template(blockerKeyID())).InTemplate(wf.Template("{integrationWorktree}")))
}

// fixLoopBead is true for a fix bead the fix loop filed: its entry line, a
// fix-loop title, and the key label the bd adapter stamps on a bead it
// creates under bd.IssueKey("sp:<epic>", title), recomputed for the bead's
// own epic label and title (keptKeyLabel: the CSV escaping and the sha256
// form past 200 bytes), or its form before sink.Label where that is
// consulted (hasKeptKeyLabel). A plain task or a kept-finding bead may carry
// an entry line too; neither has that key.
// nitOnlyFixBead is the creation key label of a Nit or FYI fix bead the run
// filed under the active epic, "" for any other bead: the one permitted key,
// derived from that epic and the bead's title (never another sp: label's: a
// bead filed under one epic can carry another's run label), carried with
// the epic's run label, no ledger-entry link (entry-linked work is severe by
// definition), and Covers lines the filing wrote from its work items, every
// one Nit or FYI. The title is no evidence. No active epic: no drop.
func nitOnlyFixBead(r treeRow, epic string) string {
	if epic == "" || r.Entry != "" || len(r.Covers) == 0 ||
		!slices.ContainsFunc(structuralFixPrefixes, func(p string) bool { return strings.HasPrefix(r.Title, p) }) {
		return ""
	}
	key, ok := hasKeptKeyLabel(r.Labels, issueKeyID("sp:"+epic, r.Title))
	if !slices.Contains(r.Labels, "sp:"+epic) || !ok {
		return ""
	}
	for _, c := range r.Covers {
		if !strings.HasPrefix(c, "[Nit]") && !strings.HasPrefix(c, "[FYI]") {
			return ""
		}
	}
	return key
}

// runFixKey is the creation key label of a fix bead the run's fix loop filed
// (a structural fix prefix, and the key label bd.IssueKey stamps for its
// title under its epic, in either form: hasKeptKeyLabel), "" for any other
// bead.
func runFixKey(r treeRow) string {
	if !slices.ContainsFunc(structuralFixPrefixes, func(p string) bool { return strings.HasPrefix(r.Title, p) }) {
		return ""
	}
	for _, l := range r.Labels {
		epic, ok := strings.CutPrefix(l, "sp:")
		if !ok || strings.Contains(epic, ":") {
			continue
		}
		if k, ok := hasKeptKeyLabel(r.Labels, issueKeyID("sp:"+epic, r.Title)); ok {
			return k
		}
	}
	return ""
}

func fixLoopBead(r treeRow) bool {
	return r.Entry != "" && runFixKey(r) != ""
}

// issueKeyID is the ID of bd.IssueKey(label, title): its parts joined, as
// wf.KeyOf joins them.
func issueKeyID(label, title string) string { return "bd/" + label + "/" + title }

// onlyOwnPrereqs is true when every open prerequisite is the run's own
// blocker: the unlanded close can then close it and the bead.
func onlyOwnPrereqs(ps []openPrereq) bool {
	for _, p := range ps {
		if !p.Owned {
			return false
		}
	}
	return true
}

// depsClosed is true when every dependency of r is a closed bead of the tree;
// one outside the tree is unknown, so r is not counted ready.
func depsClosed(r treeRow, byID map[string]treeRow) bool {
	for _, d := range r.Deps {
		if dep, ok := byID[d]; !ok || dep.Status != "closed" {
			return false
		}
	}
	return true
}

// parkTaskEffects parks each task of the plan, keyed by kind and id, each
// only while unassigned.
func parkTaskEffects(p codeParkPlan) []wf.Effect {
	var effs []wf.Effect
	for _, it := range append(slices.Clone(p.Items), p.Dropped...) {
		effs = append(effs, parkBeadEffect(wf.KeyOf("park", it.Kind, it.ID), ParkSpec{ID: it.ID, Kind: it.Kind, Step: "ParkTasks", Reason: it.Reason, Unclaimed: it.Unclaimed, Key: it.Key, Epic: p.Epic}))
	}
	return effs
}

// partialRound turns a blocked round into a partial one once at least one
// task of the launch landed (fix-loop-depth.md §7); nothing landed stays
// blocked, and the run stops as before.
func partialRound(out codeRoundOut) codeRoundOut {
	if out.Round == roundBlocked && len(out.Completed) > 0 {
		out.Round = roundPartial
	}
	return out
}

// RefixRoundCap is how many times a blocked task with open dependents goes
// back to the fix loop, per task: the depth's two fix iterations. Past it the
// task is parked as task-redesign and Code hands off partial: the step after
// the fix loop is a redesign.
const RefixRoundCap = 2

// refixScript sends blocked task $1 back to the fix loop (its re-fix $2). It
// acts only on the blocker beads run $3 filed for the task (run_blockers,
// with bound blocker key ID $4 for the ones filed before the record): any
// other blocker (a person's, one shared with other tasks) stays as it is. While such a blocker is open, the cause it recorded (the
// build output tail, the rebase's or Triage's reason) goes on the task as a
// comment, once, which the re-dispatched implementer reads with bd comments,
// and the blocker is closed. Then the task is labelled refixLabelPrefix+$2
// (its own re-fix count) and each of those blockers is retired: its record
// marked retired, merged into its metadata, and, for one filed before the
// record, its key label removed, so the next block files a fresh bead with
// its own cause. Every step is safe to repeat, so a retry after any failure
// finishes the work. A task with no blocker of this run left is done: exit 0.
const refixScript = keyLabelSH + runBlockersSH + `set -o pipefail
id=$1 n=$2 run=$3 key=$(keylabel "$4")
retire_dir=$(mktemp -d) || exit 1
trap 'rm -rf "$retire_dir"' EXIT
mine=$(run_blockers "$id" "$run" "$4" 2>"$retire_dir/err") || { rc=$?; if [ "$rc" = 3 ]; then echo "refix: $id left as it is: $(cat "$retire_dir/err")"; exit 0; fi; echo "refix: $id's blockers unreadable (exit $rc): $(cat "$retire_dir/err")" >&2; exit 1; }
mine=$(printf '%s' "$mine" | jq -c '[.[] | select((.dependency_type // "blocks") == "blocks")]') || exit 1
[ "$(printf '%s' "$mine" | jq 'length')" != 0 ] || { echo "refix: $id has no blocker of this run"; exit 0; }
open=$(printf '%s' "$mine" | jq -c '[.[] | select(.status != "closed")]') || exit 1
if [ "$(printf '%s' "$open" | jq 'length')" != 0 ]; then
  said=$(bd comments "$id" --json | jq --arg p "refix $n:" 'any(.[]?; (.text // "") | startswith($p))') || { echo "refix: cannot read comments of $id" >&2; exit 1; }
  if [ "$said" != true ]; then
    cause=$(printf '%s' "$open" | jq -r '` + spDataJQ + ` .[] | "\(.id): \(spdata.cause // .description // "")"')
    bd comments add "$id" "refix $n: an earlier attempt of this task was blocked, and open tasks depend on it, so it is not parked: it is dispatched again. Clear the cause its blocker recorded:
$cause" >/dev/null || { echo "refix: comment on $id failed" >&2; exit 1; }
  fi
  for b in $(printf '%s' "$open" | jq -r '.[].id'); do
    bd close "$b" --reason "refix $n: $id goes back to the fix loop with this cause" >/dev/null || { echo "refix: closing $b failed" >&2; exit 1; }
  done
fi
bd update "$id" --add-label "` + refixLabelPrefix + `$n" >/dev/null || { echo "refix: labelling $id failed" >&2; exit 1; }
for b in $(printf '%s' "$mine" | jq -r '.[].id'); do
  row=$(bd show "$b" --json | jq -c '(if type == "array" then .[0] else . end)') || { echo "refix: cannot read $b" >&2; exit 1; }
  if printf '%s' "$row" | jq -e '` + spDataJQ + ` spdata != null' >/dev/null; then
    printf '%s' "$row" | jq -c '` + spDataJQ + ` (.metadata // {}) + {sp_data: (spdata + {retired: true})}' > "$retire_dir/m.json" || exit 1
    bd update "$b" --metadata "@$retire_dir/m.json" >/dev/null || { echo "refix: retiring $b failed" >&2; exit 1; }
  else
    bd update "$b" --remove-label "$key" >/dev/null || { echo "refix: retiring $b failed" >&2; exit 1; }
  fi
done
echo "refix $id"`

// refixFactsScript prints, for each open work task of epic $1, its open
// blocks-prerequisites (inside the epic's tree or not) with ownership: owned
// when the bead is run $4's own blocker of that task (blockerof: by its
// record; one filed before the record by its exact match under the bound
// blocker key ID $2<id>$3). A blocker of an earlier run (a successor's or
// fork's predecessor) is not owned. The cause is the record's (a pre-record
// blocker's Cause line); the prerequisites are the implementer's
// "prerequisite: <id>" lines in the record's cause, which its prompt asks
// for (a pre-record blocker's anywhere in its description, as before).
const refixFactsScript = keyLabelSH + `set -o pipefail
ids=$(bd list --label "sp:$1" --all --limit 0 --json | jq -r '.[] | select(.status == "open") | .id') || exit 1
for id in $ids; do
  k=$(keylabel "$2$id$3")
  bd dep list "$id" --json | jq -c --arg id "$id" --arg run "$4" --arg k "$k" '` + spDataJQ + ` {($id): [.[] | select(.dependency_type == "blocks" and .status != "closed") | spdata as $s | (if $s != null then ($s.cause // "") else (.description // "") end) as $text | (if $s != null then $text else ([$text | match("(?m)^Cause: (.*)$") | .captures[0].string] | first // "") end) as $cause | {id, owned: blockerof($id; $run; $k), cause: ($cause | split("\n") | first // ""), prereqs: [$text | match("(?m)^prerequisite: (\\S+)\\s*$"; "g") | .captures[0].string], opened: (.created_at // "")}]}' || { rc=$?; echo "refix-facts: cannot read $id (exit $rc)" >&2; exit 1; }
done | jq -cs 'add // {}'`

// refixFacts is RefixPlan's and ParkTasks's read of the open tasks'
// prerequisites (refixFactsScript).
func refixFacts() wf.Observation[shell.Result] {
	before, after, _ := strings.Cut(blockerKeyID(), "{id}")
	return shell.Observe(shell.RunWith("bash", "-c", refixFactsScript, "refix-facts", wf.Template("{epic}"), before, wf.Template(after), wf.Template("{run}")).InTemplate(wf.Template("{integrationWorktree}")))
}

// parsePrereqs decodes refixFactsScript's output; a failed or garbled read is
// an error, never "no prerequisites".
func parsePrereqs(r shell.Result) (map[string][]openPrereq, error) {
	if r.Exit != 0 {
		return nil, fmt.Errorf("refix-facts exited %d: %s", r.Exit, strings.TrimSpace(r.Stderr))
	}
	m := map[string][]openPrereq{}
	if err := json.Unmarshal([]byte(r.Stdout), &m); err != nil {
		return nil, fmt.Errorf("refix-facts: %w", err)
	}
	return m, nil
}

// progressRead is RefixPlan's and ParkTasks's read of the code progress
// ledger, whose merge records are the durable evidence of landed tasks.
func progressRead() progressReads {
	return progressLedgerRead(ProgressLedgerPath, "{integrationWorktree}")
}

// refixDecision is RefixPlan's next step.
type refixDecision int

const (
	refixReadyAgain refixDecision = iota // work is ready: back to the round
	refixAgain                           // a task goes back to the fix loop
	refixStop                            // blocked with nothing landed: stop blocked
	refixPark                            // ask the ParkGate, then park and hand off
	refixUnland                          // close the unlanded fix beads; their findings go back to the fix loop
)

// refixStep decides RefixPlan's route: ready work goes round again; a re-fix
// comes before the nothing-landed stop (a first task that blocks with
// dependents is re-fixed); a blocked round with nothing landed in the epic
// stops blocked, unless the finish build already went red (finishReds > 0):
// then its blocked fix is a partial hand-off, never CodeBlocked.
func refixStep(p codeParkPlan, round codeRound, finishReds int) refixDecision {
	switch {
	case len(p.Ready) > 0:
		return refixReadyAgain
	case len(p.Refix) > 0:
		return refixAgain
	case len(p.Unlanded) > 0:
		return refixUnland
	case round == roundBlocked && p.EpicLanded == 0 && finishReds == 0:
		return refixStop
	}
	return refixPark
}

// unlandedScript closes fix bead $1 unlanded: the cause (stdin, one line)
// goes into the bead's record as notLanded (merged into its metadata), which
// the fix loop's settlement and work items read for the finding's re-plan;
// then run $2's own blocker of it (run_blockers, bound blocker key ID $3 for
// the ones filed before the record) is closed, and the bead. A bead filed
// before the record is given one built from its prefix lines (covers, its
// entry line) with jq, so nothing reads it from text again; its description
// is never edited. It revalidates first and writes nothing when the bead
// moved since planning: assigned, an open work-task dependent, or an open
// prerequisite the run does not own (the next plan sees the change). A close
// that still fails is undone: the blocker reopened and the metadata
// restored. A closed bead is left alone, and a bead whose record already
// says so is not written again.
const unlandedScript = keyLabelSH + runBlockersSH + `set -o pipefail
id=$1 run=$2 key=$(keylabel "$3")
cause=$(tr '\n' ' ')
first='(if type == "array" then .[0] else . end)'
show=$(bd show "$id" --json) || exit 1
row=$(printf '%s' "$show" | jq -c "$first") || exit 1
status=$(printf '%s' "$row" | jq -er ".status") || exit 1
[ "$status" = closed ] && exit 0
skip() { echo "unlanded: $id left as it is: $1"; exit 0; }
[ "$status" = open ] || skip "status $status"
who=$(printf '%s' "$row" | jq -r ".assignee // \"\"") || exit 1
[ -z "$who" ] || skip "assigned to $who"
deps=$(bd dep list "$id" --direction=up -t blocks --json | jq -r '[.[] | select(.status != "closed" and (.issue_type // "") != "epic" and (.issue_type // "") != "gate" and (((.labels // []) - ["blocker","sp:review","sp:gate","human-gate","human"]) == (.labels // [])))] | map(.id) | join(" ")') || exit 1
[ -z "$deps" ] || skip "open dependents $deps"
held=$(bd dep list "$id" -t blocks --json | jq -r --arg id "$id" --arg run "$run" --arg k "$key" '` + spDataJQ + ` [.[] | select(.status != "closed" and (blockerof($id; $run; $k) | not))] | map(.id) | join(" ")') || exit 1
[ -z "$held" ] || skip "held by $held, which the run does not own"
blockers=$(run_blockers "$id" "$run" "$3") || { rc=$?; [ "$rc" != 3 ] || skip "its blockers are uncertain"; exit 1; }
blockers=$(printf '%s' "$blockers" | jq -c '[.[] | select(.status != "closed")]') || exit 1
taken=$(printf '%s' "$blockers" | jq -r '[.[] | select((.assignee // "") != "") | "\(.id) (\(.assignee))"] | join(" ")') || exit 1
[ -z "$taken" ] || skip "its blocker is assigned: $taken"
ids=$(printf '%s' "$blockers" | jq -r '.[].id') || exit 1
tmp=$(mktemp -d) || exit 1
trap 'rm -rf "$tmp"' EXIT
printf '%s' "$row" | jq -c '.metadata // {}' > "$tmp/old.json" || exit 1
printf '%s' "$cause" > "$tmp/cause" || exit 1
printf '%s' "$row" | jq -c --rawfile raw "$tmp/cause" '` + spDataJQ + `
  ($raw | sub("^\\s+"; "") | sub("\\s+$"; "")) as $c | (.description // "") as $d
  | (spdata // {v: 1, kind: "` + spKindFix + `",
      covers: [$d | match("(?m)^Covers: (.+)$"; "g") | .captures[0].string],
      entry: ([$d | match("(?m)^entry: ([0-9a-f]{12})(?: seq: ([0-9]+))?[ \t]*$") | {ref: .captures[0].string, seq: ((.captures[1].string // "0") | tonumber)}] | first)}
     | with_entries(select(.value != null and .value != []))) as $s
  | if $s.notLanded == $c then empty else (.metadata // {}) + {sp_data: ($s + {notLanded: $c})} end' > "$tmp/new.json" || exit 1
edited= closed=
undo() {
  for b in $closed; do bd reopen "$b" >/dev/null 2>&1 || echo "unlanded: could not reopen $b" >&2; done
  if [ -n "$edited" ]; then bd update "$id" --metadata "@$tmp/old.json" >/dev/null 2>&1 || echo "unlanded: could not restore $id's metadata" >&2; fi
  echo "unlanded: $1; undone" >&2
  exit 1
}
if [ -s "$tmp/new.json" ]; then
  bd update "$id" --metadata "@$tmp/new.json" >/dev/null || undo "recording $id's cause failed"
  edited=1
fi
for b in $ids; do
  bd close "$b" --reason "its task $id goes back to its finding for a re-plan" >/dev/null || undo "closing blocker $b failed"
  closed="$closed $b"
done
bd close "$id" --reason "not landed: its fix needs a re-plan; the finding goes back to the fix loop" >/dev/null || undo "closing $id failed"`

// unlandedLinePrefix starts the "not landed:" line unlandedScript added to a
// fix bead before the record; legacyBeadData reads it, read-only.
const unlandedLinePrefix = "not landed: "

// unlandedEffects closes each Unlanded fix bead of p, keyed by the bead.
func unlandedEffects(p codeParkPlan) []wf.Effect {
	var effs []wf.Effect
	for _, it := range p.Unlanded {
		effs = append(effs, unlandedEffect(it.ID, it.Cause))
	}
	return effs
}

// unlandedEffect runs unlandedScript for fix bead id with its cause.
func unlandedEffect(id, cause string) wf.Effect {
	return shell.Effect(wf.KeyOf("unlanded", id), shell.RunWith("bash", "-c", unlandedScript, "unlanded", id, wf.Template("{run}"), blockerKeyText(id)).WithStdin(cause).InTemplate(wf.Template("{integrationWorktree}")))
}

// refixEffects sends each Refix task of p back to the fix loop, keyed by the
// task and its attempt.
func refixEffects(p codeParkPlan) []wf.Effect {
	var effs []wf.Effect
	for _, it := range p.Refix {
		n := strconv.Itoa(it.Attempt)
		effs = append(effs, refixEffect(wf.KeyOf("refix", it.ID, n), it.ID, n))
	}
	return effs
}

// refixEffect runs refixScript for task id, attempt n, on this run's blocker
// key ID for it (blockerKeyID with the task's id; {run} binds the run): the
// script computes the label.
func refixEffect(key wf.Key, id, n string) wf.Effect {
	return shell.Effect(key, shell.RunWith("bash", "-c", refixScript, "refix", id, n, wf.Template("{run}"), blockerKeyText(id)).InTemplate(wf.Template("{integrationWorktree}")))
}

func blockerKeyText(id string) wf.Text {
	prefix, suffix, _ := strings.Cut(blockerKeyID(), "{id}/{run}")
	return wf.TextOf(prefix, id, "/", wf.Template("{run}"), suffix)
}
