package superauto

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// A repair whose scope-graded proposal was not accepted, by its spent state
// (sw-tu03): scope grading ends a run only when nothing is in scope
// (sw-cl86). When the repair agent is refused twice or reports blocked
// after a redirect, or the redirect budget is spent, the spent state writes
// the operations the grade kept, if they form a valid graph on their own,
// and records the rest as open; then it takes its ordinary route (back to
// the level's next fix round, or the recorded gap). Only a grade that kept
// nothing stops the design.

// scopeGraphKeptReason marks the record of a redirect whose kept operations
// were written without the revision; scopeGraphUnwrittenReason, one whose
// kept operations were not a valid graph on their own, so nothing was.
const (
	scopeGraphKeptReason      = "scope redirect revision was not accepted: the operations the grade kept were written; the replaced and deferred work is recorded as open"
	scopeGraphUnwrittenReason = "scope redirect revision was not accepted and the kept operations are not a valid graph on their own: nothing was written; the whole proposal is recorded as open"
)

// scopeKeeper is a scoped graph writer as its spent state sees it.
type scopeKeeper interface {
	// keepPending reports whether the writer has a grade no write or keep
	// has settled: the agent failed after it was graded.
	keepPending(c wf.Ctx) bool
	// keepDecide is what the spent state does with that grade.
	keepDecide(c wf.Ctx, tree gateTree, cause string) scopeKeepOut
	// keepEffects are the decision's writes, record and settlement.
	keepEffects(c wf.Ctx, o scopeKeepOut) []wf.Effect
	// keepVerify checks the tree after the kept writes.
	keepVerify(c wf.Ctx, tree gateTree, o scopeKeepOut) error
}

// scopeKeepers is the writers whose failures one spent state routes. The
// spent state is built first; each writer adds itself when it is built.
type scopeKeepers struct{ list []scopeKeeper }

func (k *scopeKeepers) add(w scopeKeeper) {
	if k != nil {
		k.list = append(k.list, w)
	}
}

// pending is the writer with an unsettled grade, and its index.
func (k *scopeKeepers) pending(c wf.Ctx) (scopeKeeper, int) {
	if k == nil {
		return nil, -1
	}
	for i, w := range k.list {
		if w.keepPending(c) {
			return w, i
		}
	}
	return nil, -1
}

// scopeKeepOut is a spent state's decision on an unsettled grade.
type scopeKeepOut struct {
	Keeper int `json:"keeper"`
	// Stop: the grade kept nothing; the design stops.
	Stop bool `json:"stop,omitempty"`
	// Plan is the kept subset to write; empty when nothing is written.
	Plan      designGraphPlan `json:"plan"`
	Root      string          `json:"root,omitempty"`
	Candidate string          `json:"candidate,omitempty"`
	Record    string          `json:"record,omitempty"`
	// Note is what the design ledger entry says about it.
	Note string `json:"note,omitempty"`
}

func (o scopeKeepOut) writes() bool {
	return !o.Stop && len(o.Plan.Ops)+len(o.Plan.Drop) != 0
}

// keptGraphPlan is the operations of p the partition kept.
func keptGraphPlan(p designGraphPlan, kept []string) designGraphPlan {
	out := designGraphPlan{Parent: p.Parent, RecordBinding: p.RecordBinding, Ops: []designGraphOp{}}
	for _, op := range p.Ops {
		if slices.Contains(kept, graphOperationID(op)) {
			out.Ops = append(out.Ops, op)
		}
	}
	for _, id := range p.Drop {
		if slices.Contains(kept, "drop-task:"+id) {
			out.Drop = append(out.Drop, id)
		}
	}
	return out
}

// graphPlanIDs is every operation ID of p, in order.
func graphPlanIDs(p designGraphPlan) []string {
	var ids []string
	for _, op := range p.Ops {
		ids = append(ids, graphOperationID(op))
	}
	for _, edit := range p.SpecEdits {
		ids = append(ids, "edit-spec:"+edit.Path)
	}
	for _, id := range p.Drop {
		ids = append(ids, "drop-task:"+id)
	}
	return ids
}

// scopeKeptOpen is the open record's items: the replaced and deferred work,
// and the kept work too when nothing was written.
func scopeKeptOpen(plan designGraphPlan, partition *ScopeGradePartition, why string, written bool) []ScopeGradeUngraded {
	var open []ScopeGradeUngraded
	replacement := func(id string) string {
		for _, group := range partition.Groups {
			if slices.Contains(group.Replaced, id) {
				return group.Replacement + " (check: " + group.DirectCheck + ")"
			}
		}
		return partition.Replacement + " (check: " + partition.DirectCheck + ")"
	}
	for _, id := range graphPlanIDs(plan) {
		switch {
		case slices.Contains(partition.Kept, id):
			if !written {
				open = append(open, ScopeGradeUngraded{ID: id, Reason: why + "; kept by the grade, not written: the kept operations are not a valid graph on their own"})
			}
		case slices.Contains(partition.Deferred, id):
			reason := why + "; not written, deferred by the grade"
			for _, d := range partition.Deferrals {
				if d.ID == id {
					reason += fmt.Sprintf(": prerequisite %s, reason %s, re-entry %s", d.Prerequisite, d.Reason, d.Reentry)
				}
			}
			open = append(open, ScopeGradeUngraded{ID: id, Reason: reason})
		default:
			open = append(open, ScopeGradeUngraded{ID: id, Reason: why + "; not written, the grader asked to replace it: " + replacement(id)})
		}
	}
	return open
}

func (w scopeGraphWriter[S]) keepPending(c wf.Ctx) bool {
	return c.Count(w.graded) > c.Count(w.gradedSettled)
}

func (w scopeGraphWriter[S]) keepDecide(c wf.Ctx, tree gateTree, cause string) scopeKeepOut {
	capture, receipt := wf.ComputedOf(c, w.Prepare), wf.ChildResult(c, w.grade).Receipt
	partition := receipt.Partition
	if receipt.Route != "redirect" || partition == nil || len(partition.Kept) == 0 {
		return scopeKeepOut{Stop: true}
	}
	why := "the redirected revision was not accepted"
	if cause = strings.Join(strings.Fields(cause), " "); cause != "" {
		why += " (" + truncateRunes(cause, scopeGradeTextBytes) + ")"
	} else {
		why += " (the scope redirect budget was spent)"
	}
	out := scopeKeepOut{Root: capture.Root, Candidate: receipt.CandidateID}
	kept := keptGraphPlan(capture.Plan, partition.Kept)
	invalid := ""
	switch {
	case len(capture.Plan.SpecEdits) != 0:
		invalid = "the proposal carries spec edits, which are written only with an approved revision"
	case len(kept.Ops)+len(kept.Drop) == 0:
		invalid = "the kept operations are not in the graded proposal"
	case !maps.Equal(tree.prints(), capture.Before.Prints):
		invalid = "the tracker changed since the proposal was graded"
	default:
		if err := scopeGraphPlanRefusal(w, kept, tree, c); err != nil {
			invalid = err.Error()
		}
	}
	reason := scopeGraphKeptReason
	if invalid == "" {
		out.Plan = kept
		out.Note = fmt.Sprintf("scope redirect: %s; wrote the kept operations %s, the rest is recorded as open", why, strings.Join(graphPlanIDs(kept), ", "))
	} else {
		reason = scopeGraphUnwrittenReason
		why += "; the kept operations are not a valid graph on their own: " + truncateRunes(invalid, scopeGradeTextBytes)
		out.Note = "scope redirect: " + why + "; nothing written, the whole proposal is recorded as open"
	}
	record := scopeGateOutput{Receipt: ScopeGradeReceipt{CandidateID: receipt.CandidateID, Head: receipt.Head, Checkpoint: receipt.Checkpoint,
		Route: "proceed", Open: scopeKeptOpen(capture.Plan, partition, why, invalid == "")}, Reason: reason}
	raw, _ := json.Marshal(record)
	out.Record = string(raw)
	return out
}

func (w scopeGraphWriter[S]) keepEffects(c wf.Ctx, o scopeKeepOut) []wf.Effect {
	var effects []wf.Effect
	if o.writes() {
		effects = append(effects, designGraphEffects(o.Root, o.Candidate, o.Plan)...)
	}
	if o.Record != "" {
		effects = append(effects, scopeKeptRecordEffect(o.Candidate, o.Record))
	}
	return append(effects, w.settle(c)...)
}

func (w scopeGraphWriter[S]) keepVerify(c wf.Ctx, tree gateTree, o scopeKeepOut) error {
	if err := verifyDesignGraphWrite(wf.ComputedOf(c, w.Prepare).Before, tree, o.Plan); err != nil {
		return err
	}
	if w.scope.AllowScope != nil {
		return w.scope.AllowScope(c, tree)
	}
	return nil
}

// settle brings the writer's redirect and grade counts level: nothing of
// that grade is pending any more.
func (w scopeGraphWriter[S]) settle(c wf.Ctx) []wf.Effect {
	var effects []wf.Effect
	for range max(0, c.Count(w.redirects)-c.Count(w.settled)) {
		effects = append(effects, w.settled.Inc())
	}
	for range max(0, c.Count(w.graded)-c.Count(w.gradedSettled)) {
		effects = append(effects, w.gradedSettled.Inc())
	}
	return effects
}

func scopeKeptRecordEffect(candidate, record string) wf.Effect {
	return coverageFileEffect(wf.KeyOf("scope-grade-unapplied", candidate), inRecords("scope-grade/"+candidate+".unapplied.json"), record)
}

// scopeKeepDeclared is the declared form of a keep that writes, for the
// edge into the kept read-back; scopeKeepRecordDeclared, of one that only
// records, for the ordinary routes.
func scopeKeepDeclared(epic string) []wf.Effect {
	return append(designGraphDeclared(epic), scopeKeepRecordDeclared()...)
}

func scopeKeepRecordDeclared() []wf.Effect {
	return []wf.Effect{scopeKeptRecordEffect("{scopeCandidate}", "")}
}
