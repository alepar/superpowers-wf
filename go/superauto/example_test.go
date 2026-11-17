package superauto

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/git"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

// The runtime invariants and section 4 obligations that structure alone cannot
// settle, as scenarios that run on the engine: every one drives the real
// definition (or the real super-code sub-definition) through wftest and asserts
// on the journal, the applied effects and the terminal.

func visits(tr *wftest.Trace, state string) int {
	n := 0
	for _, s := range tr.Route() {
		if s == state || strings.HasSuffix(s, "/"+state) {
			n++
		}
	}
	return n
}

// Invariant 13: two ready tasks merge one at a time. A merge intent is never
// journaled while another merge's result is still outstanding.
func TestScenarioSingleFlightMerge(t *testing.T) {
	w := newGateWorld()
	newTracker(w, trackedBead{ID: "t1"}, trackedBead{ID: "t2"})
	steps := append(append(taskScript(headH1), taskScript(headH2)...), finishScript()...)
	tr := wftest.New(codeHarness(false), wftest.WithOptions(Options{Autonomous: true}), wftest.WithAssets(skillsRootDir(t)), wftest.WithParams(harnessParams(t)), wftest.WithWorld(withNoLedger(w)), wftest.WithTB(t)).Run(steps...)

	var open int64
	var mergeInstances []string
	for _, r := range tr.Journal() {
		switch r.Kind {
		case wf.JournalEffectIntent:
			var d wf.EffectIntentData
			if err := json.Unmarshal(r.Data, &d); err != nil {
				t.Fatal(err)
			}
			if d.Effect.Adapter != "git" || d.Effect.Op != "merge" {
				continue
			}
			if open != 0 {
				t.Errorf("merge intent %d journaled while merge intent %d had no result", r.Seq, open)
			}
			open = r.Seq
			mergeInstances = append(mergeInstances, r.Instance)
		case wf.JournalEffectResult:
			var d wf.EffectResultData
			if err := json.Unmarshal(r.Data, &d); err != nil {
				t.Fatal(err)
			}
			if d.Intent == open {
				open = 0
			}
		}
	}
	if len(mergeInstances) != 2 {
		t.Fatalf("%d merge intents, want one per task; instances %v", len(mergeInstances), mergeInstances)
	}
	for i, id := range []string{"t1", "t2"} {
		if !strings.Contains(mergeInstances[i], "Round["+id+"]") {
			t.Errorf("merge %d came from instance %q, want Round[%s]", i, mergeInstances[i], id)
		}
	}
	if n := visits(tr, "Merge"); n != 2 {
		t.Errorf("%d Merge visits, want 2", n)
	}
	if tr.Terminal() != "harnessDrained" {
		t.Errorf("terminal %q, want harnessDrained; route %v", tr.Terminal(), tr.Route())
	}
}

// Invariant 11: the worktree add is journaled as intent, the executor dies
// before its result, and on resume the keyed effect reports already done, so it
// is recognised and not run a second time.
func TestScenarioCrashSafeIdempotentEffect(t *testing.T) {
	r := newTopRun(t)
	wftest.EffectDone(r.world, "git", "worktree_add", wf.KeyOf("worktree", "demo"))
	tr := wftest.New(Definition(), wftest.WithAssets(r.skills), wftest.WithParams(r.params), wftest.WithWorld(r.world), wftest.WithOptions(Options{}), wftest.WithTB(t)).
		Run(wftest.CrashAfterIntent("git", "worktree_add"), wftest.Resume())

	intents := map[int64]bool{}
	for _, rec := range records(tr, wf.JournalEffectIntent) {
		var d wf.EffectIntentData
		if err := json.Unmarshal(rec.Data, &d); err != nil {
			t.Fatal(err)
		}
		if d.Effect.Adapter == "git" && d.Effect.Op == "worktree_add" {
			intents[rec.Seq] = true
		}
	}
	if len(intents) != 1 {
		t.Fatalf("%d worktree_add intents, want exactly 1 (not re-issued after the crash)", len(intents))
	}
	results := 0
	for _, rec := range records(tr, wf.JournalEffectResult) {
		var d wf.EffectResultData
		if err := json.Unmarshal(rec.Data, &d); err != nil {
			t.Fatal(err)
		}
		if intents[d.Intent] {
			results++
			if d.Outcome != "done" {
				t.Errorf("worktree_add result outcome %q, want done (recognised, not re-applied)", d.Outcome)
			}
		}
	}
	if results != 1 {
		t.Errorf("%d results for the worktree_add intent, want 1", results)
	}
	for _, op := range appliedOps(r.world) {
		if op == "git.worktree_add" {
			t.Errorf("git.worktree_add was applied again after the crash")
		}
	}
	assertRouteOrder(t, tr.Route(), "Workspace", "super-design/RootBrainstorm")
}

// INVALID -> retry once -> BLOCKED (section 4): the reviewer's INVALID verdict
// is refused and re-dispatched once by Review's own Retry; the second one
// exhausts to the blocker (C3: no delegated attempt), and one triage pass escalates it. Nothing merges.
func TestScenarioInvalidRetryOnceBlocked(t *testing.T) {
	w := newGateWorld()
	newTracker(w, trackedBead{ID: "t1"})
	invalid := wftest.SubmitAt("Review", codeReviewVerdict{Verdict: verdictInvalid, Head: headH1})
	tr := wftest.New(codeHarness(false), wftest.WithOptions(Options{Autonomous: true}), wftest.WithAssets(skillsRootDir(t)), wftest.WithParams(harnessParams(t)), wftest.WithWorld(withNoLedger(w)), wftest.WithTB(t)).Run(script(
		wftest.SubmitAt("Implement", codeImplOut{Status: implDone, Head: headH1}),
		exhaust(2, invalid),
		wftest.SubmitAt("Triage", codeTriageOut{Verdict: triageEscalate}))...)

	attempts := 0
	for _, rec := range records(tr, wf.JournalInstructionIssued) {
		if rec.State == "Review" {
			attempts++
		}
	}
	if attempts != 2 {
		t.Errorf("%d Review dispatches, want 2 (INVALID is re-dispatched once, then the blocker)", attempts)
	}
	if n := visits(tr, "Blocker"); n != 1 {
		t.Errorf("%d Blocker visits, want 1", n)
	}
	if n := visits(tr, "Triage"); n != 1 {
		t.Errorf("%d Triage visits, want 1", n)
	}
	for _, op := range appliedOps(w) {
		if op == "git.merge" {
			t.Errorf("a blocked task merged")
		}
	}
	if tr.Terminal() != "harnessBlocked" {
		t.Errorf("terminal %q, want harnessBlocked; route %v", tr.Terminal(), tr.Route())
	}
	// The final review never ran, so the collect script gets the literal none.
	var res CodeResult
	for _, r := range records(tr, wf.JournalChildSettled) {
		var d wf.ChildSettledData
		if json.Unmarshal(r.Data, &d) == nil && d.State == "harnessRun" {
			if err := tr.DecodeValue(d.Result, &res); err != nil {
				t.Fatal(err)
			}
		}
	}
	if res.ReviewArg != "none" || res.ReviewVerdict != "not-run" {
		t.Errorf("blocked code result review %q / %q, want none / not-run", res.ReviewArg, res.ReviewVerdict)
	}
}

// A round in which no task lands ends on the engine by its stop reason: two
// tasks that both block (implementer blocked, triage escalates) make one
// RoundEnd with the blocked verdict, super-code exits blocked, and nothing
// merges. The null-swallowing retry rounds (null-retry twice, then outage or
// stalled) cannot be driven here: a null needs an Unavailable task read, whose
// backoff is a wait instruction wftest has no clock to advance, and an
// out-of-Enum agent answer is Refused, not null. reduceRound's table
// (TestReduceRound) pins those verdicts, and the stalled route itself runs in
// TestScenarioStalledCodeEndsStopStalled.
func TestScenarioUnlandedRoundEndsBlocked(t *testing.T) {
	w := newGateWorld()
	files := make(codeSnapshotFiles)
	wftest.OnApply(w, files.apply)
	gateOnRead(w, files.read)
	wftest.Set(w, bd.Show("E1"), bd.Issue{ID: "E1", Status: bd.Open})
	wftest.Set(w, git.RevParse("/wt", "HEAD"), "tip0")
	wftest.Set(w, bd.Show("t1"), bd.Issue{ID: "t1", Status: bd.Open})
	wftest.Set(w, bd.Show("t2"), bd.Issue{ID: "t2", Status: bd.Open})
	wftest.Set(w, codeReady, []TaskItem{{ID: "t1"}, {ID: "t2"}})
	wftest.Set(w, bd.CloseEligible("E1"), []string{})
	escalate := wftest.SubmitAt("Triage", codeTriageOut{Verdict: triageEscalate})
	tr := wftest.New(codeHarness(false), wftest.WithOptions(Options{Autonomous: true}), wftest.WithAssets(skillsRootDir(t)), wftest.WithParams(harnessParams(t)), wftest.WithWorld(withNoLedger(w)), wftest.WithTB(t)).
		Run(script(exhaust(2, implRefused), exhaust(2, implRefused), escalate, escalate)...)

	var verdicts []string
	for _, rec := range records(tr, wf.JournalAccepted) {
		if !strings.HasSuffix(rec.State, "RoundEnd") {
			continue
		}
		var d wf.AcceptedData
		if err := json.Unmarshal(rec.Data, &d); err != nil {
			t.Fatal(err)
		}
		var out codeRoundOut
		if err := tr.DecodeValue(d.Output, &out); err != nil {
			t.Fatal(err)
		}
		verdicts = append(verdicts, string(out.Round))
	}
	if strings.Join(verdicts, ",") != "blocked" {
		t.Errorf("RoundEnd verdicts %v, want [blocked]", verdicts)
	}
	for _, op := range appliedOps(w) {
		if op == "git.merge" {
			t.Errorf("a round with no landed task merged")
		}
	}
	if tr.Terminal() != "harnessBlocked" {
		t.Errorf("terminal %q, want harnessBlocked; route %v", tr.Terminal(), tr.Route())
	}
}

// A stalled code launch ends the top-level run stalled: the parent still
// collects (with no review to hand over), sweeps and reports, the report
// status is stalled, and the finish stops at FinishReady without a menu.
func TestScenarioStalledCodeEndsStopStalled(t *testing.T) {
	r := newTopRun(t)
	wftest.Set(r.world, shell.Observe(shell.Run("bash", r.skills+"/super-auto/scripts/report-status", rec(RunMDPath), "--tip", "tip1").In(topWT)),
		shell.Result{Stdout: "status: stalled at phase code\n"})
	steps := []wftest.Step{
		designDone(),
		wftest.SubmitAt("fakeCodeRun", CodeResult{Outcome: CodeStalledOutcome, ReviewArg: "none", ReviewVerdict: "not-run", EpicID: "demo-1", InvocationID: "inv-1"}),
	}
	tr := r.run(t, Options{}, steps...)

	if tr.Terminal() != "StopStalled" {
		t.Fatalf("terminal %q, want StopStalled; route %v", tr.Terminal(), tr.Route())
	}
	assertRouteOrder(t, tr.Route(), "ReportCollect", "CodeLanded", "ReportSweep", "ReportRender", "Report", "finish/FinishReady")
	if n := visits(tr, "Menu"); n != 0 {
		t.Errorf("a stalled run reached the finish menu %d times", n)
	}
}
