package superauto

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
)

// The design loop's propose, cross-check, apply round (fix-loop-depth §2):
// FixPropose writes a fix plan for every open finding and changes nothing;
// FixCrossCheck, a fresh reviewer, reads the plan against every finding the
// ledger already holds fixed or dissolved and lists the planned fixes that
// would bring one back; Fix applies the plan only when nothing conflicts. A
// conflict is an early step-back (ConflictStepBack) while the cycle has one
// left; otherwise, or when the step-back finds no design change, it is an
// impasse: the conflicting fixes are dropped from the plan and their findings
// escalated for a decision.

// The records the round writes; each round overwrites them (the fix and the
// step-back read the current round's).
const (
	designFixPlanPath       = "design-fix-plan.json"
	designFixConflictsPath  = "design-fix-conflicts.md"
	designFixRefusalsPath   = "design-fix-refusals.md"
	designCrossCheckOffPath = "design-fix-cross-check-round-{round}" + degradedNoteSuffix
)

// conflictRoute is FixConflicts' decision.
type conflictRoute string

const (
	conflictApply    conflictRoute = "apply"
	conflictStepBack conflictRoute = "step-back"
	conflictImpasse  conflictRoute = "impasse"
)

// fixImpasseOut is FixImpasse's output: the ledger with the conflicting
// findings escalated and the plan without their fixes.
type fixImpasseOut struct {
	Ledger Ledger  `json:"ledger"`
	Plan   fixPlan `json:"plan"`
	// Round and Refused are the code loop's memory of the round's refused
	// fixes, read by the next refusal (impasseSplit).
	Round   int            `json:"round,omitempty"`
	Refused []planConflict `json:"refused,omitempty"`
}

// impasseSplit splits a code round's conflicts (fix-loop-depth §5): an
// impasse, escalated for a decision, is the same refusal in two consecutive
// rounds after a step-back has run: the same fix reopening the same finding
// for the same cause, which the cross-check judges against the previous
// round's refusals (Repeats; equivalent wording counts, 5b post-cap). Every other conflict is set aside for the round: its fix is not filed
// and its finding stays open, for the next round or the schedule's end.
func impasseSplit(cur, prev []planConflict, prevRound, round int, steppedBack bool) (escalate, setAside []planConflict) {
	for _, c := range cur {
		repeated := c.Repeats && prevRound == round-1 && slices.ContainsFunc(prev, func(p planConflict) bool { return p.Fix == c.Fix && p.Reopens == c.Reopens })
		if steppedBack && repeated {
			escalate = append(escalate, c)
		} else {
			setAside = append(setAside, c)
		}
	}
	return escalate, setAside
}

// impasseRepeats is the conflicts of cur that are impasses (impasseSplit's
// escalated part): the conflict router sends a round with any to the
// impasse before it considers a step-back.
func impasseRepeats(cur, prev []planConflict, prevRound, round int, steppedBack bool) []planConflict {
	esc, _ := impasseSplit(cur, prev, prevRound, round, steppedBack)
	return esc
}

// dropFixes is p without the fixes cs name.
func dropFixes(p fixPlan, cs []planConflict) fixPlan {
	out := fixPlan{Fixes: []plannedFix{}}
	for _, f := range p.Fixes {
		if !slices.ContainsFunc(cs, func(c planConflict) bool { return c.Fix == f.Entry }) {
			out.Fixes = append(out.Fixes, f)
		}
	}
	return out
}

// fixPlan is FixPropose's output: one planned fix per open finding it
// addresses.
type fixPlan struct {
	Fixes []plannedFix `json:"fixes"`
}

// plannedFix is one finding's planned fix: the ledger entry id, the change
// in a sentence or two, and the files it touches.
type plannedFix struct {
	Entry  string   `json:"entry" maxlen:"1000"`
	Change string   `json:"change" maxlen:"7900"`
	Files  []string `json:"files" maxlen:"1000"`
}

// crossCheckOut is FixCrossCheck's output: every planned fix that would
// reopen an earlier fixed or dissolved finding.
type crossCheckOut struct {
	Conflicts []planConflict      `json:"conflicts"`
	Disputes  []fixDisputeVerdict `json:"disputes,omitempty"`
}

// planConflict pairs a planned fix (its entry id) with the earlier entry it
// would reopen, and why.
type planConflict struct {
	Fix     string `json:"fix" maxlen:"2000"`
	Reopens string `json:"reopens" maxlen:"2000"`
	Reason  string `json:"reason" maxlen:"2000"`
	// Repeats is the code cross-check's judgment that this conflict has the
	// same cause as one the previous round refused (equivalent wording
	// counts): only a repeat can be an impasse (fix-loop-depth §5).
	Repeats bool `json:"repeats,omitempty"`
}

// checkFixPlan holds a plan to one fix per entry, each naming its entry and
// its change.
func checkFixPlan(p fixPlan) error {
	seen := map[string]bool{}
	for i, f := range p.Fixes {
		switch {
		case strings.TrimSpace(f.Entry) == "":
			return fmt.Errorf("fix %d names no ledger entry", i+1)
		case strings.TrimSpace(f.Change) == "":
			return fmt.Errorf("fix for %s states no change", f.Entry)
		case seen[f.Entry]:
			return fmt.Errorf("two fixes for %s: one fix per entry", f.Entry)
		}
		seen[f.Entry] = true
	}
	return nil
}

// checkCrossCheck holds every conflict to a fix the plan holds, the entry it
// would reopen and a reason.
func checkCrossCheck(o crossCheckOut, p fixPlan) error {
	for i, c := range o.Conflicts {
		switch {
		case !slices.ContainsFunc(p.Fixes, func(f plannedFix) bool { return f.Entry == c.Fix }):
			return fmt.Errorf("conflict %d names fix %q, which the plan does not hold", i+1, c.Fix)
		case strings.TrimSpace(c.Reopens) == "":
			return fmt.Errorf("conflict %d names no entry it would reopen", i+1)
		case strings.TrimSpace(c.Reason) == "":
			return fmt.Errorf("conflict %d gives no reason", i+1)
		}
	}
	return nil
}

// ConflictCause is the escalation cause of a finding whose planned fix would
// reopen entry: an impasse, a decision for the person (or set aside in an
// autonomous run).
func ConflictCause(reopens, reason string) string {
	return fmt.Sprintf("conflicts with %s: %s", reopens, strings.Join(strings.Fields(reason), " "))
}

// fixImpasse drops the conflicting fixes from the plan and escalates their
// open entries with ConflictCause (the first conflict of each). Entries that
// are no longer open are left as they are.
func fixImpasse(l Ledger, p fixPlan, cs []planConflict) (Ledger, fixPlan) {
	cause := map[string]string{}
	for _, c := range cs {
		if _, ok := cause[c.Fix]; !ok {
			cause[c.Fix] = ConflictCause(c.Reopens, c.Reason)
		}
	}
	out := fixPlan{Fixes: []plannedFix{}}
	for _, f := range p.Fixes {
		if _, ok := cause[f.Entry]; !ok {
			out.Fixes = append(out.Fixes, f)
		}
	}
	for id, why := range cause {
		if e, ok := l.Entry(id); ok && e.Status == StatusOpen {
			if esc, err := Escalate(e, why); err == nil {
				l = l.Update(esc)
			}
		}
	}
	return l, out
}

// renderRefusals is the refusals file: a round's refused fixes, for the
// next round's cross-check.
func renderRefusals(round int, cs []planConflict) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Refused fixes of code fix round %d\n\n", round)
	for _, c := range cs {
		fmt.Fprintf(&b, "- fix for %s would reopen %s: %s\n", c.Fix, c.Reopens, strings.Join(strings.Fields(c.Reason), " "))
	}
	return b.String()
}

// renderConflicts is the conflicts file the early step-back reads.
func renderConflicts(cs []planConflict) string {
	var b strings.Builder
	b.WriteString("# Cross-check conflicts\n\nEach planned fix below would reopen an earlier fixed or dissolved finding.\n\n")
	for _, c := range cs {
		fmt.Fprintf(&b, "- fix for %s would reopen %s: %s\n", c.Fix, c.Reopens, strings.Join(strings.Fields(c.Reason), " "))
	}
	return b.String()
}

// planCoverage holds a plan to the round's work items: the ledger's open
// design entries (the work items DesignFixItems or the ledger exit wrote).
// Every work item gets a fix, and the plan names no other entry.
func planCoverage(p fixPlan, l Ledger) error {
	work := map[string]bool{}
	for _, e := range l.OpenSet(OwnerDesign) {
		work[e.ID] = true
	}
	planned := map[string]bool{}
	var unknown, missing []string
	for _, f := range p.Fixes {
		id := l.canon(f.Entry)
		planned[id] = true
		if !work[id] {
			unknown = append(unknown, f.Entry)
		}
	}
	for id := range work {
		if !planned[id] {
			missing = append(missing, id)
		}
	}
	slices.Sort(missing)
	switch {
	case len(unknown) > 0:
		return fmt.Errorf("the plan names %s, which is not an open work item of this round", strings.Join(unknown, ", "))
	case len(missing) > 0:
		return fmt.Errorf("the plan has no fix for work item %s: plan one fix for every work item in the work items file", strings.Join(missing, ", "))
	}
	return nil
}

// The code loop's plan records (fix-loop-depth §2, commit 5b); each round
// overwrites them.
const (
	codeFixWorkItemsPath = "code-fix-work-items.md"
	codeFixPlanPath      = "code-fix-plan.json"
	codeFixConflictsPath = "code-fix-conflicts.md"
	// codeFixRefusalsPath is the latest impasse round's refused fixes, which
	// the next cross-check reads to judge a repeat.
	codeFixRefusalsPath   = "code-fix-refusals.md"
	codeFixPlanOffPath    = "code-fix-plan-round-{round}" + degradedNoteSuffix
	codeCrossCheckOffPath = "code-fix-cross-check-round-{round}" + degradedNoteSuffix
)

// planCoversItems holds a code plan to the frozen round items: every item
// with a ledger ID gets a fix, and the plan names no other entry.
func planCoversItems(p fixPlan, items []topPunchItem) error {
	work, alias := map[string]bool{}, map[string]string{}
	for _, it := range items {
		if it.Entry != "" {
			work[it.Entry] = true
			if it.Ref != "" {
				alias[it.Ref] = it.Entry
			}
		}
	}
	planned := map[string]bool{}
	var unknown, missing []string
	for _, f := range p.Fixes {
		id := cmp.Or(alias[f.Entry], f.Entry)
		planned[id] = true
		if !work[id] {
			unknown = append(unknown, f.Entry)
		}
	}
	for id := range work {
		if !planned[id] {
			missing = append(missing, id)
		}
	}
	slices.Sort(missing)
	switch {
	case len(unknown) > 0:
		return fmt.Errorf("the plan names %s, which is not a work item of this round", strings.Join(unknown, ", "))
	case len(missing) > 0:
		return fmt.Errorf("the plan has no fix for work item %s: plan one fix for every work item in the work items file", strings.Join(missing, ", "))
	}
	return nil
}

// conflictsAgainst holds every conflict to the ledger: the fix it names is
// an open finding, and the entry it would reopen exists and is fixed
// (applied) or dissolved (deferred).
func conflictsAgainst(o crossCheckOut, l Ledger) error {
	for i, c := range o.Conflicts {
		if e, ok := l.Entry(c.Fix); !ok || e.Status != StatusOpen {
			return fmt.Errorf("conflict %d: the planned fix's finding %s is not an open ledger entry", i+1, c.Fix)
		}
		e, ok := l.Entry(c.Reopens)
		switch {
		case !ok:
			return fmt.Errorf("conflict %d: %s is not a ledger entry; name the id of a finding the ledger holds fixed or dissolved", i+1, c.Reopens)
		case e.Status != StatusApplied && e.Status != StatusDeferred:
			return fmt.Errorf("conflict %d: %s is %s, not fixed (applied) or dissolved (deferred): only a settled finding can be reopened", i+1, c.Reopens, e.Status)
		}
	}
	return nil
}

// designFixKeyOwners retains every ledger identity a report spelling can
// denote. A shared spelling is not a settlement identifier.
func designFixKeyOwners(l Ledger) map[string][]string {
	owners := map[string][]string{}
	for _, entry := range l.Entries {
		for _, raw := range entry.Keys {
			key := strings.TrimSpace(raw)
			if !slices.ContainsFunc(owners[key], entry.is) {
				owners[key] = append(owners[key], entry.ID)
			}
		}
	}
	return owners
}

// fixAgainstPlan holds the fix pass to the effective plan (the cross-checked
// plan, after an impasse dropped the conflicting fixes): every entry it
// claims, hands off or defers is one the plan holds, and every finding key
// it reports applied or deferred is the ID or any stored key of a planned
// entry, or of an entry that already has that very disposition: an applied key may repeat an
// applied entry's, a deferred key a deferred entry's, and never the other
// way round (the record would settle a finding the ledger holds otherwise).
func fixAgainstPlan(o fixOut, p fixPlan, l Ledger) error {
	planned := map[string]bool{}
	for _, f := range p.Fixes {
		planned[l.canon(f.Entry)] = true
	}
	var off []string
	note := func(kind, id string) {
		if !planned[l.canon(id)] {
			off = append(off, kind+" "+id)
		}
	}
	for _, id := range o.Claimed {
		note("claimed", id)
	}
	for _, h := range o.HandOff {
		note("handoff", h.Entry)
	}
	for _, d := range o.Deferrals {
		note("deferral", d.Entry)
	}
	for _, kd := range []struct {
		kind string
		keys []string
		as   Status
	}{{"applied", o.Applied, StatusApplied}, {"deferred", o.Deferred, StatusDeferred}} {
		for _, k := range kd.keys {
			// A finding is reported by its ID alone (sw-nnj7): a report key
			// names no entry, so it is refused rather than matched.
			id := strings.TrimSpace(k)
			if _, found := l.Entry(id); !found && !planned[id] {
				off = append(off, fmt.Sprintf("%s %q is not a finding id: report findings by their work-item ids", kd.kind, k))
				continue
			}
			if entry, ok := l.Entry(id); !planned[l.canon(id)] && (!ok || entry.Status != kd.as) {
				off = append(off, fmt.Sprintf("%s %q", kd.kind, k))
			}
		}
	}
	if len(off) == 0 {
		return nil
	}
	slices.Sort(off)
	return fmt.Errorf("the fix pass went outside the cross-checked plan (%s): %s; settle only the plan's entries, and leave a work item the plan does not hold unsettled", designFixPlanPath, strings.Join(off, "; "))
}
