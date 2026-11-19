package superauto

import (
	"slices"
	"strings"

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

// codeParkPlan is ParkTasks's output: the tasks to park, in id order, how
// many landed, and the work tasks that are ready now (open, unassigned, every
// dependency closed): when there is one the round is not done, and nothing is
// parked.
type codeParkPlan struct {
	Items  []codeParkItem `json:"items"`
	Landed int            `json:"landed"`
	Ready  []string       `json:"ready"`
}

// planParking lists the tasks to park after a partial round, from the
// tracker's current facts. Only open, unassigned work tasks are parked: one the
// round left blocked or quarantined is task-blocked; one whose
// blocks-dependency closure reaches a stuck task (an open one the round left
// blocked, or one held outside the run; closed prerequisites end the walk) is
// task-stranded. Anything else (assigned, settled, or with no path to a stuck
// task) is left alone; if one of those is ready, the plan lists it in Ready
// and parks nothing, since the round has work left.
func planParking(round codeRoundOut, tree []treeRow) codeParkPlan {
	blocked := append(slices.Clone(round.Escalated), round.Parked...)
	slices.Sort(blocked)
	blocked = slices.Compact(blocked)
	plan := codeParkPlan{Items: []codeParkItem{}, Landed: len(round.Completed), Ready: []string{}}
	byID := map[string]treeRow{}
	for _, r := range tree {
		byID[r.ID] = r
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
	for _, r := range tree {
		if !workTask(r) || r.Status != "open" || slices.Contains(round.Completed, r.ID) {
			continue
		}
		if r.Assignee != "" {
			continue // someone's: never parked by the run, blocked or not
		}
		if slices.Contains(blocked, r.ID) {
			plan.Items = append(plan.Items, codeParkItem{ID: r.ID, Kind: ParkTaskBlocked, Unclaimed: true,
				Reason: "blocked after its Triage repair attempt; its blocker bead (bd dep list " + r.ID + ") names the cause"})
			continue
		}
		if b := behind(r.ID); len(b) > 0 {
			plan.Items = append(plan.Items, codeParkItem{ID: r.ID, Kind: ParkTaskStranded, Unclaimed: true,
				Reason: "stranded behind " + strings.Join(b, ", ")})
		} else if depsClosed(r, byID) {
			plan.Ready = append(plan.Ready, r.ID)
		}
	}
	if len(plan.Ready) > 0 {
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
