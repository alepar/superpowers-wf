package superauto

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"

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
}

// parkable reports whether the plan may park its items and carry on: nothing
// is ready, and no task goes back to the fix loop.
func (p codeParkPlan) parkable() bool {
	return len(p.Ready) == 0 && len(p.Refix) == 0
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
	return planParkingWith(round, tree, nil, nil)
}

// planParkingWith is planParking over the run's facts: prereqs maps each open
// task to its open prerequisites with ownership (refixFactsScript), and merged
// is the set of tasks the progress ledger records as merged. A nil prereqs
// judges dispatch by the tree alone; EpicLanded counts only merged tasks.
func planParkingWith(round codeRoundOut, tree []treeRow, prereqs map[string][]openPrereq, merged map[string]bool) codeParkPlan {
	blocked := append(slices.Clone(round.Escalated), round.Parked...)
	slices.Sort(blocked)
	blocked = slices.Compact(blocked)
	plan := codeParkPlan{Items: []codeParkItem{}, Landed: len(round.Completed), Ready: []string{}}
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
			slices.Contains(blocked, r.ID) && len(dependents[r.ID]) > 0 && refixCount(r) < RefixRoundCap && dispatchable(r) {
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
		if refix[r.ID] {
			deps := slices.Sorted(slices.Values(dependents[r.ID]))
			plan.Refix = append(plan.Refix, codeRefixItem{ID: r.ID, Attempt: refixCount(r) + 1,
				Reason: "blocked with open dependents (" + strings.Join(deps, ", ") + "): back to the fix loop with its blocker's cause"})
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
	if !plan.parkable() {
		slices.Sort(plan.Ready)
		plan.Items = []codeParkItem{}
		return plan
	}
	slices.SortFunc(plan.Items, func(a, b codeParkItem) int { return strings.Compare(a.ID, b.ID) })
	return plan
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
	for _, it := range p.Items {
		effs = append(effs, parkBeadEffect(wf.KeyOf("park", it.Kind, it.ID), ParkSpec{ID: it.ID, Kind: it.Kind, Step: "ParkTasks", Reason: it.Reason, Unclaimed: it.Unclaimed}))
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
// acts only on the blocker beads this run filed for the task, by their key
// label $3: any other blocker (a person's, one shared with other tasks)
// stays as it is. While such a blocker is open, the cause it recorded (the
// build output tail, the rebase's or Triage's reason) goes on the task as a
// comment, once, which the re-dispatched implementer reads with bd comments,
// and the blocker is closed. Then the task is labelled refixLabelPrefix+$2
// (its own re-fix count) and each of those blockers is retired (key label
// removed, so the next block files a fresh bead with its own cause). The key
// stays until its bead is closed, and every step is safe to repeat, so a
// retry after any failure finishes the work. A task with no blocker of this
// run left is done: exit 0.
const refixScript = `set -o pipefail
id=$1 n=$2 key=$3
deps=$(bd dep list "$id" --json) || { echo "refix: cannot read $id" >&2; exit 1; }
mine=$(printf '%s' "$deps" | jq -c --arg k "$key" '[.[] | select(.dependency_type == "blocks" and ((.labels // []) | index($k)) != null)]') || exit 1
[ "$(printf '%s' "$mine" | jq 'length')" != 0 ] || { echo "refix: $id has no blocker of this run"; exit 0; }
open=$(printf '%s' "$mine" | jq -c '[.[] | select(.status != "closed")]') || exit 1
if [ "$(printf '%s' "$open" | jq 'length')" != 0 ]; then
  said=$(bd comments "$id" --json | jq --arg p "refix $n:" 'any(.[]?; (.text // "") | startswith($p))') || { echo "refix: cannot read comments of $id" >&2; exit 1; }
  if [ "$said" != true ]; then
    cause=$(printf '%s' "$open" | jq -r '.[] | "\(.id): \(.description // "")"')
    bd comments add "$id" "refix $n: an earlier attempt of this task was blocked, and open tasks depend on it, so it is not parked: it is dispatched again. Clear the cause its blocker recorded:
$cause" >/dev/null || { echo "refix: comment on $id failed" >&2; exit 1; }
  fi
  for b in $(printf '%s' "$open" | jq -r '.[].id'); do
    bd close "$b" --reason "refix $n: $id goes back to the fix loop with this cause" >/dev/null || { echo "refix: closing $b failed" >&2; exit 1; }
  done
fi
bd update "$id" --add-label "` + refixLabelPrefix + `$n" >/dev/null || { echo "refix: labelling $id failed" >&2; exit 1; }
for b in $(printf '%s' "$mine" | jq -r '.[].id'); do
  bd update "$b" --remove-label "$key" >/dev/null || { echo "refix: retiring $b failed" >&2; exit 1; }
done
echo "refix $id"`

// refixFactsScript prints, for each open work task of epic $1, its open
// blocks-prerequisites (inside the epic's tree or not) with ownership: owned
// when the bead carries this run's blocker key for that task ($2<id>$3).
const refixFactsScript = `set -o pipefail
ids=$(bd list --label "sp:$1" --all --limit 0 --json | jq -r '.[] | select(.status == "open") | .id') || exit 1
out='{}'
for id in $ids; do
  deps=$(bd dep list "$id" --json) || { echo "refix-facts: cannot read $id" >&2; exit 1; }
  out=$(printf '%s' "$deps" | jq -c --argjson o "$out" --arg id "$id" --arg k "$2$id$3" '$o + {($id): [.[] | select(.dependency_type == "blocks" and .status != "closed") | {id, owned: (((.labels // []) | index($k)) != null)}]}') || exit 1
done
printf '%s\n' "$out"`

// refixFacts is RefixPlan's and ParkTasks's read of the open tasks'
// prerequisites (refixFactsScript).
func refixFacts() wf.Observation[shell.Result] {
	before, after, _ := strings.Cut(blockerKeyLabel(), "{id}")
	return shell.Observe(shell.Run("bash", "-c", refixFactsScript, "refix-facts", "{epic}", before, after).In("{integrationWorktree}"))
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
// ledger, whose code-merge lines are the durable evidence of landed tasks.
func progressRead() wf.Observation[shell.Result] {
	return shell.Observe(shell.Run("bash", "-c", receiptReadScript, "progress", inRecords("{codeProgressPath}")).In("{integrationWorktree}"))
}

// refixDecision is RefixPlan's next step.
type refixDecision int

const (
	refixReadyAgain refixDecision = iota // work is ready: back to the round
	refixAgain                           // a task goes back to the fix loop
	refixStop                            // blocked with nothing landed: stop blocked
	refixPark                            // ask the ParkGate, then park and hand off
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
	case round == roundBlocked && p.EpicLanded == 0 && finishReds == 0:
		return refixStop
	}
	return refixPark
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
// key label for it (blockerKeyLabel with the task's id; {run} binds the run).
func refixEffect(key wf.Key, id, n string) wf.Effect {
	return shell.Effect(key, shell.Run("bash", "-c", refixScript, "refix", id, n, strings.ReplaceAll(blockerKeyLabel(), "{id}", id)).In("{integrationWorktree}"))
}
