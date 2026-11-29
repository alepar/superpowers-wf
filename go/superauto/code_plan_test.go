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

// codePlanWorld is a code loop whose round 1 confirms two Blocking findings
// (f, g) while the ledger holds h fixed (applied) from an earlier round.
func codePlanWorld(t *testing.T, depth string) (r *topRun, ledger *string, f, g, h Finding) {
	t.Helper()
	rf, rg := roastFinding("Blocking", "a.go:1"), roastFinding("Blocking", "a.go:2")
	f, g = roastIn(rf.Location, rf.Claim, "Blocking"), roastIn(rg.Location, rg.Claim, "Blocking")
	h = roastIn("old.go:9", "an earlier finding", "Should-fix")
	l := NewLedger().Merge(SourceCodeRoast, 1, []Finding{f, g, h})
	asRecorded(l, &f, &g, &h)
	ap, err := Apply(mustEntry(t, l, h.ID), "b", "s")
	if err != nil {
		t.Fatal(err)
	}
	text := l.Update(ap).Render()
	ledger = &text
	r = newTopRunRealStepBack(t)
	r.params[DepthParam] = depth
	codeLedgerWorld(t, r, ledger)
	codeRoundsNeverConverge(r, 1, rf, rg)
	r.verdictClean(topReport2)
	return r, ledger, f, g, h
}

// createdIssues is every bead a run filed.
func createdIssues(w *wftest.World) []bd.Issue {
	var out []bd.Issue
	for _, e := range wftest.Applied(w) {
		if e.Adapter == "bd" && e.Op == "create" {
			b, _ := json.Marshal(e.Args["issue"])
			var is bd.Issue
			_ = json.Unmarshal(b, &is)
			out = append(out, is)
		}
	}
	return out
}

// codePlanRoast confirms the named regressions again and supplies their
// typed provenance before the parent selects the current batch.
func codePlanRoast(t *testing.T, ledger *string, round int, findings ...Finding) wftest.Step {
	t.Helper()
	written := false
	return wftest.SubmitAt("fakeRoastRound", repeatRoastResult(func() RoastResult {
		if !written {
			l, err := Parse(*ledger)
			if err != nil {
				t.Fatal(err)
			}
			*ledger = l.Merge(SourceCodeRoast, round, findings).Render()
			written = true
		}
		out := RoastResult{Verdict: NotConverged, Blocking: len(findings), RoundFindings: []RoundFinding{},
			Report: wf.Ref[RoastReport]{Path: fmt.Sprintf("/records/demo-roast-pr-%d.md", round)}}
		for _, f := range findings {
			out.RoundFindings = append(out.RoundFindings, RoundFinding{ID: f.ID, Severity: f.Severity, Provenance: ProvenanceRegression})
		}
		return out
	}))
}

// codePlanLandings records the independent fix that lands in a mixed batch.
// A refused or set-aside fix leaves no merge evidence of its own.
func codePlanLandings(t *testing.T, r *topRun, ledger *string, id string) func(int) wftest.Step {
	t.Helper()
	var beads []bd.Issue
	var progress strings.Builder
	wftest.WrapRead(r.world, func(next func(wf.ObservationDesc) (json.RawMessage, bool)) func(wf.ObservationDesc) (json.RawMessage, bool) {
		return func(d wf.ObservationDesc) (json.RawMessage, bool) {
			switch {
			case d.Adapter == "bd" && d.Op == "list" && d.Args["label"] == "sp:E1":
				raw, _ := next(d)
				var original []bd.Issue
				_ = json.Unmarshal(raw, &original)
				if len(original) == 0 {
					original = []bd.Issue{{ID: "S1", Title: "Integration sweep: demo"}, {ID: "G1", Title: "Gate: fix loop exited"}}
				}
				out, _ := json.Marshal(append(original, beads...))
				return out, true
			case d.Adapter == "shell":
				argv, _ := json.Marshal(d.Args["argv"])
				if strings.Contains(string(argv), `"progress"`) {
					out, _ := json.Marshal(shell.Result{Stdout: progress.String()})
					return out, true
				}
			}
			return next(d)
		}
	})
	return func(round int) wftest.Step {
		recorded := false
		return wftest.SubmitAt("fakeCodeRun", repeatCodeResult(func() CodeResult {
			l, err := Parse(*ledger)
			if err != nil {
				t.Fatal(err)
			}
			e := mustEntry(t, l, id)
			seq := lastAttemptSeq(e, "code-roast")
			if seq == 0 {
				t.Fatalf("round %d has no attempted independent fix for %s", round, id)
			}
			bead := fmt.Sprintf("landed-%d", seq)
			if !recorded {
				beads = append(beads, bd.Issue{ID: bead, Title: "fix-code-" + bead, Status: bd.Closed,
					Parent: "E1", Description: entryLine(e.Ref(), seq)})
				fmt.Fprintf(&progress, "Task 1 (%s): complete [code-state]\nMerge: %s — complete [code-merge]\n", bead, bead)
				recorded = true
			}
			out := drainedCodeResult()
			out.Landings = []TaskLanding{{ID: bead, Base: fmt.Sprintf("%040x", round), Head: fmt.Sprintf("%040x", round+1)}}
			return out
		}))
	}
}

func round1Steps(r *topRun) []wftest.Step {
	return []wftest.Step{designDone(), codeDrained(), roastRound(NotConverged, 2, topReport1),
		wftest.SubmitAt("StepBackAgent", stepBackLocal()), r.scopeStep()}
}

// fix-loop-depth §2 in the code loop: a fix round proposes a plan, a fresh
// reviewer cross-checks it, and each fix bead carries its planned change.
func TestCodeFixBeadCarriesThePlannedChange(t *testing.T) {
	t.Parallel()
	r, _, f, g, _ := codePlanWorld(t, DepthQuick)
	steps := append(round1Steps(r), codePlanned(f.ID, g.ID)...)
	steps = append(steps, codeDrained(), roastRound(Converged, 0, topReport2))
	tr := r.run(t, Options{Autonomous: true}, append(steps, reportSteps()...)...)
	if tr.Terminal() != "Done" {
		t.Fatalf("terminal %q; route %v", tr.Terminal(), tr.Route())
	}
	assertRouteOrderIn(t, tr.Route(), "", "PunchItems", "CodeFixWorkItems", "CodeFixPropose", "CodeFixCrossCheck", "CodeFixConflicts", "FileFixBeads", "ReenterCode")
	n := 0
	for _, is := range createdIssues(r.world) {
		if strings.HasPrefix(is.Title, "fix-code-1: ") {
			n++
			id := f.ID
			if strings.HasSuffix(is.Title, "a.go:2") {
				id = g.ID
			}
			if !strings.Contains(is.Description, "Planned fix (cross-checked against the findings already fixed): fix "+id) {
				t.Errorf("fix bead %q lacks its planned change: %s", is.Title, is.Description)
			}
		}
	}
	if n != 2 {
		t.Errorf("%d fix beads filed, want 2", n)
	}
	var items string
	for _, e := range wftest.Applied(r.world) {
		if b, _ := json.Marshal(e.Args); strings.Contains(string(b), codeFixWorkItemsPath) {
			if raw, ok := e.Args["stdin"].(string); ok {
				d, _ := base64.StdEncoding.DecodeString(raw)
				items = string(d)
			}
		}
	}
	if !strings.Contains(items, f.ID+" [Blocking] ") || !strings.Contains(items, g.ID+" [Blocking] ") {
		t.Errorf("work items file %q lacks the round's entries", items)
	}
}

// A conflict while the cycle has its step-back left is an early step-back:
// the step-back prompt with the conflicts, forced, and a redesign there is
// the cycle's (codeStepBackCycle rises once) and files no fix bead.
func TestCodeCrossCheckConflictIsAnEarlyStepBack(t *testing.T) {
	t.Parallel()
	r, _, f, g, h := codePlanWorld(t, DepthStandard)
	redesign := StepBackResult{Decision: "redesign", Triggers: []StepBackTrigger{"shared-cause"}, Summary: "one decision", Target: "the target design", Pattern: "the guard and the rollback", Clusters: []StepBackCluster{},
		Redesign: &StepBackRedesign{Changes: "the guard", To: "one owner", Dissolves: []RoundItemID{}, Remains: []RoundItemID{}, Scope: "inside", Recommendation: "one owner"}}
	steps := append(round1Steps(r), wftest.SubmitAt("CodeFixPropose", planOf(f.ID, g.ID)),
		wftest.SubmitAt("CodeFixCrossCheck", crossCheckOut{Conflicts: []planConflict{{Fix: f.ID, Reopens: h.ID, Reason: "it removes the guard h's fix added"}}}),
		wftest.SubmitAt("CodeConflictStepBack", redesign), wftest.SubmitAt("fakeRedesignRun", RedesignResult{Outcome: Applied}),
		codeDrained(), roastRound(Converged, 0, topReport2))
	tr := r.run(t, Options{Autonomous: true}, append(steps, reportSteps()...)...)
	if tr.Terminal() != "Done" {
		t.Fatalf("terminal %q; route %v", tr.Terminal(), tr.Route())
	}
	if routeVisits(tr, "CodeConflictStepBack") != 1 || routeVisits(tr, "AmendDesign") != 1 {
		t.Fatalf("route %v", tr.Route())
	}
	// The redesign replaced round 1's fixes: no fix-code-1 bead.
	for _, is := range createdIssues(r.world) {
		if strings.HasPrefix(is.Title, "fix-code-1: ") {
			t.Errorf("round 1 filed %q though its step-back took a redesign", is.Title)
		}
	}
	cycle := 0
	prompt := ""
	for _, j := range tr.Journal() {
		if j.Kind == wf.JournalTransition && j.State == "CodeConflictBranch" {
			var td wf.TransitionData
			_ = json.Unmarshal(j.Data, &td)
			for _, inc := range td.Incs {
				if strings.HasSuffix(inc, "codeStepBackCycle") {
					cycle++
				}
			}
		}
		if j.Kind == wf.JournalInstructionIssued && j.State == "CodeConflictStepBack" {
			var d struct{ Prompt string }
			_ = json.Unmarshal(j.Data, &d)
			prompt = d.Prompt
		}
	}
	if cycle != 1 {
		t.Errorf("the early step-back raised the cycle %d times, want 1 (cycle 1's)", cycle)
	}
	if !strings.Contains(prompt, "This round is: "+roundKindForced) || !strings.Contains(prompt, codeFixConflictsPath) {
		t.Errorf("the early step-back's prompt lacks the forced kind or the conflicts path")
	}
}

// With no step-back left (quick depth) and none taken, a first conflict is
// set aside (fix-loop-depth §5; 5b review round 1): the conflicting fix files
// no bead, its finding stays open (no escalation) for the next round, and the
// spent schedule parks it at the end.
func TestCodeFirstConflictIsSetAside(t *testing.T) {
	t.Parallel()
	r, ledger, f, g, h := codePlanWorld(t, DepthQuick)
	codeRoundsNeverConverge(r, 2, roastFinding("Blocking", "a.go:1"), roastFinding("Blocking", "a.go:2"))
	r.setRoast(topReport2, roastResult("Blocking", nil, roastFinding("Blocking", "a.go:2")))
	report3 := "/records/demo-roast-pr-3.md"
	r.verdictClean(report3)
	land := codePlanLandings(t, r, ledger, g.ID)
	steps := append(round1Steps(r), wftest.SubmitAt("CodeFixPropose", planOf(f.ID, g.ID)),
		wftest.SubmitAt("CodeFixCrossCheck", crossCheckOut{Conflicts: []planConflict{{Fix: f.ID, Reopens: h.ID, Reason: "it removes the guard h's fix added"}}}),
		land(1), codePlanRoast(t, ledger, 2, g), wftest.SubmitAt("StepBackAgent", stepBackLocal()), r.scopeStep())
	steps = append(steps, codePlanned(g.ID)...)
	steps = append(steps, land(2), roastRound(Converged, 0, report3))
	tr := r.run(t, Options{Autonomous: true}, append(steps, reportSteps()...)...)
	if tr.Terminal() != "Done" {
		t.Fatalf("terminal %q; route %v", tr.Terminal(), tr.Route())
	}
	if routeVisits(tr, "CodeFixImpasse") != 1 || routeVisits(tr, "CodeConflictStepBack") != 0 {
		t.Fatalf("route %v", tr.Route())
	}
	var titles []string
	for _, is := range createdIssues(r.world) {
		if strings.HasPrefix(is.Title, "fix-code-1: ") {
			titles = append(titles, is.Title)
		}
	}
	if len(titles) != 1 || !strings.HasSuffix(titles[0], "a.go:2") {
		t.Errorf("round-1 beads %v, want only g's (a.go:2)", titles)
	}
	l, err := Parse(*ledger)
	if err != nil {
		t.Fatal(err)
	}
	if e := mustEntry(t, l, f.ID); strings.HasPrefix(e.Reason, "conflicts with ") || e.Reason != SpentCause(3) || !e.Parked {
		t.Errorf("entry %+v, want parked by the spent schedule, never escalated as a conflict", e)
	}
}

// The same refusal in two consecutive rounds after a step-back is an
// impasse (fix-loop-depth §5): round 1's conflict takes the cycle's early
// step-back, answered local (the cycle is spent: codeStepBackCycle rises),
// and the conflict is set aside; round 2 refuses the same fix again and its
// finding is escalated "conflicts with <entry>: <reason>".
func TestCodeRepeatedConflictAfterAStepBackIsAnImpasse(t *testing.T) {
	t.Parallel()
	r, ledger, f, g, h := codePlanWorld(t, DepthStandard)
	codeRoundsNeverConverge(r, 2, roastFinding("Blocking", "a.go:1"), roastFinding("Blocking", "a.go:2"))
	conflict := wftest.SubmitAt("CodeFixCrossCheck", crossCheckOut{Conflicts: []planConflict{{Fix: f.ID, Reopens: h.ID, Reason: "it removes the guard h's fix added"}}})
	again := wftest.SubmitAt("CodeFixCrossCheck", crossCheckOut{Conflicts: []planConflict{{Fix: f.ID, Reopens: h.ID, Reason: "the guard h's fix added goes away again", Repeats: true}}})
	steps := append(round1Steps(r), wftest.SubmitAt("CodeFixPropose", planOf(f.ID, g.ID)), conflict,
		wftest.SubmitAt("CodeConflictStepBack", stepBackLocal()), codeDrained(),
		codePlanRoast(t, ledger, 2, f, g), wftest.SubmitAt("StepBackAgent", stepBackLocal()), r.scopeStep(),
		wftest.SubmitAt("CodeFixPropose", planOf(f.ID, g.ID)), again, codeDrained())
	tr := r.run(t, Options{Autonomous: true}, steps...)
	if routeVisits(tr, "CodeConflictStepBack") != 1 || routeVisits(tr, "CodeFixImpasse") != 2 {
		t.Fatalf("route %v", tr.Route())
	}
	l, err := Parse(*ledger)
	if err != nil {
		t.Fatal(err)
	}
	if e := mustEntry(t, l, f.ID); e.Status != StatusEscalated || !strings.HasPrefix(e.Reason, "conflicts with "+h.ID+": ") {
		t.Errorf("entry %+v, want escalated: conflicts with %s", e, h.ID)
	}
}

// A plan that cannot be proposed files the round's items unplanned, with a
// degraded note; the run goes on.
func TestCodePlanUnavailableFilesTheItemsUnplanned(t *testing.T) {
	t.Parallel()
	type CodeFixPropose struct{} // the top state's marker name
	r, _, _, _, _ := codePlanWorld(t, DepthQuick)
	steps := append(round1Steps(r), wftest.Fail[CodeFixPropose, fixPlan](nil, wf.FailBlocked, "the planner cannot read the work items"),
		codeDrained(), roastRound(Converged, 0, topReport2))
	tr := r.run(t, Options{Autonomous: true}, append(steps, reportSteps()...)...)
	if tr.Terminal() != "Done" {
		t.Fatalf("terminal %q; route %v", tr.Terminal(), tr.Route())
	}
	n := 0
	for _, is := range createdIssues(r.world) {
		if strings.HasPrefix(is.Title, "fix-code-1: ") {
			n++
			if strings.Contains(is.Description, "Planned fix") {
				t.Errorf("unplanned bead %q carries a planned change", is.Title)
			}
		}
	}
	if n != 2 {
		t.Errorf("%d fix beads filed, want 2 (unplanned)", n)
	}
	if notes := appliedKeys(r.world, "code-fix-plan-off/"); len(notes) != 1 {
		t.Errorf("unplanned note written %d times, want 1", len(notes))
	}
}

// r2-terra (round-1119): the ledger entry is Blocking and holds both
// "[Blocking] go.mod:1" and "[FYI] go.mod:1" (an earlier round reported it
// FYI). A round's in-scope row "[FYI] go.mod:1" resolves to it, and the fix
// bead must carry the entry's severity, not the row's: it was titled
// "fix-code-1: [FYI] go.mod:1" at Blocking severity.
func TestFixBeadTitleCarriesTheLedgerEntrysSeverity(t *testing.T) {
	t.Parallel()
	rf := roastFinding("FYI", "go.mod:1")
	f := roastIn("go.mod:1", "no runnable command", "Blocking")
	l := NewLedger().Merge(SourceCodeRoast, 1, []Finding{f})
	e := mustEntry(t, l, f.ID)
	e.Keys = append(e.Keys, "[FYI] go.mod:1") // as r2-terra's 2cdf4ce0ffd8 holds them
	l = l.Update(e)
	if e := mustEntry(t, l, f.ID); e.Severity != "Blocking" || e.Status != StatusOpen || len(e.Keys) != 2 {
		t.Fatalf("fixture entry %+v, want one open Blocking entry holding both keys", e)
	}
	ledger := l.Render()
	r := newTopRunRealStepBack(t)
	r.params[DepthParam] = DepthQuick
	codeLedgerWorld(t, r, &ledger)
	codeRoundsNeverConverge(r, 1, rf)
	r.filter = ScopeFilterResult{Findings: []ScopeFilterEntry{{ID: rid("r1.1"), Disposition: "in-scope", Reason: "the run has no runnable command"}}} // [FYI] go.mod:1
	r.verdictClean(topReport2)
	steps := []wftest.Step{designDone(), codeDrained(), roastRound(NotConverged, 0, topReport1),
		wftest.SubmitAt("StepBackAgent", stepBackLocal()), r.scopeStep()}
	steps = append(append(steps, codePlanned(f.ID)...), codeDrained(), roastRound(Converged, 0, topReport2))
	r.run(t, Options{Autonomous: true}, append(steps, reportSteps()...)...)
	var titles []string
	for _, is := range createdIssues(r.world) {
		if strings.HasPrefix(is.Title, "fix-code-1: ") {
			titles = append(titles, is.Title)
		}
	}
	if want := "fix-code-1: " + f.ID + " [Blocking] go.mod:1"; !slices.Equal(titles, []string{want}) {
		t.Errorf("fix beads %v, want %s", titles, want)
	}
}

// 5b review round 1, finding 1: a proposal that failed in round 1 must not
// leave every later plan unbound. Round 2's plan and cross-check apply: the
// conflicting fix files no bead and the other bead carries its change.
func TestCodePlanAfterAFailedProposalStillBinds(t *testing.T) {
	t.Parallel()
	type CodeFixPropose struct{}
	r, ledger, f, g, h := codePlanWorld(t, DepthQuick)
	codeRoundsNeverConverge(r, 2, roastFinding("Blocking", "a.go:1"), roastFinding("Blocking", "a.go:2"))
	steps := append(round1Steps(r), wftest.Fail[CodeFixPropose, fixPlan](nil, wf.FailBlocked, "the planner cannot read the work items"), codeDrained(),
		codePlanRoast(t, ledger, 2, f, g), wftest.SubmitAt("StepBackAgent", stepBackLocal()), r.scopeStep(),
		wftest.SubmitAt("CodeFixPropose", planOf(f.ID, g.ID)),
		wftest.SubmitAt("CodeFixCrossCheck", crossCheckOut{Conflicts: []planConflict{{Fix: f.ID, Reopens: h.ID, Reason: "it removes the guard h's fix added"}}}),
		codeDrained())
	r.run(t, Options{Autonomous: true}, append(steps, reportSteps()...)...)
	var round2 []bd.Issue
	for _, is := range createdIssues(r.world) {
		if strings.HasPrefix(is.Title, "fix-code-2: ") {
			round2 = append(round2, is)
		}
	}
	if len(round2) != 1 || !strings.HasSuffix(round2[0].Title, "a.go:2") || !strings.Contains(round2[0].Description, "Planned fix") {
		t.Errorf("round 2 beads %+v, want only g's (a.go:2), carrying its planned change", round2)
	}
}

// 5b review round 1, finding 3: a plan whose cross-check was unavailable is
// filed saying so, never "cross-checked".
func TestCodeUncheckedPlanSaysSo(t *testing.T) {
	t.Parallel()
	type CodeFixCrossCheck struct{}
	r, _, f, g, _ := codePlanWorld(t, DepthQuick)
	steps := append(round1Steps(r), wftest.SubmitAt("CodeFixPropose", planOf(f.ID, g.ID)),
		wftest.Fail[CodeFixCrossCheck, crossCheckOut](nil, wf.FailBlocked, "the reviewer cannot read the plan"),
		codeDrained(), roastRound(Converged, 0, topReport2))
	r.run(t, Options{Autonomous: true}, append(steps, reportSteps()...)...)
	n := 0
	for _, is := range createdIssues(r.world) {
		if strings.HasPrefix(is.Title, "fix-code-1: ") {
			n++
			if strings.Contains(is.Description, "cross-checked against") || !strings.Contains(is.Description, "Planned fix (not cross-checked") {
				t.Errorf("bead %q: %s", is.Title, is.Description)
			}
		}
	}
	if n != 2 {
		t.Errorf("%d round-1 beads, want 2", n)
	}
}

// 5b review round 1, finding 2 (fix-loop-depth §5): an impasse is the same
// refusal in two consecutive rounds after a step-back has run. Anything else
// is set aside for the round: the fix is not filed, the finding stays open.
func TestImpasseSplit(t *testing.T) {
	t.Parallel()
	a := planConflict{Fix: "f", Reopens: "h", Reason: "r1"}
	b := planConflict{Fix: "g", Reopens: "h", Reason: "r2"}
	for _, c := range []struct {
		name          string
		cur, prev     []planConflict
		prevRound     int
		steppedBack   bool
		wantEscalated []string
	}{
		{"first refusal, no step-back", []planConflict{a}, nil, 0, false, nil},
		{"first refusal after a step-back", []planConflict{a}, nil, 0, true, nil},
		{"repeated, no step-back yet", []planConflict{{Fix: "f", Reopens: "h", Repeats: true}}, []planConflict{a}, 2, false, nil},
		{"repeated after a step-back", []planConflict{{Fix: "f", Reopens: "h", Reason: "r1 again", Repeats: true}, b}, []planConflict{a}, 2, true, []string{"f"}},
		// 5b post-cap: the same two entries with another cause (the reviewer
		// did not mark it a repeat) is a new refusal, set aside.
		{"same entries, another cause", []planConflict{{Fix: "f", Reopens: "h", Reason: "a stale rollback snapshot"}}, []planConflict{a}, 2, true, nil},
		{"repeated, but not the previous round", []planConflict{{Fix: "f", Reopens: "h", Repeats: true}}, []planConflict{a}, 1, true, nil},
		{"same fix, another finding reopened", []planConflict{{Fix: "f", Reopens: "k", Reason: "x"}}, []planConflict{a}, 2, true, nil},
	} {
		esc, aside := impasseSplit(c.cur, c.prev, c.prevRound, 3, c.steppedBack)
		var got []string
		for _, e := range esc {
			got = append(got, e.Fix)
		}
		if !slices.Equal(got, c.wantEscalated) || len(esc)+len(aside) != len(c.cur) {
			t.Errorf("%s: escalated %v aside %v, want escalated %v", c.name, got, aside, c.wantEscalated)
		}
	}
}

// 5b post-cap, finding 1: after round 1 sets a conflict aside, a round-2
// report row whose claim has no ledger identity cannot file a fix or write
// the old impasse ledger over newer state.
func TestUnlinkedRoundAfterASetAsideConflictWritesNoStaleLedger(t *testing.T) {
	t.Parallel()
	r, ledger, f, g, h := codePlanWorld(t, DepthStandard)
	codeRoundsNeverConverge(r, 2, roastFinding("Blocking", "a.go:1"), roastFinding("Blocking", "a.go:2"))
	r.setRoast(topReport2, roastResult("Blocking", nil, roastFinding("Blocking", "z.go:5"))) // no ledger entry holds it
	steps := append(round1Steps(r), wftest.SubmitAt("CodeFixPropose", planOf(f.ID, g.ID)),
		wftest.SubmitAt("CodeFixCrossCheck", crossCheckOut{Conflicts: []planConflict{{Fix: f.ID, Reopens: h.ID, Reason: "it removes the guard h's fix added"}}}),
		wftest.SubmitAt("CodeConflictStepBack", stepBackLocal()), codeDrained(),
		codePlanRoast(t, ledger, 2), wftest.SubmitAt("StepBackAgent", stepBackLocal()), r.scopeStep())
	tr := r.run(t, Options{Autonomous: true}, steps...)
	if routeVisits(tr, "CodeFixImpasse") != 1 || routeVisits(tr, "CodeFixWorkItems") != 1 {
		t.Fatalf("route %v", tr.Route())
	}
	for _, issue := range createdIssues(r.world) {
		if strings.HasPrefix(issue.Title, "fix-code-2: ") {
			t.Errorf("unlinked round 2 filed a fix bead: %s", issue.Title)
		}
	}
	if ws := appliedKeys(r.world, "ledger/fixloop-code-roast/2/"); len(ws) != 0 {
		t.Errorf("the direct round 2 wrote %d ledger(s); want none (round 1's impasse ledger written back)", len(ws))
	}
}

// [FYI]-title review round 1: two distinct Blocking entries at go.mod:1,
// each resolved through its own historical alias ("[FYI]", "[Nit]"), got the
// same title, and one fix could be lost or wired to the other (the bead's
// key, the adapter's done check and FixWire all go by title). Each bead
// carries its entry's identity.
func TestTwoEntriesAtOneLocationGetDistinctFixBeads(t *testing.T) {
	t.Parallel()
	a := roastIn("go.mod:1", "no runnable command", "Blocking")
	b := roastIn("go.mod:1", "the module path is wrong", "Blocking")
	l := NewLedger().Merge(SourceCodeRoast, 1, []Finding{a, b})
	ea, eb := mustEntry(t, l, a.ID), mustEntry(t, l, b.ID)
	if ea.ID == eb.ID || ea.Status != StatusOpen || eb.Status != StatusOpen {
		t.Fatalf("fixture: want two open entries, got %+v %+v", ea, eb)
	}
	ea.Keys = []string{"[FYI] go.mod:1"}
	eb.Keys = []string{"[Nit] go.mod:1"}
	l = l.Update(ea).Update(eb)
	ledger := l.Render()
	r := newTopRunRealStepBack(t)
	r.params[DepthParam] = DepthQuick
	codeLedgerWorld(t, r, &ledger)
	codeRoundsNeverConverge(r, 1, roastFinding("FYI", "go.mod:1"), roastFinding("Nit", "go.mod:1"))
	r.filter = ScopeFilterResult{Findings: []ScopeFilterEntry{
		{ID: rid("r1.1"), Disposition: "in-scope", Reason: "no runnable command"},       // [FYI] go.mod:1
		{ID: rid("r1.2"), Disposition: "in-scope", Reason: "the module path is wrong"}}} // [Nit] go.mod:1
	steps := []wftest.Step{designDone(), codeDrained(), roastRound(NotConverged, 0, topReport1),
		wftest.SubmitAt("StepBackAgent", stepBackLocal()), r.scopeStep()}
	steps = append(steps, codePlanned(ea.ID, eb.ID)...)
	r.run(t, Options{Autonomous: true}, append(steps, codeDrained())...)
	titles := map[string]bool{}
	for _, is := range createdIssues(r.world) {
		if strings.HasPrefix(is.Title, "fix-code-1: ") {
			titles[is.Title] = true
		}
	}
	if len(titles) != 2 {
		t.Errorf("fix bead titles %v, want two distinct ones", titles)
	}
	for title := range titles {
		if !strings.Contains(title, "[Blocking] go.mod:1") || !(strings.Contains(title, ea.Ref()) || strings.Contains(title, eb.Ref())) {
			t.Errorf("title %q, want the entry's severity, location and id", title)
		}
	}
}

// 7da97693 review, the code loop's counterpart of finding 1: round 3's
// forced step-back answered local is the cycle's step-back, so round 5's
// repeat of round 4's refusal is an impasse.
func TestCodeForcedLocalStepBackMakesARepeatAnImpasse(t *testing.T) {
	t.Parallel()
	r, ledger, f, g, h := codePlanWorld(t, DepthStandard)
	codeRoundsNeverConverge(r, 5, roastFinding("Blocking", "a.go:1"), roastFinding("Blocking", "a.go:2"))
	cc := func(c []planConflict) wftest.Step {
		return wftest.SubmitAt("CodeFixCrossCheck", crossCheckOut{Conflicts: c})
	}
	land := codePlanLandings(t, r, ledger, g.ID)
	steps := []wftest.Step{designDone(), codeDrained()}
	for k := 1; k <= 5; k++ {
		steps = append(steps, codePlanRoast(t, ledger, k, f, g), wftest.SubmitAt("StepBackAgent", stepBackLocal()), r.scopeStep(),
			wftest.SubmitAt("CodeFixPropose", planOf(f.ID, g.ID)))
		switch k {
		case 4:
			steps = append(steps, cc([]planConflict{{Fix: f.ID, Reopens: h.ID, Reason: "the guard goes"}}))
		case 5:
			steps = append(steps, cc([]planConflict{{Fix: f.ID, Reopens: h.ID, Reason: "the guard goes again", Repeats: true}}))
		default:
			steps = append(steps, cc([]planConflict{}))
		}
		steps = append(steps, land(k))
	}
	tr := r.run(t, Options{Autonomous: true}, steps...)
	if routeVisits(tr, "CodeFixImpasse") != 2 {
		t.Fatalf("route %v", tr.Route())
	}
	l, err := Parse(*ledger)
	if err != nil {
		t.Fatal(err)
	}
	if e := mustEntry(t, l, f.ID); e.Status != StatusEscalated || !strings.HasPrefix(e.Reason, "conflicts with "+h.ID+": ") {
		t.Errorf("entry %+v, want escalated at round 5", e)
	}
}

// The code loop's counterpart of finding 2: deep depth, round 1's conflict
// step-back answers local, round 2 is clean, round 3 sets a refusal aside,
// and round 4 (cycle 2) repeats it: an impasse, not a new step-back.
func TestCodeRepeatIsAnImpasseBeforeANewCyclesStepBack(t *testing.T) {
	t.Parallel()
	r, ledger, f, g, h := codePlanWorld(t, DepthDeep)
	codeRoundsNeverConverge(r, 4, roastFinding("Blocking", "a.go:1"), roastFinding("Blocking", "a.go:2"))
	cc := func(repeats bool) wftest.Step {
		return wftest.SubmitAt("CodeFixCrossCheck", crossCheckOut{Conflicts: []planConflict{{Fix: f.ID, Reopens: h.ID, Reason: "the guard goes", Repeats: repeats}}})
	}
	round := func(k int) []wftest.Step {
		return []wftest.Step{codePlanRoast(t, ledger, k, f, g), wftest.SubmitAt("StepBackAgent", stepBackLocal()), r.scopeStep(),
			wftest.SubmitAt("CodeFixPropose", planOf(f.ID, g.ID))}
	}
	land := codePlanLandings(t, r, ledger, g.ID)
	steps := []wftest.Step{designDone(), codeDrained()}
	steps = append(append(steps, round(1)...), cc(false), wftest.SubmitAt("CodeConflictStepBack", stepBackLocal()), land(1))
	steps = append(append(steps, round(2)...), wftest.SubmitAt("CodeFixCrossCheck", crossCheckOut{Conflicts: []planConflict{}}), land(2))
	steps = append(append(steps, round(3)...), cc(false), land(3))
	steps = append(append(steps, round(4)...), cc(true), land(4))
	tr := r.run(t, Options{Autonomous: true}, steps...)
	if routeVisits(tr, "CodeConflictStepBack") != 1 || routeVisits(tr, "CodeFixImpasse") != 3 {
		t.Fatalf("route %v", tr.Route())
	}
	l, err := Parse(*ledger)
	if err != nil {
		t.Fatal(err)
	}
	if e := mustEntry(t, l, f.ID); e.Status != StatusEscalated || !strings.HasPrefix(e.Reason, "conflicts with "+h.ID+": ") {
		t.Errorf("entry %+v, want escalated at round 4", e)
	}
}

// 4d4ff9ba post-cap: a forced round whose step-back produced no validated
// record (StepBackAgent blocked; CapThrashTest falls back to local) did not
// take the cycle's step-back: round 5's repeat of round 4's refusal is set
// aside, not escalated.
func TestCodeForcedRoundWithoutAValidStepBackSpendsNothing(t *testing.T) {
	t.Parallel()
	type StepBackAgent struct{}
	r, ledger, f, g, h := codePlanWorld(t, DepthStandard)
	codeRoundsNeverConverge(r, 5, roastFinding("Blocking", "a.go:1"), roastFinding("Blocking", "a.go:2"))
	cc := func(c []planConflict) wftest.Step {
		return wftest.SubmitAt("CodeFixCrossCheck", crossCheckOut{Conflicts: c})
	}
	land := codePlanLandings(t, r, ledger, g.ID)
	steps := []wftest.Step{designDone(), codeDrained()}
	for k := 1; k <= 5; k++ {
		step := wftest.SubmitAt("StepBackAgent", stepBackLocal())
		if k == 3 {
			step = wftest.Fail[StepBackAgent, StepBackResult](nil, wf.FailBlocked, "the step-back cannot read the ledger")
		}
		steps = append(steps, codePlanRoast(t, ledger, k, f, g), step, r.scopeStep(),
			wftest.SubmitAt("CodeFixPropose", planOf(f.ID, g.ID)))
		switch k {
		case 4:
			steps = append(steps, cc([]planConflict{{Fix: f.ID, Reopens: h.ID, Reason: "the guard goes"}}))
		case 5:
			steps = append(steps, cc([]planConflict{{Fix: f.ID, Reopens: h.ID, Reason: "the guard goes again", Repeats: true}}))
		default:
			steps = append(steps, cc([]planConflict{}))
		}
		steps = append(steps, land(k))
	}
	tr := r.run(t, Options{Autonomous: true}, steps...)
	if routeVisits(tr, "CodeFixImpasse") != 2 {
		t.Fatalf("route %v", tr.Route())
	}
	l, err := Parse(*ledger)
	if err != nil {
		t.Fatal(err)
	}
	if e := mustEntry(t, l, f.ID); e.Status == StatusEscalated {
		t.Errorf("entry %+v escalated: round 3's step-back was never validated, so no step-back has run", e)
	}
}

// The r3-terra re-plan: Code closed an earlier fix bead of finding f unlanded,
// its blocker's cause on a "not landed:" line. The next round's work items
// carry that cause on f's item, so the proposer plans around it instead of
// planning the fix that could not be built again.
func TestCodeWorkItemsCarryANotLandedCause(t *testing.T) {
	t.Parallel()
	r, ledger, f, g, _ := codePlanWorld(t, DepthQuick)
	cause := "task F0: stage Implement blocked: tcell's Show cannot be cancelled; needs an interruptible transport"
	wftest.Set(r.world, bd.ListByLabel("sp:E1"), []bd.Issue{
		{ID: "S1", Title: "Integration sweep: demo"}, {ID: "G1", Title: "Gate: fix loop exited"},
		{ID: "F0", Title: "fix-code-0: earlier", Status: bd.Closed, Description: "Earlier plan.\n" + entryLine(refOf(t, *ledger, f.ID), 1) + "\n\n" + unlandedLinePrefix + cause},
	})
	steps := append(round1Steps(r), codePlanned(f.ID, g.ID)...)
	steps = append(steps, codeDrained(), roastRound(Converged, 0, topReport2))
	tr := r.run(t, Options{Autonomous: true}, append(steps, reportSteps()...)...)
	if tr.Terminal() != "Done" {
		t.Fatalf("terminal %q; route %v", tr.Terminal(), tr.Route())
	}
	var items string
	for _, e := range wftest.Applied(r.world) {
		if b, _ := json.Marshal(e.Args); strings.Contains(string(b), codeFixWorkItemsPath) {
			if raw, ok := e.Args["stdin"].(string); ok {
				d, _ := base64.StdEncoding.DecodeString(raw)
				items = string(d)
				break
			}
		}
	}
	fItem, gItem, _ := strings.Cut(items, g.ID+" [Blocking] ")
	if !strings.Contains(fItem, cause) || !strings.Contains(fItem, "F0") {
		t.Errorf("f's work item lacks its earlier fix's not-landed cause:\n%s", items)
	}
	if strings.Contains(gItem, cause) {
		t.Errorf("g's work item carries f's cause:\n%s", items)
	}
}
