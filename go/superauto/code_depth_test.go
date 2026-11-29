package superauto

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

// codeLedgerWorld serves the run's findings ledger from *ledger and keeps it
// current with every ledger write, so the code-roast exit reads what the loop
// wrote.
func codeLedgerWorld(t *testing.T, r *topRun, ledger *string) {
	t.Helper()
	rInvalidReads.set(r.world, func(d wf.ObservationDesc) (json.RawMessage, bool) {
		argv, _ := json.Marshal(d.Args["argv"])
		if d.Adapter == "shell" && strings.Contains(string(argv), `"findings-ledger"`) { // findingsReadScript
			out := "absent\n"
			if strings.TrimSpace(*ledger) != "" {
				out = "present\n" + *ledger
			}
			raw, _ := json.Marshal(shell.Result{Stdout: out})
			return raw, true
		}
		if d.Adapter == "shell" && strings.Contains(string(argv), `"findings"`) {
			raw, _ := json.Marshal(shell.Result{Stdout: *ledger})
			return raw, true
		}
		return nil, false
	})
	rInvalidFiles.set(r.world, func(e wf.ExternalEffect) {
		argv, _ := json.Marshal(e.Args["argv"])
		if e.Adapter == "shell" && strings.Contains(string(argv), "/"+FindingsPath) {
			if b, err := base64.StdEncoding.DecodeString(e.Args["stdin"].(string)); err == nil {
				*ledger = string(b)
			}
		}
	})
	t.Cleanup(func() { rInvalidReads.del(r.world); rInvalidFiles.del(r.world) })
}

// newTopRunRealStepBack is newTopRun with the real step-back prompt, so a
// test reads the round kind the step-back is issued.
func newTopRunRealStepBack(t *testing.T) *topRun {
	t.Helper()
	root := topSkillsRoot(t)
	real, err := os.ReadFile("../../skills/super-design/step-back-prompt.md")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "super-design", "step-back-prompt.md"), real, 0o644); err != nil {
		t.Fatal(err)
	}
	return newTopRunWithAssets(t, root)
}

// codePlanned is a code fix round's plan steps: a plan with one fix for each
// of ids, and a cross-check that finds no conflict.
func codePlanned(ids ...string) []wftest.Step {
	return []wftest.Step{wftest.SubmitAt("CodeFixPropose", planOf(ids...)),
		wftest.SubmitAt("CodeFixCrossCheck", crossCheckOut{Conflicts: []planConflict{}})}
}

// codeRoundsNeverConverge scripts rounds 1..n of a code roast that confirms
// the same Blocking finding every round: its report result, its empty punch
// list, and the epic's beads with every round's fix bead.
func codeRoundsNeverConverge(r *topRun, n int, fs ...ReportFinding) {
	beads := []bd.Issue{{ID: "S1", Title: "Integration sweep: demo"}, {ID: "G1", Title: "Gate: fix loop exited"}}
	for k := 1; k <= n; k++ {
		r.setRoast(fmt.Sprintf("/records/demo-roast-pr-%d.md", k), roastResult("Blocking", nil, fs...))
		wftest.Set(r.world, punchFileRead(rec(strings.NewReplacer("{mode}", "pr", "{round}", fmt.Sprint(k)).Replace(PunchListPath))), shell.Result{})
		for i, f := range fs {
			beads = append(beads, bd.Issue{ID: fmt.Sprintf("F%d-%d", k, i), Title: fmt.Sprintf("fix-code-%d: [%s] %s", k, f.Severity, f.Location)})
		}
	}
	wftest.Set(r.world, bd.ListByLabel("sp:E1"), beads)
}

// The capped roast still confirms the repeated Blocking and publishes its
// typed outcome. The depth schedule must park it without another fix.
func cappedDepthRoast(t *testing.T, ledger *string, round int, finding Finding) wftest.Step {
	t.Helper()
	written := false
	return wftest.SubmitAt("fakeRoastRound", repeatRoastResult(func() RoastResult {
		if !written {
			l, err := Parse(*ledger)
			if err != nil {
				t.Fatal(err)
			}
			*ledger = l.Merge(SourceCodeRoast, round, []Finding{finding}).Render()
			written = true
		}
		return RoastResult{Verdict: Capped, Blocking: 1,
			Report:        wf.Ref[RoastReport]{Path: fmt.Sprintf("/records/demo-roast-pr-%d.md", round)},
			RoundFindings: []RoundFinding{{ID: finding.ID, Severity: finding.Severity, Provenance: ProvenanceRegression}}}
	}))
}

// The code roast follows the depth schedule (fix-loop-depth §4, §5): a loop
// that never converges runs the depth's fix rounds, the third round of a
// cycle is a forced step-back, and the round after the last fix round is
// spent: the loop exits and the ledger exit parks the open Blocking finding
// ("fix budget spent (round N)") without asking, in an attended run too. The
// run goes on to the report and the finish menu.
func TestCodeRoastFollowsTheDepthSchedule(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		depth  string
		fixes  int
		forced []int // the roast rounds whose step-back is forced
	}{
		{DepthQuick, 2, nil},
		{DepthStandard, 5, []int{3}},
		{DepthDeep, 8, []int{3, 6}},
	} {
		t.Run(tc.depth, func(t *testing.T) {
			rf := roastFinding("Blocking", "a.go:1")
			f := roastIn(rf.Location, rf.Claim, "Blocking")
			ledger := NewLedger().Merge(SourceCodeRoast, 1, []Finding{f}).Render()
			r := newTopRunRealStepBack(t)
			r.params[DepthParam] = tc.depth
			codeLedgerWorld(t, r, &ledger)
			last := tc.fixes + 1
			codeRoundsNeverConverge(r, last, rf)
			land := codePlanLandings(t, r, &ledger, f.ID)
			steps := []wftest.Step{designDone(), codeDrained()}
			for k := 1; k <= tc.fixes; k++ {
				steps = append(steps, codePlanRoast(t, &ledger, k, f),
					wftest.SubmitAt("StepBackAgent", stepBackLocal()), r.scopeStep())
				steps = append(append(steps, codePlanned(f.ID)...), land(k))
			}
			steps = append(steps, cappedDepthRoast(t, &ledger, last, f))
			tr := r.run(t, Options{}, append(steps, wftest.AnswerAt("finish/Menu", "coordinator"))...)
			if tr.Terminal() != "Done" {
				t.Fatalf("terminal %q; route %v", tr.Terminal(), tr.Route())
			}
			if n := routeVisits(tr, "RoastCode"); n != last {
				t.Errorf("%d code roast rounds, want %d", n, last)
			}
			if n := routeVisits(tr, "ReenterCode"); n != tc.fixes {
				t.Errorf("%d fix rounds re-entered code, want %d", n, tc.fixes)
			}
			if n := routeVisits(tr, "FindingDecision"); n != 0 {
				t.Errorf("the spent schedule asked FindingDecision %d times", n)
			}
			var forced, caps []int
			stepBacks := 0
			for _, j := range tr.Journal() {
				switch {
				case j.Kind == wf.JournalChildSpawned && j.State == "RoastCode":
					var spawn struct {
						Input durableRoastInput `json:"input"`
					}
					_ = json.Unmarshal(j.Data, &spawn)
					if spawn.Input.Cap > 0 {
						caps = append(caps, spawn.Input.Iteration)
					}
				case j.Kind == wf.JournalInstructionIssued && j.State == "StepBackAgent":
					stepBacks++
					var d struct{ Prompt string }
					_ = json.Unmarshal(j.Data, &d)
					switch {
					case strings.Contains(d.Prompt, "This round is: "+roundKindForced):
						forced = append(forced, stepBacks)
					case !strings.Contains(d.Prompt, "This round is: "+roundKindOrdinary):
						t.Errorf("step-back %d names no round kind", stepBacks)
					}
				}
			}
			if !slices.Equal(forced, tc.forced) {
				t.Errorf("forced step-back rounds %v, want %v", forced, tc.forced)
			}
			if !slices.Equal(caps, []int{last}) {
				t.Errorf("capped roast rounds %v, want [%d] (the round after the last fix round)", caps, last)
			}
			l, err := Parse(ledger)
			if err != nil {
				t.Fatal(err)
			}
			e := mustEntry(t, l, f.ID)
			if e.Status != StatusEscalated || !e.Parked || e.Reason != SpentCause(last) {
				t.Errorf("entry %+v, want escalated, parked, %q", e, SpentCause(last))
			}
		})
	}
}

// A redesign the step-back recommends early in a cycle is that cycle's
// step-back (fix-loop-depth §3): it adds no rounds, a second redesign in the
// same cycle is refused (local), and the cycle's third round is not forced.
func TestCodeEarlyRedesignIsTheCyclesStepBack(t *testing.T) {
	t.Parallel()
	rf := roastFinding("Blocking", "a.go:1")
	f := roastIn(rf.Location, rf.Claim, "Blocking")
	ledger := NewLedger().Merge(SourceCodeRoast, 1, []Finding{f}).Render()
	r := newTopRunRealStepBack(t)
	codeLedgerWorld(t, r, &ledger)
	codeRoundsNeverConverge(r, 6, rf)
	redesign := wftest.SubmitAt("StepBackAgent", StepBackResult{
		Decision: "redesign", Triggers: []StepBackTrigger{"recurrence"}, Summary: "s", Target: "the target design", Pattern: "p", Clusters: []StepBackCluster{},
		Redesign: &StepBackRedesign{Changes: "c", To: "t", Dissolves: []RoundItemID{}, Remains: []RoundItemID{}, Scope: "inside", Recommendation: "x"}})
	land := codePlanLandings(t, r, &ledger, f.ID)
	steps := []wftest.Step{designDone(), codeDrained(),
		codePlanRoast(t, &ledger, 1, f), redesign, wftest.SubmitAt("fakeRedesignRun", RedesignResult{Outcome: Applied, Base: headH1, Head: headH2, AmendRounds: 1}), codeDrained(),
		codePlanRoast(t, &ledger, 2, f), redesign, r.scopeStep()}
	steps = append(append(steps, codePlanned(f.ID)...), land(2))
	for k := 3; k <= 5; k++ {
		steps = append(steps, codePlanRoast(t, &ledger, k, f), wftest.SubmitAt("StepBackAgent", stepBackLocal()), r.scopeStep())
		steps = append(append(steps, codePlanned(f.ID)...), land(k))
	}
	steps = append(steps, cappedDepthRoast(t, &ledger, 6, f))
	tr := r.run(t, Options{Autonomous: true}, append(steps, reportSteps()...)...)
	if tr.Terminal() != "Done" {
		t.Fatalf("terminal %q; route %v", tr.Terminal(), tr.Route())
	}
	if n := routeVisits(tr, "AmendDesign"); n != 1 {
		t.Errorf("%d redesign cycles, want 1 (the cycle's one step-back)", n)
	}
	if n := routeVisits(tr, "RoastCode"); n != 6 {
		t.Errorf("%d code roast rounds, want 6 (the early step-back adds none)", n)
	}
	for _, j := range tr.Journal() {
		if j.Kind == wf.JournalInstructionIssued && j.State == "StepBackAgent" {
			switch d := string(j.Data); {
			case strings.Contains(d, "This round is: "+roundKindForced):
				t.Errorf("a step-back was forced in a cycle that had taken its step-back")
			case !strings.Contains(d, "This round is: "+roundKindOrdinary):
				t.Errorf("a step-back names no round kind")
			}
		}
	}
}

// An adopted run's redesigns, taken before codeStepBackCycle was journaled,
// count as cycle 1's step-back.
func TestCodeScheduleOf(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		rounds, cycle, redesigns int
		done, last               int
	}{
		{0, 0, 0, 0, 0},
		{1, 0, 0, 0, 0},
		{3, 0, 0, 2, 0},
		{3, 1, 1, 2, 1},
		{3, 0, 1, 2, 1}, // adopted: a redesign in cycle 1
		{5, 0, 1, 4, 1}, // adopted: still cycle 1's as rounds pass
		{6, 0, 1, 5, 1}, // adopted, deep round 6: cycle 2 keeps its forced step-back
		{6, 0, 2, 5, 1}, // adopted: two redesigns, both possibly in cycle 1
		{2, 0, 2, 1, 1}, // adopted: cycle 1's
		{5, 1, 2, 4, 1}, // journaled: the counter wins
	} {
		done, last := codeScheduleOf(c.rounds, c.cycle, c.redesigns)
		if done != c.done || last != c.last {
			t.Errorf("codeScheduleOf(%d, %d, %d) = %d, %d; want %d, %d", c.rounds, c.cycle, c.redesigns, done, last, c.done, c.last)
		}
	}
	// The reviewer's case: one redesign in cycle 1 under the old counters,
	// then local fixes; deep round 6's step-back is forced.
	if done, last := codeScheduleOf(6, 0, 1); !(FixDepth{Cycles: 2}).StepBackForced(done, last) {
		t.Errorf("adopted deep round 6 (one cycle-1 redesign) is not a forced step-back: done %d, last %d", done, last)
	}
	// Review round 2 (post-cap): two pre-schedule redesigns may both have
	// fallen in rounds 1 and 2 (the old cap allowed any two). Their cycle must
	// not move as rounds pass, and deep cycle 2 keeps its forced step-back.
	_, first := codeScheduleOf(3, 0, 2)
	for rounds := 3; rounds <= 6; rounds++ {
		if _, last := codeScheduleOf(rounds, 0, 2); last != first {
			t.Errorf("two legacy redesigns: lastCycle %d at roast %d, %d at roast 3: it moves", last, rounds, first)
		}
	}
	if done, last := codeScheduleOf(6, 0, 2); !(FixDepth{Cycles: 2}).StepBackForced(done, last) {
		t.Errorf("adopted deep round 6 (two legacy redesigns) is not a forced step-back: done %d, last %d", done, last)
	}
}

// At deep depth, cycle 1's early redesign leaves cycle 2 its own forced
// step-back (fix round 6): the redesign edge journals its cycle, so the
// adopted-run reading (the latest completed round's cycle) never applies.
func TestCodeRedesignJournalsItsCycle(t *testing.T) {
	t.Parallel()
	rf := roastFinding("Blocking", "a.go:1")
	f := roastIn(rf.Location, rf.Claim, "Blocking")
	ledger := NewLedger().Merge(SourceCodeRoast, 1, []Finding{f}).Render()
	r := newTopRunRealStepBack(t)
	r.params[DepthParam] = DepthDeep
	codeLedgerWorld(t, r, &ledger)
	codeRoundsNeverConverge(r, 9, rf)
	land := codePlanLandings(t, r, &ledger, f.ID)
	steps := []wftest.Step{designDone(), codeDrained(),
		codePlanRoast(t, &ledger, 1, f), wftest.SubmitAt("StepBackAgent", StepBackResult{
			Decision: "redesign", Triggers: []StepBackTrigger{"recurrence"}, Summary: "s", Target: "the target design", Pattern: "p", Clusters: []StepBackCluster{},
			Redesign: &StepBackRedesign{Changes: "c", To: "t", Dissolves: []RoundItemID{}, Remains: []RoundItemID{}, Scope: "inside", Recommendation: "x"}}),
		wftest.SubmitAt("fakeRedesignRun", RedesignResult{Outcome: Applied, Base: headH1, Head: headH2, AmendRounds: 1}), codeDrained()}
	for k := 2; k <= 8; k++ {
		steps = append(steps, codePlanRoast(t, &ledger, k, f), wftest.SubmitAt("StepBackAgent", stepBackLocal()), r.scopeStep())
		steps = append(append(steps, codePlanned(f.ID)...), land(k))
	}
	steps = append(steps, cappedDepthRoast(t, &ledger, 9, f))
	tr := r.run(t, Options{Autonomous: true}, append(steps, reportSteps()...)...)
	if tr.Terminal() != "Done" {
		t.Fatalf("terminal %q; route %v", tr.Terminal(), tr.Route())
	}
	var forced []int
	n := 0
	for _, j := range tr.Journal() {
		if j.Kind == wf.JournalInstructionIssued && j.State == "StepBackAgent" {
			n++
			if strings.Contains(string(j.Data), "This round is: "+roundKindForced) {
				forced = append(forced, n)
			}
		}
	}
	if !slices.Equal(forced, []int{6}) {
		t.Errorf("forced step-backs at %v, want [6] (cycle 2's own)", forced)
	}
}

// review round 1, finding 4: one escalation that needs a decision, in the
// same set as findings the spent schedule parks, brings only itself to
// FindingDecision; the spent finding is parked without asking (attended).
func TestSpentFindingsParkBesideARealEscalation(t *testing.T) {
	t.Parallel()
	rf := roastFinding("Blocking", "a.go:1")
	f := roastIn(rf.Location, rf.Claim, "Blocking")
	x := roastIn("design.md:3", "the queue owner is undecided", "Should-fix")
	l := NewLedger().Merge(SourceCodeRoast, 1, []Finding{f, x})
	asRecorded(l, &f, &x)
	esc, err := Escalate(mustEntry(t, l, x.ID), "needs a design decision: who owns the queue")
	if err != nil {
		t.Fatal(err)
	}
	ledger := l.Update(esc).Render()
	r := newTopRunRealStepBack(t)
	r.params[DepthParam] = DepthQuick
	codeLedgerWorld(t, r, &ledger)
	codeRoundsNeverConverge(r, 3, rf)
	land := codePlanLandings(t, r, &ledger, f.ID)
	steps := []wftest.Step{designDone(), codeDrained()}
	for k := 1; k <= 2; k++ {
		steps = append(steps, codePlanRoast(t, &ledger, k, f),
			wftest.SubmitAt("StepBackAgent", stepBackLocal()), r.scopeStep())
		steps = append(append(steps, codePlanned(f.ID)...), land(k))
	}
	steps = append(steps, cappedDepthRoast(t, &ledger, 3, f), wftest.AnswerAt("FindingDecision", string(findingKeepAndFile)),
		wftest.AnswerAt("finish/Menu", "coordinator"))
	tr := r.run(t, Options{}, steps...)
	if tr.Terminal() != "Done" {
		t.Fatalf("terminal %q; route %v", tr.Terminal(), tr.Route())
	}
	assertRouteOrderIn(t, tr.Route(), "", "LedgerCheck", "LedgerSpentKeep", "LedgerDecisionGated", "FindingDecision", "LedgerKeep")
	var doc string
	for _, k := range appliedKeys(r.world, "finding-decision/") {
		raw, _ := k.Args["stdin"].(string)
		b, _ := base64.StdEncoding.DecodeString(raw)
		doc = string(b)
	}
	if !strings.Contains(doc, x.ID) || strings.Contains(doc, mustEntry(t, l, f.ID).ID) {
		t.Errorf("the decision document lists %q; want only %s, not the spent %s", doc, x.ID, f.ID)
	}
	got, err := Parse(ledger)
	if err != nil {
		t.Fatal(err)
	}
	if e := mustEntry(t, got, f.ID); e.Status != StatusEscalated || !e.Parked || e.Reason != SpentCause(3) {
		t.Errorf("spent entry %+v, want escalated, parked, %q", e, SpentCause(3))
	}
}

// Review round 2 (post-cap): report-status reads the parked findings from
// findings.json exactly as Ledger.Render writes it, with awk alone: a live
// parked Should-fix (with history) is outstanding, and a fixed one is not.
func TestReportStatusReadsTheRenderedParkedLedger(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	run, err := os.ReadFile("../../tests/super-auto/fixtures/report-status/clean.md")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "run.md"), run, 0o644); err != nil {
		t.Fatal(err)
	}
	f := roastIn("calc.go:7", "Div by zero panics", "Should-fix")
	l := NewLedger().Merge(SourceCodeRoast, 1, []Finding{f})
	asRecorded(l, &f)
	l = EscalateSpent(l, OwnerCode, 6)
	k, err := KeepEntry(mustEntry(t, l, f.ID), true)
	if err != nil {
		t.Fatal(err)
	}
	status := func(l Ledger) string {
		if err := os.WriteFile(filepath.Join(dir, FindingsPath), []byte(l.Render()), 0o644); err != nil {
			t.Fatal(err)
		}
		out, err := exec.Command("bash", realReportStatus(t), filepath.Join(dir, "run.md"), "--tip", "3f9c2e1").Output()
		if err != nil {
			t.Fatalf("report-status: %v", err)
		}
		return strings.SplitN(string(out), "\n", 2)[0]
	}
	parked := l.Update(k)
	if got := status(parked); got != "status: not ready: 1 findings parked" {
		t.Errorf("parked: %q", got)
	}
	ap, err := Apply(mustEntry(t, parked, f.ID), "b", "s")
	if err != nil {
		t.Fatal(err)
	}
	if got := status(parked.Update(ap)); got != "status: clean" {
		t.Errorf("fixed: %q", got)
	}
}

// A redesign in cycle 2 (deep, fix round 4) is journaled as cycle 2's
// step-back, so round 6 is not forced; without the journal it would read as
// cycle 1's (codeScheduleOf's adopted reading) and force round 6.
func TestCodeCycleTwoRedesignIsJournaled(t *testing.T) {
	t.Parallel()
	rf := roastFinding("Blocking", "a.go:1")
	f := roastIn(rf.Location, rf.Claim, "Blocking")
	ledger := NewLedger().Merge(SourceCodeRoast, 1, []Finding{f}).Render()
	r := newTopRunRealStepBack(t)
	r.params[DepthParam] = DepthDeep
	codeLedgerWorld(t, r, &ledger)
	codeRoundsNeverConverge(r, 9, rf)
	redesign := wftest.SubmitAt("StepBackAgent", StepBackResult{
		Decision: "redesign", Triggers: []StepBackTrigger{"recurrence"}, Summary: "s", Target: "the target design", Pattern: "p", Clusters: []StepBackCluster{},
		Redesign: &StepBackRedesign{Changes: "c", To: "t", Dissolves: []RoundItemID{}, Remains: []RoundItemID{}, Scope: "inside", Recommendation: "x"}})
	land := codePlanLandings(t, r, &ledger, f.ID)
	steps := []wftest.Step{designDone(), codeDrained()}
	for k := 1; k <= 8; k++ {
		steps = append(steps, codePlanRoast(t, &ledger, k, f))
		if k == 3 || k == 4 {
			if k == 3 { // cycle 1's forced round, answered local
				steps = append(steps, wftest.SubmitAt("StepBackAgent", stepBackLocal()), r.scopeStep())
				steps = append(append(steps, codePlanned(f.ID)...), land(k))
				continue
			}
			steps = append(steps, redesign, wftest.SubmitAt("fakeRedesignRun", RedesignResult{Outcome: Applied, Base: headH1, Head: headH2, AmendRounds: 1}), codeDrained())
			continue
		}
		steps = append(steps, wftest.SubmitAt("StepBackAgent", stepBackLocal()), r.scopeStep())
		steps = append(append(steps, codePlanned(f.ID)...), land(k))
	}
	steps = append(steps, cappedDepthRoast(t, &ledger, 9, f))
	tr := r.run(t, Options{Autonomous: true}, append(steps, reportSteps()...)...)
	if tr.Terminal() != "Done" {
		t.Fatalf("terminal %q; route %v", tr.Terminal(), tr.Route())
	}
	var forced []int
	n := 0
	for _, j := range tr.Journal() {
		if j.Kind == wf.JournalInstructionIssued && j.State == "StepBackAgent" {
			n++
			if strings.Contains(string(j.Data), "This round is: "+roundKindForced) {
				forced = append(forced, n)
			}
		}
	}
	if !slices.Equal(forced, []int{3}) {
		t.Errorf("forced step-backs at %v, want [3] (cycle 2 took its step-back at round 4)", forced)
	}
}

// spw-033 (preview-guard-terra seq 4529-4635): a fix round's re-entry that
// ends blocked after a roast round ran leaves the loop through the code-roast
// ledger exit, its open findings escalated (parked in an autonomous run), and
// the run reaches the report and the finish: the work earlier launches landed
// was roasted, so this is never "code did not land".
func TestBlockedReentryLeavesThroughTheLedgerExit(t *testing.T) {
	t.Parallel()
	rf := roastFinding("Blocking", "a.go:1")
	f := roastIn(rf.Location, rf.Claim, "Blocking")
	ledger := NewLedger().Merge(SourceCodeRoast, 1, []Finding{f}).Render()
	r := newTopRun(t)
	codeLedgerWorld(t, r, &ledger)
	codeRoundsNeverConverge(r, 1, rf)
	blocked := CodeResult{Outcome: CodeBlockedOutcome, ReviewVerdict: "not-run", EpicID: "demo-1", InvocationID: "reenter-1"}
	steps := []wftest.Step{designDone(), codeDrained(),
		roastRound(NotConverged, 1, topReport1), wftest.SubmitAt("StepBackAgent", stepBackLocal()), r.scopeStep()}
	steps = append(append(steps, codePlanned(f.ID)...), wftest.SubmitAt("fakeCodeRun", blocked))
	tr := r.run(t, Options{Autonomous: true}, append(steps, reportSteps()...)...)
	if tr.Terminal() != "Done" {
		t.Fatalf("terminal %q; route %v", tr.Terminal(), tr.Route())
	}
	assertRouteOrderIn(t, tr.Route(), "", "ReenterCode", "ReportCollect", "CodeLanded", "LedgerCheck", "FinalSHAGate", "Report", "Finish", "Done")
	if n := routeVisits(tr, "RoastCode"); n != 1 {
		t.Errorf("%d code roast rounds, want 1 (nothing new landed to roast)", n)
	}
	l, err := Parse(ledger)
	if err != nil {
		t.Fatal(err)
	}
	if e := mustEntry(t, l, f.ID); e.Status != StatusEscalated || !e.Parked {
		t.Errorf("entry %+v, want escalated and parked (autonomous)", e)
	}
	var exit bool
	for _, e := range wftest.Applied(r.world) {
		if b, _ := json.Marshal(e.Args); strings.Contains(string(b), "reentry-blocked") {
			exit = true
		}
	}
	if !exit {
		t.Error("no roastCodeExit: reentry-blocked write")
	}
}

// spw-033 review round 1: a successor carrying its predecessor's code-roast
// rounds has roasted landed code even before its own first round. Its first
// Code launch that does not drain leaves through the code-roast ledger exit
// (findings parked), never "code did not land".
func TestSuccessorBlockedLaunchLeavesThroughTheLedgerExit(t *testing.T) {
	t.Parallel()
	rf := roastFinding("Blocking", "a.go:1")
	f := roastIn(rf.Location, rf.Claim, "Blocking")
	ledger := NewLedger().Merge(SourceCodeRoast, 1, []Finding{f}).Render()
	r := newTopRun(t)
	codeLedgerWorld(t, r, &ledger)
	wftest.Set(r.world, shell.Observe(shell.Run("bash", "-c", carriedRoundsScript, "carried-rounds", "/records", "demo", "pr")), shell.Result{Stdout: "2 /records/demo-roast-pr-2.md\n"})
	blocked := CodeResult{Outcome: CodeBlockedOutcome, ReviewVerdict: "not-run", EpicID: "demo-1", InvocationID: "code", ReviewArg: drainedCodeResult().ReviewArg}
	tr := r.run(t, Options{Autonomous: true}, append([]wftest.Step{designDone(), wftest.SubmitAt("fakeCodeRun", blocked)}, reportSteps()...)...)
	if tr.Terminal() != "Done" {
		t.Fatalf("terminal %q; route %v", tr.Terminal(), tr.Route())
	}
	assertRouteOrderIn(t, tr.Route(), "", "CodeLanded", "LedgerCheck", "FinalSHAGate", "Report")
	l, err := Parse(ledger)
	if err != nil {
		t.Fatal(err)
	}
	if e := mustEntry(t, l, f.ID); e.Status != StatusEscalated || !e.Parked {
		t.Errorf("entry %+v, want escalated and parked (autonomous)", e)
	}
}

func TestCodeCapBriefsKeptFindingsBeforeFinalSHA(t *testing.T) {
	t.Parallel()
	rf := roastFinding("Blocking", "a.go:1")
	f := roastIn(rf.Location, rf.Claim, "Blocking")
	ledger := NewLedger().Merge(SourceCodeRoast, 1, []Finding{f}).Render()
	r := newTopRunRealStepBack(t)
	r.params[DepthParam] = DepthQuick
	codeLedgerWorld(t, r, &ledger)
	codeRoundsNeverConverge(r, 3, rf)
	land := codePlanLandings(t, r, &ledger, f.ID)
	written := map[string]bool{}
	gateClosed := false
	ledgerApply := rInvalidFiles.get(r.world)
	rInvalidFiles.set(r.world, func(e wf.ExternalEffect) {
		ledgerApply(e)
		var argv []string
		raw, _ := json.Marshal(e.Args["argv"])
		_ = json.Unmarshal(raw, &argv)
		if e.Adapter != "shell" || len(argv) < 5 {
			return
		}
		switch {
		case argv[3] == "kept-brief" || argv[3] == "park" && len(argv) >= 6 && argv[5] == ParkKeptUnbriefed:
			written[argv[4]] = true
		case argv[3] == "kept-brief-finish" && argv[4] == "K1":
			gateClosed = true
		}
	})
	wftest.WrapRead(r.world, func(next func(wf.ObservationDesc) (json.RawMessage, bool)) func(wf.ObservationDesc) (json.RawMessage, bool) {
		return func(d wf.ObservationDesc) (json.RawMessage, bool) {
			argv, _ := json.Marshal(d.Args["argv"])
			if d.Adapter == "shell" && strings.Contains(string(argv), `"late-kept-gates"`) {
				if written["K1"] && !gateClosed {
					raw, _ := json.Marshal(shell.Result{Stdout: `["G1"]`})
					return raw, true
				}
				return emptyTree()
			}
			if d.Adapter == "shell" && strings.Contains(string(argv), `"late-kept-tree"`) {
				rows := []string{`{"id":"E1","issue_type":"epic","status":"open"}`}
				for _, id := range []string{"K1", "K2"} {
					if !written[id] {
						rows = append(rows, fmt.Sprintf(`{"id":%q,"parent":"E1","issue_type":"task","status":"open","title":"ledger-kept: allocation test","labels":["sp:E1","sp:needs-brief"]}`, id))
					} else if id == "K1" {
						// A brief body and size can persist before gate
						// closure. The final check must reconcile it.
						rows = append(rows, `{"id":"K1","parent":"E1","issue_type":"task","status":"open","labels":["sp:E1"],"metadata":{"sp_size":{"files":["worker_test.go"],"criteria":1,"interfaces":[],"open_questions":[]}},"dependencies":[{"type":"blocks","depends_on_id":"G1"}]}`)
					}
				}
				raw, _ := json.Marshal(shell.Result{Stdout: "[" + strings.Join(rows, ",") + "]"})
				return raw, true
			}
			return next(d)
		}
	})
	steps := []wftest.Step{designDone(), codeDrained()}
	for k := 1; k <= 2; k++ {
		steps = append(steps, codePlanRoast(t, &ledger, k, f),
			wftest.SubmitAt("StepBackAgent", stepBackLocal()), r.scopeStep())
		steps = append(append(steps, codePlanned(f.ID)...), land(k))
	}
	brief := scopeSizeRepairOut{
		Briefs:    []keptBrief{{ID: "K1", Description: "Test the existing allocation path.", Size: TaskSize{Files: []string{"worker_test.go"}, Criteria: 1, Interfaces: []string{}, OpenQuestions: []string{}}}},
		Unbriefed: []keptUnbriefed{{ID: "K2", Reason: "No owner has decided the caption allocation policy."}},
	}
	steps = append(steps, cappedDepthRoast(t, &ledger, 3, f), wftest.SubmitAt("CodeKeptBrief", brief))
	steps = append(steps, reportSteps()...)
	tr := r.run(t, Options{}, steps...)
	assertRouteOrderIn(t, tr.Route(), "", "LedgerSpentKeep", "LedgerOnwardGated", "CodeKeptBrief", "CodeKeptChecked", "FinalSHAGate", "Report")
	if !written["K1"] || !written["K2"] {
		t.Fatalf("want K1 briefed and K2 parked, wrote %v", written)
	}
	if !gateClosed {
		t.Fatal("the checked brief must release K1’s remaining brief gate")
	}
}

func TestCodeKeptAdmissionAfterAdoption(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, row, excluded, gates string
		closeGate, invalid         bool
		skip                       int
	}{
		{
			name:     "cursor-excluded orphan",
			row:      `{"id":"orphan","parent":"outside","issue_type":"task","status":"open","labels":["sp:E1"]}`,
			excluded: "orphan\n", gates: "[]",
		},
		{
			name:  "brief saved before its gate closed",
			row:   `{"id":"K1","parent":"E1","issue_type":"task","status":"open","labels":["sp:E1"],"metadata":{"sp_size":{"files":["worker_test.go"],"criteria":1,"interfaces":[],"open_questions":[]}},"dependencies":[{"type":"blocks","depends_on_id":"G1"}]}`,
			gates: `["G1"]`, closeGate: true,
		},
		{
			name:  "valid and incomplete briefs share a batch",
			row:   `{"id":"K1","parent":"E1","issue_type":"task","status":"open","labels":["sp:E1"],"metadata":{"sp_size":{"files":["worker_test.go"],"criteria":1,"interfaces":[],"open_questions":[]}},"dependencies":[{"type":"blocks","depends_on_id":"G1"}]}`,
			gates: `["G1","G2"]`, closeGate: true, invalid: true,
		},
		{
			name:  "brief gate close skipped after a size edit",
			row:   `{"id":"K1","parent":"E1","issue_type":"task","status":"open","labels":["sp:E1"],"metadata":{"sp_size":{"files":["worker_test.go"],"criteria":1,"interfaces":[],"open_questions":[]}},"dependencies":[{"type":"blocks","depends_on_id":"G1"}]}`,
			gates: `["G1"]`, skip: 3,
		},
		{
			name:  "last permitted close is still verified",
			row:   `{"id":"K1","parent":"E1","issue_type":"task","status":"open","labels":["sp:E1"],"metadata":{"sp_size":{"files":["worker_test.go"],"criteria":1,"interfaces":[],"open_questions":[]}},"dependencies":[{"type":"blocks","depends_on_id":"G1"}]}`,
			gates: `["G1"]`, closeGate: true, skip: 2,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rf := roastFinding("Blocking", "a.go:1")
			f := roastIn(rf.Location, rf.Claim, "Blocking")
			ledger := NewLedger().Merge(SourceCodeRoast, 1, []Finding{f}).Render()
			r := newTopRun(t)
			codeLedgerWorld(t, r, &ledger)
			closed, relabelled, parked := false, false, false
			closeAttempts := 0
			stops := tc.skip > 0 && !tc.closeGate
			ledgerApply := rInvalidFiles.get(r.world)
			rInvalidFiles.set(r.world, func(e wf.ExternalEffect) {
				ledgerApply(e)
				var argv []string
				raw, _ := json.Marshal(e.Args["argv"])
				_ = json.Unmarshal(raw, &argv)
				if e.Adapter != "shell" || len(argv) < 7 {
					return
				}
				switch {
				case argv[3] == "kept-brief-finish" && argv[4] == "K1" && argv[6] == "true":
					closeAttempts++
					closed = closeAttempts > tc.skip
				case argv[3] == "kept-brief-finish" && argv[4] == "K2" && argv[6] == "false":
					relabelled = true
				case argv[3] == "park" && argv[4] == "K2" && argv[5] == ParkKeptUnbriefed:
					parked = true
				}
			})
			wftest.Set(r.world, shell.Observe(shell.Run("bash", "-c", carriedRoundsScript, "carried-rounds", "/records", "demo", "pr")), shell.Result{Stdout: "2 /records/demo-roast-pr-2.md\n"})
			wftest.WrapRead(r.world, func(next func(wf.ObservationDesc) (json.RawMessage, bool)) func(wf.ObservationDesc) (json.RawMessage, bool) {
				return func(d wf.ObservationDesc) (json.RawMessage, bool) {
					argv, _ := json.Marshal(d.Args["argv"])
					var value string
					switch {
					case strings.Contains(string(argv), `"late-kept-tree"`):
						value = `[{"id":"E1","issue_type":"epic","status":"open"},` + tc.row
						if tc.invalid && !parked {
							label := ""
							if relabelled {
								label = `,"sp:needs-brief"`
							}
							value += `,{"id":"K2","parent":"E1","issue_type":"task","status":"open","labels":["sp:E1"` + label + `],"dependencies":[{"type":"blocks","depends_on_id":"G2"}]}`
						}
						value += "]"
					case strings.Contains(string(argv), `"late-kept-gates"`):
						value = tc.gates
						if closed {
							value = "[]"
							if tc.invalid && !parked {
								value = `["G2"]`
							}
						}
					case strings.Contains(string(argv), `"late-kept-excluded"`):
						value = tc.excluded
					default:
						return next(d)
					}
					raw, _ := json.Marshal(shell.Result{Stdout: value})
					return raw, true
				}
			})
			blocked := CodeResult{Outcome: CodeBlockedOutcome, ReviewVerdict: "not-run", EpicID: "demo-1", InvocationID: "code", ReviewArg: drainedCodeResult().ReviewArg}
			steps := []wftest.Step{designDone(), wftest.SubmitAt("fakeCodeRun", blocked)}
			if tc.invalid {
				steps = append(steps, wftest.SubmitAt("CodeKeptBrief", scopeSizeRepairOut{Unbriefed: []keptUnbriefed{{ID: "K2", Reason: "decision pending"}}}))
			}
			if !stops {
				steps = append(steps, reportSteps()...)
			}
			tr := r.run(t, Options{Autonomous: true}, steps...)
			if stops {
				if routeHas(tr, "FinalSHAGate") || tr.Terminal() != "StopRestart" {
					t.Fatalf("the workflow must recheck skipped closes and stop on no progress: %v", tr.Route())
				}
				return
			}
			assertRouteOrderIn(t, tr.Route(), "", "CodeKeptAdmission", "FinalSHAGate", "Report")
			if routeHas(tr, "CodeKeptBrief") != tc.invalid {
				t.Fatalf("only the incomplete brief should dispatch repair: %v", tr.Route())
			}
			if closed != tc.closeGate || tc.invalid && (!relabelled || !parked) {
				t.Fatalf("closed=%v relabelled=%v parked=%v; route %v", closed, relabelled, parked, tr.Route())
			}
		})
	}
}
