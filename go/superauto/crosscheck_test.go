package superauto

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

func TestFixPlanAndCrossCheckChecks(t *testing.T) {
	t.Parallel()
	plan := fixPlan{Fixes: []plannedFix{{Entry: "a", Change: "c", Files: []string{}}}}
	if err := checkFixPlan(plan); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []fixPlan{
		{Fixes: []plannedFix{{Change: "c"}}},
		{Fixes: []plannedFix{{Entry: "a"}}},
		{Fixes: []plannedFix{{Entry: "a", Change: "c"}, {Entry: "a", Change: "d"}}},
	} {
		if checkFixPlan(bad) == nil {
			t.Errorf("plan %+v accepted", bad)
		}
	}
	if err := checkCrossCheck(crossCheckOut{Conflicts: []planConflict{{Fix: "a", Reopens: "b", Reason: "r"}}}, plan); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []planConflict{{Fix: "z", Reopens: "b", Reason: "r"}, {Fix: "a", Reason: "r"}, {Fix: "a", Reopens: "b"}} {
		if checkCrossCheck(crossCheckOut{Conflicts: []planConflict{bad}}, plan) == nil {
			t.Errorf("conflict %+v accepted", bad)
		}
	}
}

// An impasse drops the conflicting fixes from the plan and escalates their
// open entries with the conflict as the cause; the rest of the plan stays.
func TestFixImpasse(t *testing.T) {
	t.Parallel()
	f, g, h := roastIn("§ A", "a", "Blocking"), roastIn("§ B", "b", "Should-fix"), roastIn("§ C", "c", "Should-fix")
	l := NewLedger().Merge(SourceDesignRoast, 1, []Finding{f, g, h})
	ap, _ := Apply(mustEntry(t, l, h.ID), "b", "s")
	l = l.Update(ap)
	plan := fixPlan{Fixes: []plannedFix{{Entry: f.ID, Change: "x"}, {Entry: g.ID, Change: "y"}}}
	l2, p2 := fixImpasse(l, plan, []planConflict{{Fix: f.ID, Reopens: h.ID, Reason: "it removes\nthe guard"}})
	e := mustEntry(t, l2, f.ID)
	if e.Status != StatusEscalated || e.Reason != "conflicts with "+h.ID+": it removes the guard" || !NeedsDecision(e) {
		t.Errorf("conflicting entry %+v", e)
	}
	if len(p2.Fixes) != 1 || p2.Fixes[0].Entry != g.ID || mustEntry(t, l2, g.ID).Status != StatusOpen {
		t.Errorf("plan %+v, other entry %+v", p2, mustEntry(t, l2, g.ID))
	}
	if spentOnly([]LedgerEntry{e}) {
		t.Error("a conflict reads as a spent schedule")
	}
	if !strings.Contains(renderConflicts([]planConflict{{Fix: f.ID, Reopens: h.ID, Reason: "r"}}), "fix for "+f.ID+" would reopen "+h.ID+": r") {
		t.Error("conflicts file lacks the conflict")
	}
}

// crossCheckOther is a second open finding, whose planned fix conflicts with
// nothing.
var crossCheckOther = roastIn("§ Retry", "the retry budget is unstated", "Should-fix")

// crossCheckWorld is a design world whose ledger holds an open finding f, a
// second open finding (crossCheckOther), and an applied finding h that f's
// planned fix would reopen.
func crossCheckWorld(t *testing.T) (*wftest.World, *Ledger, Finding, Finding) {
	t.Helper()
	f, h := roastIn("§ Rollback", "the rollback path is undefined", "Blocking"), roastIn("§ Guard", "the guard is missing", "Should-fix")
	l := NewLedger().Merge(SourceDesignRoast, 1, []Finding{f, h, crossCheckOther})
	ap, _ := Apply(mustEntry(t, l, h.ID), "b", "s")
	l = l.Update(ap)
	// The plan file reads back malformed: the fix pass is held to the
	// recorded effective plan (the proposal, or the impasse's), never to the
	// file (review round 2).
	w, _ := designLedgerWorld(t, &l, func(*Ledger) {}, bd.Issue{ID: "l1"})
	wftest.WrapRead(w, func(next func(wf.ObservationDesc) (json.RawMessage, bool)) func(wf.ObservationDesc) (json.RawMessage, bool) {
		return func(d wf.ObservationDesc) (json.RawMessage, bool) {
			if args, _ := json.Marshal(d.Args["argv"]); strings.Contains(string(args), `"fix-plan"`) {
				out, _ := json.Marshal(shell.Result{Stdout: "{"})
				return out, true
			}
			return next(d)
		}
	})
	return w, &l, f, h
}

// h0 is the applied finding of crossCheckWorld's ledger.
func h0(t *testing.T, l *Ledger) Finding {
	t.Helper()
	for _, e := range l.Entries {
		if e.Status == StatusApplied {
			return Finding{ID: e.ID}
		}
	}
	t.Fatal("no applied entry")
	return Finding{}
}

func conflictSteps(f, h Finding) []wftest.Step {
	return []wftest.Step{
		wftest.SubmitAt("FixPropose", fixPlan{Fixes: []plannedFix{{Entry: f.ID, Change: "drop the guard to order the rollback", Files: []string{}}, {Entry: crossCheckOther.ID, Change: "state the retry budget", Files: []string{}}}}),
		wftest.SubmitAt("FixCrossCheck", crossCheckOut{Conflicts: []planConflict{{Fix: f.ID, Reopens: h.ID, Reason: "it removes the guard that fixed " + h.ID}}}),
	}
}

func appliedKeys(w *wftest.World, prefix string) []wf.ExternalEffect {
	var out []wf.ExternalEffect
	for _, e := range wftest.Applied(w) {
		if strings.HasPrefix(fmt.Sprint(e.Key), prefix) {
			out = append(out, e)
		}
	}
	return out
}

// A plan that would reopen an earlier fixed finding triggers an early
// step-back while the cycle has one: the conflicts file is written, the
// step-back is dispatched with it, and its redesign takes the Amend edge as
// the cycle's step-back (designStepBackCycle rises).
func TestCrossCheckConflictIsAnEarlyStepBack(t *testing.T) {
	t.Parallel()
	w, _, f, h := crossCheckWorld(t)
	redesign := StepBackResult{Decision: "redesign", Triggers: []string{"shared-cause"}, Summary: "one decision", Pattern: "the guard and the rollback", Clusters: []StepBackCluster{},
		Redesign: &StepBackRedesign{Changes: "§ Rollback", To: "rollback before the guard", Dissolves: []string{}, Remains: []string{}, Scope: "inside", Recommendation: "one owner"}}
	steps := append(designThroughCoverage(), roastRound(NotConverged, 1, "/records/demo-roast-design-1.md"), wftest.SubmitAt("Step1", stepBackLocal()))
	steps = append(append(steps, conflictSteps(f, h)...), wftest.SubmitAt("ConflictStepBack", redesign))
	tr := runDesignAt(t, realStepBackRoot(t), Options{Autonomous: true}, w, map[string]string{DepthParam: DepthStandard}, steps...)
	if visitsOf(tr, "ConflictStepBack") != 1 || visitsOf(tr, "Amend") != 1 || visitsOf(tr, "Fix") != 0 {
		t.Fatalf("route %v", tr.Route())
	}
	if fs := appliedKeys(w, "fix-conflicts/"); len(fs) != 1 {
		t.Errorf("conflicts file written %d times", len(fs))
	}
	cycle := 0
	prompt := ""
	for _, r := range tr.Journal() {
		if r.Kind == wf.JournalTransition && r.State == "ConflictBranch" {
			var td wf.TransitionData
			_ = json.Unmarshal(r.Data, &td)
			for _, inc := range td.Incs {
				if strings.HasSuffix(inc, "designStepBackCycle") {
					cycle++
				}
			}
		}
		if r.Kind == wf.JournalInstructionIssued && r.State == "ConflictStepBack" {
			var d struct{ Prompt string }
			_ = json.Unmarshal(r.Data, &d)
			prompt = d.Prompt
		}
	}
	if cycle != 1 {
		t.Errorf("the early step-back raised the cycle %d times, want 1 (cycle 1's)", cycle)
	}
	if !strings.Contains(prompt, "This round is: "+roundKindForced) || !strings.Contains(prompt, designFixConflictsPath) {
		t.Errorf("the early step-back's prompt lacks the forced kind or the conflicts path")
	}
}

// With no step-back left (quick depth) and none taken, a first design
// conflict is set aside (fix-loop-depth §5, as the code loop): the
// conflicting fix leaves the round's plan, its finding stays open with no
// escalation, and the plan the fix applies holds only the other fix. An
// impasse is the same refusal repeated after a step-back (impasseSplit).
func TestDesignFirstConflictIsSetAside(t *testing.T) {
	t.Parallel()
	w, l, f, _ := crossCheckWorld(t)
	g := crossCheckOther
	steps := append(designThroughCoverage(), roastRound(NotConverged, 1, "/records/demo-roast-design-1.md"), wftest.SubmitAt("Step1", stepBackLocal()))
	steps = append(append(steps, conflictSteps(f, h0(t, l))...), wftest.SubmitAt("Fix", fixOut{Fixed: true}),
		roastRound(Converged, 0, "/records/demo-roast-design-2.md"))
	tr := runDesignWithParams(t, "", Options{Autonomous: true}, w, map[string]string{DepthParam: DepthQuick}, steps...)
	if visitsOf(tr, "FixImpasse") != 1 || visitsOf(tr, "ConflictStepBack") != 0 || visitsOf(tr, "Fix") != 1 {
		t.Fatalf("route %v", tr.Route())
	}
	plans := appliedKeys(w, "fix-plan/")
	var ids []string
	for _, fx := range planWritten(t, plans[len(plans)-1]).Fixes {
		ids = append(ids, fx.Entry)
	}
	if !slices.Equal(ids, []string{g.ID}) {
		t.Errorf("the applied plan holds %v, want only %s", ids, g.ID)
	}
	for _, e := range appliedKeys(w, "ledger/fix-impasse/") {
		raw, _ := e.Args["stdin"].(string)
		b, _ := base64.StdEncoding.DecodeString(raw)
		if got, err := Parse(string(b)); err == nil {
			if en := mustEntry(t, got, f.ID); en.Status == StatusEscalated {
				t.Errorf("a first conflict was escalated: %+v", en)
			}
		}
	}
}

// A cross-check that fails is recorded as unavailable and the plan applies;
// the run goes on.
func TestCrossCheckUnavailableAppliesThePlan(t *testing.T) {
	t.Parallel()
	type FixCrossCheck struct{} // the design state's marker name
	w, _, f, _ := crossCheckWorld(t)
	steps := append(designThroughCoverage(), roastRound(NotConverged, 1, "/records/demo-roast-design-1.md"), wftest.SubmitAt("Step1", stepBackLocal()),
		wftest.SubmitAt("FixPropose", planOf(f.ID, crossCheckOther.ID)),
		wftest.Fail[FixCrossCheck, crossCheckOut](nil, wf.FailBlocked, "the reviewer cannot read the plan"),
		wftest.SubmitAt("Fix", fixOut{Fixed: true}))
	tr := runDesignWithParams(t, "", Options{Autonomous: true}, w, map[string]string{DepthParam: DepthStandard}, steps...)
	if visitsOf(tr, "Fix") != 1 || visitsOf(tr, "FixConflicts") != 0 {
		t.Fatalf("route %v", tr.Route())
	}
	if notes := appliedKeys(w, "fix-cross-check-off/"); len(notes) != 1 {
		t.Errorf("unavailable note written %d times", len(notes))
	}
}

// planWritten decodes a plan file write's content (coverageFileEffect carries
// it base64-encoded on stdin).
func planWritten(t *testing.T, e wf.ExternalEffect) fixPlan {
	t.Helper()
	raw, _ := e.Args["stdin"].(string)
	b, err := base64.StdEncoding.DecodeString(raw)
	if err != nil {
		t.Fatalf("plan write stdin: %v", err)
	}
	var p fixPlan
	if err := json.Unmarshal(b, &p); err != nil {
		t.Fatalf("plan write %q: %v", b, err)
	}
	return p
}

// The proposal covers exactly the round's work items, a conflict names an
// open finding and a settled one, and the fix pass settles only the plan's
// entries (review round 1).
func TestCrossCheckValidationsAgainstTheLedger(t *testing.T) {
	t.Parallel()
	f, g, h, d := roastIn("§ A", "a", "Blocking"), roastIn("§ B", "b", "Should-fix"), roastIn("§ C", "c", "Should-fix"), roastIn("§ D", "d", "Should-fix")
	l := NewLedger().Merge(SourceDesignRoast, 1, []Finding{f, g, h, d})
	ap, _ := Apply(mustEntry(t, l, h.ID), "b", "s")
	l = l.Update(ap)
	de, _ := Defer(mustEntry(t, l, d.ID), "out-of-scope: non-goal")
	l = l.Update(de)

	if err := planCoverage(planOf(f.ID, g.ID), l); err != nil {
		t.Errorf("a covering plan refused: %v", err)
	}
	for name, p := range map[string]fixPlan{"empty": planOf(), "a missing work item": planOf(f.ID), "an unknown entry": planOf(f.ID, g.ID, "0123456789ab"), "a settled entry": planOf(f.ID, g.ID, h.ID)} {
		if planCoverage(p, l) == nil {
			t.Errorf("a plan with %s accepted", name)
		}
	}

	for _, ok := range []planConflict{{Fix: f.ID, Reopens: h.ID, Reason: "r"}, {Fix: f.ID, Reopens: d.ID, Reason: "r"}} {
		if err := conflictsAgainst(crossCheckOut{Conflicts: []planConflict{ok}}, l); err != nil {
			t.Errorf("conflict %+v refused: %v", ok, err)
		}
	}
	for name, bad := range map[string]planConflict{
		"a nonexistent target": {Fix: f.ID, Reopens: "0123456789ab", Reason: "r"},
		"an open target":       {Fix: f.ID, Reopens: g.ID, Reason: "r"},
		"a settled source":     {Fix: h.ID, Reopens: d.ID, Reason: "r"},
		"a nonexistent source": {Fix: "0123456789ab", Reopens: h.ID, Reason: "r"},
	} {
		if conflictsAgainst(crossCheckOut{Conflicts: []planConflict{bad}}, l) == nil {
			t.Errorf("a conflict with %s accepted", name)
		}
	}

	plan := planOf(g.ID) // f's fix was dropped by an impasse
	key := func(e Finding) string { return mustEntry(t, l, e.ID).Keys[0] }
	if err := fixAgainstPlan(fixOut{Fixed: true, Claimed: []string{g.ID}, Applied: []string{key(g), key(h)}, Deferred: []string{key(d)}}, plan, l); err != nil {
		t.Errorf("a pass within the plan refused: %v", err)
	}
	// A planned entry's key is matched as the roast reported it (the stored
	// key), not by the normalised anchor (review round 2).
	r := roastIn("§ Rollback; paragraph 2", "rollback order", "Blocking")
	lr := NewLedger().Merge(SourceDesignRoast, 1, []Finding{r})
	if stored := mustEntry(t, lr, r.ID).Keys[0]; stored != "[Blocking] § Rollback; paragraph 2" {
		t.Fatalf("stored key %q", stored)
	}
	if err := fixAgainstPlan(fixOut{Fixed: true, Claimed: []string{r.ID}, Applied: []string{"[Blocking] § Rollback; paragraph 2"}}, planOf(r.ID), lr); err != nil {
		t.Errorf("the planned entry's stored key refused: %v", err)
	}
	// A settled key may repeat only its own disposition: a deferred key for
	// an applied entry (or an applied key for a deferred one) would settle a
	// finding the ledger holds otherwise (review round 2).
	for name, o := range map[string]fixOut{
		"an applied entry's key as deferred": {Deferred: []string{key(h)}},
		"a deferred entry's key as applied":  {Applied: []string{key(d)}},
	} {
		if fixAgainstPlan(o, planOf(), l) == nil {
			t.Errorf("an empty plan accepted %s", name)
		}
	}
	for name, o := range map[string]fixOut{
		"a dropped claim":       {Claimed: []string{f.ID}},
		"a dropped handoff":     {HandOff: []fixHandOff{{Entry: f.ID, Bead: "b1"}}},
		"a dropped deferral":    {Deferrals: []fixDeferral{{Entry: f.ID, Reason: "superseded: x"}}},
		"a dropped applied key": {Applied: []string{key(f)}},
		"an unknown key":        {Deferred: []string{"[Nit] § Z"}},
	} {
		if err := fixAgainstPlan(o, plan, l); err == nil || !strings.Contains(err.Error(), "outside the cross-checked plan") {
			t.Errorf("a pass with %s accepted: %v", name, err)
		}
	}
}

// The refusals reach the agents as fixable refusals: a proposal without
// every work item, a conflict naming no ledger entry, and a fix pass that
// claims the finding an impasse dropped.
func TestCrossCheckRefusalsInTheRun(t *testing.T) {
	t.Parallel()
	w, _, f, h := crossCheckWorld(t)
	steps := append(designThroughCoverage(), roastRound(NotConverged, 1, "/records/demo-roast-design-1.md"), wftest.SubmitAt("Step1", stepBackLocal()),
		wftest.SubmitAt("FixPropose", planOf(f.ID)),
		wftest.SubmitAt("FixPropose", planOf(f.ID, crossCheckOther.ID)),
		wftest.SubmitAt("FixCrossCheck", crossCheckOut{Conflicts: []planConflict{{Fix: f.ID, Reopens: "0123456789ab", Reason: "made up"}}}),
		wftest.SubmitAt("FixCrossCheck", crossCheckOut{Conflicts: []planConflict{{Fix: f.ID, Reopens: h.ID, Reason: "it removes the guard"}}}),
		wftest.SubmitAt("Fix", fixOut{Fixed: true, Claimed: []string{f.ID}}),
		wftest.SubmitAt("Fix", fixOut{Fixed: true, Claimed: []string{crossCheckOther.ID}}))
	tr := runDesignWithParams(t, "", Options{Autonomous: true}, w, map[string]string{DepthParam: DepthQuick}, steps...)
	for state, want := range map[string]string{
		"FixPropose":    "the plan has no fix for work item " + crossCheckOther.ID,
		"FixCrossCheck": "0123456789ab is not a ledger entry",
		"Fix":           "the fix pass went outside the cross-checked plan",
	} {
		rs := refusals(t, tr, state)
		if len(rs) == 0 || !strings.Contains(strings.Join(rs, "\n"), want) {
			t.Errorf("%s refusals %q, want one with %q", state, rs, want)
		}
	}
	if visitsOf(tr, "FixImpasse") != 1 || visitsOf(tr, "DesignFixClaims") != 1 {
		t.Errorf("the corrected submissions did not go on: route %v", tr.Route())
	}
}

// The same refusal in consecutive design fix rounds after a step-back is an
// impasse (fix-loop-depth §5): round 1's conflict takes the cycle's early
// step-back, answered local (designStepBackCycle rises), and is set aside;
// round 2's cross-check marks the same refusal a repeat and it is escalated.
func TestDesignRepeatedConflictAfterAStepBackIsAnImpasse(t *testing.T) {
	t.Parallel()
	w, l, f, _ := crossCheckWorld(t)
	h := h0(t, l)
	again := wftest.SubmitAt("FixCrossCheck", crossCheckOut{Conflicts: []planConflict{{Fix: f.ID, Reopens: h.ID, Reason: "the guard goes away again", Repeats: true}}})
	steps := append(designThroughCoverage(), roastRound(NotConverged, 1, "/records/demo-roast-design-1.md"), wftest.SubmitAt("Step1", stepBackLocal()))
	steps = append(append(steps, conflictSteps(f, h)...), wftest.SubmitAt("ConflictStepBack", stepBackLocal()), wftest.SubmitAt("Fix", fixOut{Fixed: true}),
		roastRound(NotConverged, 1, "/records/demo-roast-design-2.md"), wftest.SubmitAt("Step1", stepBackLocal()), conflictSteps(f, h)[0], again,
		wftest.SubmitAt("Fix", fixOut{Fixed: true}))
	tr := runDesignAt(t, realStepBackRoot(t), Options{Autonomous: true}, w, map[string]string{DepthParam: DepthStandard}, steps...)
	if visitsOf(tr, "ConflictStepBack") != 1 || visitsOf(tr, "FixImpasse") != 2 {
		t.Fatalf("route %v", tr.Route())
	}
	if e := mustEntry(t, *l, f.ID); e.Status != StatusEscalated || !strings.HasPrefix(e.Reason, "conflicts with "+h.ID+": ") {
		t.Errorf("entry %+v, want escalated: conflicts with %s", e, h.ID)
	}
}

// 7da97693 review round 1, finding 1: at standard depth, round 3's forced
// Step1 answered local is the cycle's step-back. Rounds 4 and 5 then refuse
// the same fix for the same cause (repeats): round 5's is an impasse.
func TestDesignForcedLocalStepBackMakesARepeatAnImpasse(t *testing.T) {
	t.Parallel()
	w, l, f, _ := crossCheckWorld(t)
	h := h0(t, l)
	clean := func(k int) []wftest.Step {
		return []wftest.Step{roastRound(NotConverged, 1, fmt.Sprintf("/records/demo-roast-design-%d.md", k)), wftest.SubmitAt("Step1", stepBackLocal()),
			wftest.SubmitAt("FixPropose", fixPlan{Fixes: []plannedFix{{Entry: f.ID, Change: "c", Files: []string{}}, {Entry: crossCheckOther.ID, Change: "c", Files: []string{}}}}),
			crossCheckClean(), wftest.SubmitAt("Fix", fixOut{Fixed: true})}
	}
	conflict := func(k int, repeats bool) []wftest.Step {
		return []wftest.Step{roastRound(NotConverged, 1, fmt.Sprintf("/records/demo-roast-design-%d.md", k)), wftest.SubmitAt("Step1", stepBackLocal()),
			conflictSteps(f, h)[0], wftest.SubmitAt("FixCrossCheck", crossCheckOut{Conflicts: []planConflict{{Fix: f.ID, Reopens: h.ID, Reason: "the guard goes", Repeats: repeats}}}),
			wftest.SubmitAt("Fix", fixOut{Fixed: true})}
	}
	steps := designThroughCoverage()
	for k := 1; k <= 3; k++ {
		steps = append(steps, clean(k)...)
	}
	steps = append(append(steps, conflict(4, false)...), conflict(5, true)...)
	tr := runDesignAt(t, realStepBackRoot(t), Options{Autonomous: true}, w, map[string]string{DepthParam: DepthStandard}, steps...)
	if visitsOf(tr, "FixImpasse") != 2 {
		t.Fatalf("route %v", tr.Route())
	}
	if e := mustEntry(t, *l, f.ID); e.Status != StatusEscalated || !strings.HasPrefix(e.Reason, "conflicts with "+h.ID+": ") {
		t.Errorf("entry %+v, want escalated at round 5 (round 3's forced local step-back counts)", e)
	}
}

// 7da97693 review round 1, finding 2: a qualifying repeat is classified
// before the router decides on a step-back. Deep depth: round 1's conflict
// step-back answers local, round 2 is clean, round 3 sets a refusal aside,
// and round 4 (cycle 2, a step-back available) repeats it: an impasse, not a
// new step-back.
func TestDesignRepeatIsAnImpasseBeforeANewCyclesStepBack(t *testing.T) {
	t.Parallel()
	w, l, f, _ := crossCheckWorld(t)
	h := h0(t, l)
	round := func(k int) []wftest.Step {
		return []wftest.Step{roastRound(NotConverged, 1, fmt.Sprintf("/records/demo-roast-design-%d.md", k)), wftest.SubmitAt("Step1", stepBackLocal()), conflictSteps(f, h)[0]}
	}
	cc := func(repeats bool) wftest.Step {
		return wftest.SubmitAt("FixCrossCheck", crossCheckOut{Conflicts: []planConflict{{Fix: f.ID, Reopens: h.ID, Reason: "the guard goes", Repeats: repeats}}})
	}
	fix := wftest.SubmitAt("Fix", fixOut{Fixed: true})
	steps := designThroughCoverage()
	steps = append(append(steps, round(1)...), cc(false), wftest.SubmitAt("ConflictStepBack", stepBackLocal()), fix)
	steps = append(append(steps, round(2)...), crossCheckClean(), fix)
	steps = append(append(steps, round(3)...), cc(false), fix)
	steps = append(append(steps, round(4)...), cc(true), fix)
	tr := runDesignAt(t, realStepBackRoot(t), Options{Autonomous: true}, w, map[string]string{DepthParam: DepthDeep}, steps...)
	if visitsOf(tr, "ConflictStepBack") != 1 || visitsOf(tr, "FixImpasse") != 3 {
		t.Fatalf("route %v", tr.Route())
	}
	if e := mustEntry(t, *l, f.ID); e.Status != StatusEscalated || !strings.HasPrefix(e.Reason, "conflicts with "+h.ID+": ") {
		t.Errorf("entry %+v, want escalated at round 4", e)
	}
}

// 4d4ff9ba post-cap, the design loop: round 3's forced step-back record is
// rejected twice (StepBranch falls back to local without a record): no
// step-back has run, so round 5's repeat is set aside, not escalated.
func TestDesignForcedRoundWithoutAValidStepBackSpendsNothing(t *testing.T) {
	t.Parallel()
	w, l, f, _ := crossCheckWorld(t)
	h := h0(t, l)
	root := realStepBackRoot(t)
	check := []string{"bash", root + "/super-design/scripts/step-back-check"}
	// Matched newest first: rounds 1 and 2 pass, round 3's record and its
	// re-dispatch are rejected; later rounds take the default (exit 0).
	wftest.ExitOnce(w, int(StepBackRejected), check...)
	wftest.ExitOnce(w, int(StepBackRejected), check...)
	wftest.ExitOnce(w, int(StepBackOK), check...)
	wftest.ExitOnce(w, int(StepBackOK), check...)
	round := func(k int, extra ...wftest.Step) []wftest.Step {
		out := []wftest.Step{roastRound(NotConverged, 1, fmt.Sprintf("/records/demo-roast-design-%d.md", k)), wftest.SubmitAt("Step1", stepBackLocal())}
		return append(append(out, extra...), conflictSteps(f, h)[0])
	}
	cc := func(c []planConflict) wftest.Step {
		return wftest.SubmitAt("FixCrossCheck", crossCheckOut{Conflicts: c})
	}
	fix := wftest.SubmitAt("Fix", fixOut{Fixed: true})
	steps := designThroughCoverage()
	steps = append(append(steps, round(1)...), crossCheckClean(), fix)
	steps = append(append(steps, round(2)...), crossCheckClean(), fix)
	steps = append(append(steps, round(3, wftest.SubmitAt("Step1", stepBackLocal()))...), crossCheckClean(), fix)
	steps = append(append(steps, round(4)...), cc([]planConflict{{Fix: f.ID, Reopens: h.ID, Reason: "the guard goes"}}), fix)
	steps = append(append(steps, round(5)...), cc([]planConflict{{Fix: f.ID, Reopens: h.ID, Reason: "the guard goes again", Repeats: true}}), fix)
	tr := runDesignAt(t, root, Options{Autonomous: true}, w, map[string]string{DepthParam: DepthStandard}, steps...)
	if visitsOf(tr, "FixImpasse") != 2 {
		t.Fatalf("route %v", tr.Route())
	}
	if e := mustEntry(t, *l, f.ID); e.Status == StatusEscalated {
		t.Errorf("entry %+v escalated: round 3's step-back record was rejected, so no step-back has run", e)
	}
}

func TestDesignFixStableIDWithCompositeLedgerKey(t *testing.T) {
	t.Parallel()
	f := roastIn("§ Scheduler; B3", "the timer starts too early", "Should-fix")
	l := NewLedger().Merge(SourceDesignRoast, 1, []Finding{f})
	plan := planOf(f.ID)
	raw := fixOut{Fixed: true, Claimed: []string{f.ID}, Applied: []string{f.ID}}
	if err := fixAgainstPlan(raw, plan, l); err != nil {
		t.Fatalf("refused a stable ID in the effective plan: %v", err)
	}
	refused := fixOut{Applied: []string{"  [Should-fix] § Scheduler  "}}
	if err := fixAgainstPlan(refused, plan, l); err == nil || !strings.Contains(err.Error(), `"  [Should-fix] § Scheduler  "`) {
		t.Fatalf("refusal does not quote the submitted spelling: %v", err)
	}
}

func TestDesignFixStableIDReachesTheNextRoastAsRecordedKeys(t *testing.T) {
	t.Parallel()
	w, l, f, _ := crossCheckWorld(t)
	e := mustEntry(t, *l, f.ID)
	steps := append(fixLoopSteps(), wftest.SubmitAt("Step1", stepBackLocal()),
		proposeStep(f.ID, crossCheckOther.ID), crossCheckClean(),
		wftest.SubmitAt("Fix", fixOut{Fixed: true, Applied: []string{f.ID}, Claimed: []string{f.ID}}))
	tr := runDesign(t, Options{Autonomous: true}, w, steps...)
	if visitsOf(tr, "DesignFixClaims") != 1 {
		t.Fatalf("the planned stable ID was not accepted: %v", tr.Route())
	}
	inputs := designRoastInputs(t, tr)
	if len(inputs) != 2 || len(e.Keys) == 0 || !slices.Equal(inputs[1].Disposition.Applied, e.Keys) {
		t.Fatalf("re-roast inputs %+v, want applied keys %q", inputs, e.Keys)
	}
}

func TestDesignFixKeepsAnotherFindingAtTheSameLocationOpen(t *testing.T) {
	t.Parallel()
	const location = "§ Scheduler"
	a := roastIn(location, "the clock starts too early", "Blocking")
	b := roastIn(location, "the stop channel is ignored", "Blocking")
	l := NewLedger().Merge(SourceDesignRoast, 1, []Finding{a, b})
	current := ReportFinding{Severity: "Blocking", Location: location, Claim: b.Text}
	shared := roastFindingKey(current)
	plan := planOf(a.ID)

	byID := fixOut{Deferred: []string{a.ID}}
	if err := fixAgainstPlan(byID, plan, l); err != nil {
		t.Fatal(err)
	}
	if open := openConfirmed([]ReportFinding{current}, byID.settlement(l)); !slices.Equal(open, []ReportFinding{current}) {
		t.Errorf("deferring %s suppressed freshly confirmed %s: %+v", a.ID, b.ID, open)
	}
	for _, handback := range []fixOut{{Deferred: []string{shared}}, {Applied: []string{shared}}} {
		err := fixAgainstPlan(handback, plan, l)
		if err == nil || !strings.Contains(err.Error(), a.ID) || !strings.Contains(err.Error(), b.ID) {
			t.Errorf("shared key %q must be refused with both candidate IDs: %v", shared, err)
		}
	}
}

func TestDesignDeferralDoesNotHideAFirstTimeFindingAtTheSameLocation(t *testing.T) {
	t.Parallel()
	const location = "§ Scheduler"
	first := roastIn(location, "the clock starts too early", "Blocking")
	other := roastIn(location, "the stop channel is ignored", "Blocking")
	l := NewLedger().Merge(SourceDesignRoast, 1, []Finding{first})
	prior := ReportFinding{Severity: "Blocking", Location: location, Claim: first.Text}
	newlyConfirmed := ReportFinding{Severity: "Blocking", Location: location, Claim: other.Text, ledgerID: other.ID}
	for _, ref := range []string{first.ID, roastFindingKey(prior)} {
		out := fixOut{Deferred: []string{ref}}
		if err := fixAgainstPlan(out, planOf(first.ID), l); err != nil {
			t.Fatal(err)
		}
		d := FindingDisposition{Confirmed: []ReportFinding{prior}}.merge(out.settlement(l))
		raw, err := json.Marshal(d)
		if err != nil {
			t.Fatal(err)
		}
		var carried FindingDisposition
		if err := json.Unmarshal(raw, &carried); err != nil {
			t.Fatal(err)
		}
		if open := openConfirmed([]ReportFinding{newlyConfirmed}, carried); !slices.Equal(open, []ReportFinding{newlyConfirmed}) {
			t.Errorf("A deferral (%q) suppressed newly discovered B or retained A: %+v", ref, open)
		}
		known := prior
		known.Claim = "a new wording for the adjudicated original claim"
		known.ledgerID = first.ID
		if open := openConfirmed([]ReportFinding{known}, carried); len(open) != 0 {
			t.Errorf("the same adjudicated ledger identity came back open: %+v", open)
		}
	}
}
