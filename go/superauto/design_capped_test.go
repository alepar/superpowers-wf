package superauto

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/git"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

// A design roast at its cap never ends a run by itself (owner's ruling: "at
// the roast cap, the workflow proceeds with the open findings recorded"). The
// spent schedule goes straight to the ledger exit, which parks the open
// findings (TestDesignRoastFollowsTheDepthSchedule). The one other way out of
// the loop is a redesign thrash, which asks the CappedGate: an autonomous run
// is answered proceed, an attended run asks the person, and only the person's
// stop reaches DesignCappedBlocking.

// thrashSteps drives a design to a redesign thrash in round 1: the roast
// confirms a Blocking finding, the step-back calls a redesign, and the
// designer reports the spec is past lastGood.
func thrashSteps() []wftest.Step {
	redesign := StepBackResult{Decision: "redesign", Triggers: []StepBackTrigger{"recurrence"}, Summary: "one decision", Target: "the target design", Pattern: "r1 [Blocking] § Rollback", Clusters: []StepBackCluster{},
		Redesign: &StepBackRedesign{Changes: "§ Rollback", To: "a journaled rollback", Dissolves: []RoundItemID{}, Remains: []RoundItemID{}, Scope: "inside", Recommendation: "change the owner"}}
	return append(designThroughCoverage(), roastRound(NotConverged, 1, "/records/demo-roast-design-1.md"),
		wftest.SubmitAt("Step1", redesign), amendDraft(LastGoodBreach, amendLastGood))
}

func TestCappedGateStopIsOnlyAPersonsAnswer(t *testing.T) {
	t.Parallel()
	for _, p := range designView(t).Policy {
		if p.Gate == "CappedGate" && p.Answer != string(cappedProceed) {
			t.Errorf("policy answers CappedGate %q when %s: only a person stops a design there", p.Answer, p.When)
		}
	}
	// The run-ending terminals are reached only from the design's capped exit.
	for _, c := range []struct {
		def      *wf.Def
		terminal string
	}{{Definition(), "StopCappedBlocking"}, {SuperDesign(), "CappedBlocking"}} {
		v := wf.Inspect(c.def)
		n := 0
		for _, s := range v.States {
			for _, e := range s.Edges {
				if e.To != c.terminal {
					continue
				}
				n++
				if s.Name != "Design" || e.Label != s.Exits["DesignCappedBlocking"] {
					t.Errorf("%s: %s reaches %s by %q, want only the design's capped exit", v.Name, s.Name, c.terminal, e.Label)
				}
			}
		}
		if n != 1 {
			t.Errorf("%s: %d edges reach %s, want 1 (adoption: the terminal stays)", v.Name, n, c.terminal)
		}
	}
}

// An autonomous run whose redesign thrashes is not stopped and waits for
// nobody: the gate is answered proceed, the open finding goes back to the
// fixer while the schedule has a round, and with the schedule spent the
// ledger exit parks it and the design ends ready.
func TestAutonomousThrashProceedsAndParksTheOpenFinding(t *testing.T) {
	t.Parallel()
	f := roastIn("§ Rollback", "the rollback path is undefined", "Blocking")
	l := NewLedger().Merge(SourceDesignRoast, 1, []Finding{f})
	w, _ := designLedgerWorld(t, &l, func(*Ledger) {}, bd.Issue{ID: "l1"})
	steps := append(thrashSteps(), proposeStep(f.ID), crossCheckClean(), wftest.SubmitAt("Fix", fixOut{Fixed: true}))
	const last = 6 // standard depth: five fix rounds, then the capped round
	for r := 2; r < last; r++ {
		steps = append(steps, roastRound(NotConverged, 1, fmt.Sprintf("/records/demo-roast-design-%d.md", r)),
			wftest.SubmitAt("Step1", stepBackLocal()), proposeStep(f.ID), crossCheckClean(), wftest.SubmitAt("Fix", fixOut{Fixed: true}))
	}
	steps = append(steps, roastRound(Capped, 1, fmt.Sprintf("/records/demo-roast-design-%d.md", last)),
		wftest.SubmitAt("GraphJudge", graphProposal{Applied: 1, Proposed: 1}))
	tr := runDesignAt(t, realStepBackRoot(t), Options{Autonomous: true}, w, map[string]string{DepthParam: DepthStandard}, steps...)
	if tr.Terminal() != "DesignReady" {
		t.Fatalf("terminal %q; route %v", tr.Terminal(), tr.Route())
	}
	// The gate is passed once, at the thrash. The capped round after it is the
	// spent schedule: it goes to the ledger exit without the gate, though the
	// redesign's thrash result is still the latest one.
	if visitsOf(tr, "CappedGate") != 1 || visitsOf(tr, "LedgerSpentKeep") != 1 || visitsOf(tr, "DesignCappedBlocking") != 0 {
		t.Errorf("route %v, want the gate passed once, the finding parked at the cap and no capped terminal", tr.Route())
	}
	e := mustEntry(t, l, f.ID)
	if e.Status != StatusEscalated || !e.Parked || e.Reason != SpentCause(last) {
		t.Errorf("entry %+v, want escalated, parked, %q", e, SpentCause(last))
	}
}

// An attended run is asked. Its stop ends at the capped terminal as before;
// its proceed goes on to the ledger exit.
func TestAttendedThrashAsksThePerson(t *testing.T) {
	t.Parallel()
	run := func(extra ...wftest.Step) *wftest.Trace {
		f := roastIn("§ Rollback", "the rollback path is undefined", "Blocking")
		l := NewLedger().Merge(SourceDesignRoast, 1, []Finding{f})
		w, _ := designLedgerWorld(t, &l, func(*Ledger) {}, bd.Issue{ID: "l1"})
		return runDesignAt(t, realStepBackRoot(t), Options{PlanOneShot: true}, w, map[string]string{DepthParam: DepthStandard}, append(thrashSteps(), extra...)...)
	}
	asked := run()
	if asked.Terminal() != "" || asked.Route()[len(asked.Route())-1] != "super-design/CappedGate" {
		t.Fatalf("terminal %q, route %v: want the run waiting at the CappedGate", asked.Terminal(), asked.Route())
	}
	if stop := run(wftest.AnswerAt("CappedGate", string(cappedStop))); stop.Terminal() != "DesignCappedBlocking" {
		t.Errorf("stop: terminal %q, route %v", stop.Terminal(), stop.Route())
	}
	proceed := run(wftest.AnswerAt("CappedGate", string(cappedProceed)))
	if proceed.Terminal() != "" || visitsOf(proceed, "LedgerCheck") != 1 || visitsOf(proceed, "DesignCappedBlocking") != 0 {
		t.Errorf("proceed: terminal %q, route %v", proceed.Terminal(), proceed.Route())
	}
}

// The records a capped design leaves read not ready: the real report-status
// counts the parked finding, and a super-auto run over them builds the code,
// ends partial and lists the finding in report.md and the handback.
func TestCappedDesignRunsCodeAndEndsPartial(t *testing.T) {
	t.Parallel()
	needBash(t)
	f := roastIn("§ Rollback", "the rollback path is undefined", "Blocking")
	l := EscalateSpent(NewLedger().Merge(SourceDesignRoast, 3, []Finding{f}), OwnerDesign, 3)
	kept, err := KeepEntry(mustEntry(t, l, f.ID), true)
	if err != nil {
		t.Fatal(err)
	}
	l = l.Update(kept)

	dir := t.TempDir()
	clean, err := os.ReadFile("../../tests/super-auto/fixtures/report-status/clean.md")
	if err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{RunMDPath: string(clean), FindingsPath: l.Render()} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	out, err := exec.Command("bash", "../../skills/super-auto/scripts/report-status", filepath.Join(dir, RunMDPath), "--tip", "3f9c2e1").Output()
	if err != nil {
		t.Fatalf("report-status: %v", err)
	}
	status := strings.TrimSpace(strings.SplitN(string(out), "\n", 2)[0])
	if status != "status: not ready: 1 findings parked" {
		t.Fatalf("report-status over a capped design's ledger printed %q, want not ready", status)
	}

	r := newTopRun(t)
	wftest.Set(r.world, shell.Observe(shell.Run("bash", "-c", receiptReadScript, "findings", "/records/"+FindingsPath)), shell.Result{Stdout: l.Render()})
	wftest.Set(r.world, shell.Observe(shell.Run("bash", r.skills+"/super-auto/scripts/report-status", rec(RunMDPath), "--tip", "tip1", "--predecessor", "").In(topWT)),
		shell.Result{Stdout: status + "\n"})
	tr := r.run(t, Options{Autonomous: true, SkipCodeRoast: true}, append([]wftest.Step{designDone(), codeDrained()}, reportSteps()...)...)
	if tr.Terminal() != "Done" {
		t.Fatalf("terminal %q, route %v", tr.Terminal(), tr.Route())
	}
	if !slices.ContainsFunc(tr.Route(), func(s string) bool { return strings.HasSuffix(s, "fakeCodeRun") }) || slices.Contains(tr.Route(), "StopCappedBlocking") {
		t.Errorf("route %v, want the code phase run and no capped stop", tr.Route())
	}
	if got := runEndedOutcome(t, tr); got != wf.Partial {
		t.Errorf("run_ended outcome = %s, want partial: the design left a parked Blocking finding", got)
	}
	line := mdText("[Blocking] § rollback: the rollback path is undefined (parked: fix budget spent (round 3))")
	capLine := "the design roast reached its cap (fix budget spent (round 3)) with findings still open: 1, Blocking among them: 1. The run went on with the design as it stood"
	for name, text := range map[string]string{"report.md": appliedReport(t, r.world), "handback.md": deliveredHandback(t, r.world)} {
		for _, want := range []string{status, line, capLine} {
			if !strings.Contains(text, want) {
				t.Errorf("%s lacks %q:\n%s", name, want, text)
			}
		}
	}
}

// The superdesign entry ends a design that proceeded past its cap at Ready,
// its existing exit for a design with parked findings; CappedBlocking is the
// person's stop only.
func TestSuperDesignEntryEndsACappedDesignReady(t *testing.T) {
	t.Parallel()
	for outcome, want := range map[DesignOutcome]string{DesignReadyOutcome: "Ready", DesignCappedBlockingOutcome: "CappedBlocking"} {
		w := newGateWorld()
		stubRunMD(w)
		wftest.Set(w, bd.Ready(""), []bd.Issue{})
		wftest.Set(w, git.MergeBase(".", "main", "HEAD"), "base")
		tr := wftest.New(buildSuperDesign(fakeDesign()), wftest.WithOptions(Options{Autonomous: true}), wftest.WithAssets(skillsRootDir(t)), wftest.WithParams(entryParamsFor(t)), wftest.WithWorld(w), wftest.WithTB(t)).
			Run(wftest.SubmitAt("fakeDesignRun", DesignResult{Outcome: outcome, EpicID: "E7"}))
		if tr.Terminal() != want {
			t.Errorf("%s: terminal %q, route %v", outcome, tr.Terminal(), tr.Route())
		}
	}
}
