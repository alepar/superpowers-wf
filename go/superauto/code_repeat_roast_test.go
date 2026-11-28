package superauto

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/git"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

type repeatCodeResult func() CodeResult

func (r repeatCodeResult) MarshalJSON() ([]byte, error) { return json.Marshal(r()) }

type repeatRoastResult func() RoastResult

func (r repeatRoastResult) MarshalJSON() ([]byte, error) { return json.Marshal(r()) }

type repeatVerificationResult func() FixVerificationResult

func (r repeatVerificationResult) MarshalJSON() ([]byte, error) { return json.Marshal(r()) }

func TestRepeatRoastVerifiesLandedBlockingInBlockedBatch(t *testing.T) {
	t.Parallel()
	testRepeatRoastFixBatch(t, true, false, 0, true)
}

func TestRepeatRoastKeepsFailedBlockingVerificationAcrossCleanRoast(t *testing.T) {
	t.Parallel()
	testRepeatRoastFixBatch(t, false, false, 0, true)
}

func TestRepeatRoastKeepsLandedBlockingThroughRelaunch(t *testing.T) {
	t.Parallel()
	testRepeatRoastFixBatch(t, true, true, 0, true)
}

func TestRepeatRoastVerifiesLandedBlockingBeforeCollectionExit(t *testing.T) {
	t.Parallel()
	t.Run("retained gap", func(t *testing.T) { testRepeatRoastFixBatch(t, false, false, int(CollectGaps), true) })
	t.Run("hard stop", func(t *testing.T) { testRepeatRoastFixBatch(t, false, false, int(CollectBadInput), true) })
}

func TestRepeatRoastDoesNotSettleUnreviewedShouldFix(t *testing.T) {
	t.Parallel()
	testRepeatRoastFixBatch(t, false, false, 0, false)
}

func testRepeatRoastFixBatch(t *testing.T, blocked, relaunch bool, collectionExit int, shouldFixReviewed bool) {
	t.Helper()
	r := newTopRun(t)
	baseline := roastFinding("Blocking", "baseline.go:10")
	earlier := roastFinding("Blocking", "earlier.go:20")
	sibling := roastFinding("Should-fix", "modified.go:30")
	unknown := roastFinding("Should-fix", "unknown.go:40")
	idOf := func(f ReportFinding) string { return roastIn(f.Location, f.Claim, string(f.Severity)).ID }
	ledger := NewLedger().Render()
	codeLedgerWorld(t, r, &ledger)
	r.fixRound([]ReportFinding{baseline}, ScopeFilterResult{}, "")
	r.setRoast(topReport2, roastResult("Blocking", nil, earlier, sibling, unknown))
	wftest.Set(r.world, punchFileRead("/records/demo-roast-pr-2-punch-list.json"), shell.Result{})
	completeRoast := func(round int, out RoastResult, findings ...ReportFinding) wftest.Step {
		written := false
		return wftest.SubmitAt("fakeRoastRound", repeatRoastResult(func() RoastResult {
			if !written {
				l, err := Parse(ledger)
				if err != nil {
					t.Fatal(err)
				}
				ledger = roastLedgerMerge(l, SourceCodeRoast, round, findings, nil, "ffffffffffff").Render()
				written = true
			}
			return out
		}))
	}
	wftest.WrapRead(r.world, func(next func(wf.ObservationDesc) (json.RawMessage, bool)) func(wf.ObservationDesc) (json.RawMessage, bool) {
		return func(d wf.ObservationDesc) (json.RawMessage, bool) {
			argv, _ := json.Marshal(d.Args["argv"])
			l, err := Parse(ledger)
			if err != nil {
				t.Fatal(err)
			}
			beads := []bd.Issue{{ID: "S1", Title: "Integration sweep: demo"}, {ID: "G1", Title: "Gate: fix loop exited"}}
			var progress strings.Builder
			for _, e := range l.Entries {
				if seq := lastAttemptSeq(e, "code-roast"); seq > 0 {
					bead := fmt.Sprintf("FX%d", seq)
					issue := bd.Issue{ID: bead, Status: bd.Open, Parent: "E1", Title: "fix-code-" + bead,
						Description: entryLine(e.Ref(), seq)}
					if !blocked || !e.is(idOf(sibling)) {
						issue.Status = bd.Closed
						fmt.Fprintf(&progress, "Task 1 (%s): complete [code-state]\nMerge: %s — complete [code-merge]\n", bead, bead)
					}
					beads = append(beads, issue)
				}
			}
			switch {
			case d.Adapter == "bd" && d.Op == "list" && d.Args["label"] == "sp:E1":
				raw, _ := json.Marshal(beads)
				return raw, true
			case d.Adapter == "shell" && strings.Contains(string(argv), `"progress"`):
				raw, _ := json.Marshal(shell.Result{Stdout: progress.String()})
				return raw, true
			}
			return next(d)
		}
	})
	first := RoastResult{Verdict: NotConverged, Blocking: 1, Report: wf.Ref[RoastReport]{Path: topReport1}}
	steps := []wftest.Step{designDone(), codeDrained(), completeRoast(1, first, baseline),
		wftest.SubmitAt("StepBackAgent", stepBackLocal()), r.scopeStep()}
	steps = append(steps, codePlanned(idOf(baseline))...)
	second := RoastResult{Verdict: NotConverged, Blocking: 1, Report: wf.Ref[RoastReport]{Path: topReport2},
		RoundFindings: []RoundFinding{{ID: idOf(earlier), Severity: string(earlier.Severity), Provenance: ProvenanceEarlier},
			{ID: idOf(sibling), Severity: string(sibling.Severity), Provenance: ProvenanceIntroduced},
			{ID: idOf(unknown), Severity: string(unknown.Severity)}}}
	steps = append(steps, codeDrained(), completeRoast(2, second, earlier, sibling, unknown),
		wftest.SubmitAt("StepBackAgent", stepBackLocal()), r.scopeStep())
	steps = append(steps, codePlanned(idOf(earlier), idOf(sibling), idOf(unknown))...)
	steps = append(steps, wftest.SubmitAt("fakeCodeRun", repeatCodeResult(func() CodeResult {
		l, err := Parse(ledger)
		if err != nil {
			t.Fatal(err)
		}
		landing := func(f ReportFinding) TaskLanding {
			attempt := lastAttemptSeq(mustEntry(t, l, idOf(f)), "code-roast")
			head := strings.Repeat("b", 40)
			verdict := verdictClean
			if f.Location == unknown.Location && !shouldFixReviewed {
				verdict = verdictNeedsFix
			}
			return TaskLanding{ID: fmt.Sprintf("FX%d", attempt), Base: strings.Repeat("a", 40), Head: head,
				Review: TaskLandingReview{Entry: idOf(f), AttemptSeq: attempt, Head: head, Verdict: verdict}}
		}
		if blocked {
			outcome := CodeBlockedOutcome
			if relaunch {
				outcome = CodeBudgetOutcome
			}
			return CodeResult{Outcome: outcome, ReviewVerdict: "not-run", EpicID: "E1", Landings: []TaskLanding{landing(earlier), landing(unknown)}}
		}
		if collectionExit != 0 {
			wftest.Exit(r.world, collectionExit, "bash", r.skills+"/super-auto/scripts/report-status", "--collect")
		}
		out := drainedCodeResult()
		out.Landings = []TaskLanding{landing(earlier), landing(sibling), landing(unknown)}
		return out
	})))
	if relaunch {
		steps = append(steps, wftest.SubmitAt("fakeCodeRun", CodeResult{Outcome: CodeBlockedOutcome, ReviewVerdict: "not-run", EpicID: "E1"}))
	}
	steps = append(steps, wftest.SubmitAt("ReviewFixes", repeatVerificationResult(func() FixVerificationResult {
		l, err := Parse(ledger)
		if err != nil {
			t.Fatal(err)
		}
		entry := mustEntry(t, l, idOf(earlier))
		if entry.Verification == nil {
			t.Fatal("focused verification has no persisted obligation")
		}
		disposition, evidence := FixVerificationDisposition(FixVerified), "accepted earlier fix has the required behavior"
		if !blocked && collectionExit == 0 {
			disposition, evidence = FixUnverified, "earlier fix did not prove the required behavior"
		}
		return FixVerificationResult{Receipts: []FixVerificationReceipt{{FixVerificationKey: entry.Verification.Key,
			Disposition: disposition, Evidence: evidence}}}
	})))
	wantRoasts := 2
	if !blocked && collectionExit == 0 {
		wantRoasts = 3
		path := "/records/demo-roast-pr-3.md"
		r.verdictClean(path)
		steps = append(steps, completeRoast(3, RoastResult{Verdict: Converged,
			Report: wf.Ref[RoastReport]{Path: path}, RoundFindings: []RoundFinding{}}))
	}
	wantTerminal := "Done"
	if collectionExit == int(CollectBadInput) {
		wantTerminal = "StopHard"
	} else {
		steps = append(steps, reportSteps()...)
	}
	tr := r.run(t, Options{Autonomous: true}, steps...)
	if n := routeVisits(tr, "CodeVerifyBlockingFixes"); n != 1 {
		t.Errorf("focused verification visits = %d, want 1 for the landed Blocking", n)
	}
	if n := routeVisits(tr, "RoastCode"); n != wantRoasts {
		t.Errorf("ordinary roast visits = %d, want %d", n, wantRoasts)
	}
	if tr.Terminal() != wantTerminal {
		t.Fatalf("terminal %q, want %s", tr.Terminal(), wantTerminal)
	}
	l, err := Parse(ledger)
	if err != nil {
		t.Fatal(err)
	}
	if wantApplied := blocked || collectionExit != 0; (mustEntry(t, l, idOf(earlier)).Status == StatusApplied) != wantApplied {
		t.Errorf("earlier Blocking status = %s, want applied = %t", mustEntry(t, l, idOf(earlier)).Status, wantApplied)
	}
	if e := mustEntry(t, l, idOf(unknown)); (e.Status == StatusApplied) != shouldFixReviewed {
		t.Errorf("landed unknown Should-fix status = %s, want applied = %t from matching ordinary review", e.Status, shouldFixReviewed)
	}
	if e := mustEntry(t, l, idOf(sibling)); blocked && e.Status == StatusApplied {
		t.Errorf("blocked sibling settled without its fix landing")
	}
}

func TestCodeRoundTwoRequiresAcceptedFixAndCollection(t *testing.T) {
	t.Parallel()
	for _, scenario := range []string{"verification only", "collection gap"} {
		t.Run(scenario, func(t *testing.T) {
			r := newTopRun(t)
			f := roastFinding("Blocking", "baseline.go:10")
			ledger := NewLedger().Merge(SourceCodeRoast, 1, []Finding{roastIn(f.Location, f.Claim, string(f.Severity))}).Render()
			codeLedgerWorld(t, r, &ledger)
			r.fixRound([]ReportFinding{f}, ScopeFilterResult{}, "")
			r.verdictClean(topReport2)
			steps := []wftest.Step{designDone(), codeDrained(), roastRound(NotConverged, 1, topReport1),
				wftest.SubmitAt("StepBackAgent", stepBackLocal()), r.scopeStep()}
			steps = append(steps, codePlanned(roastIn(f.Location, f.Claim, string(f.Severity)).ID)...)
			steps = append(steps, wftest.SubmitAt("fakeCodeRun", repeatCodeResult(func() CodeResult {
				out := drainedCodeResult()
				out.Landings = nil
				if scenario == "collection gap" {
					out.Landings = []TaskLanding{{ID: "FIX", Base: strings.Repeat("a", 40), Head: strings.Repeat("b", 40)}}
					wftest.Exit(r.world, int(CollectGaps), "bash", r.skills+"/super-auto/scripts/report-status", "--collect")
				}
				return out
			})))
			tr := r.run(t, Options{Autonomous: true}, append(steps, reportSteps()...)...)
			if n := routeVisits(tr, "RoastCode"); n != 1 {
				t.Errorf("raw visits %d, want only the baseline roast", n)
			}
		})
	}
}

func TestCodeNextCycleUsesHeadTheFirstRoastReviewed(t *testing.T) {
	t.Parallel()
	r := newTopRun(t)
	firstHead, advancedHead := strings.Repeat("a", 40), strings.Repeat("b", 40)
	wftest.Set(r.world, git.Head(topWT), firstHead)
	f := roastFinding("Blocking", "baseline.go:10")
	id := roastIn(f.Location, f.Claim, string(f.Severity)).ID
	ledger := NewLedger().Merge(SourceCodeRoast, 1, []Finding{roastIn(f.Location, f.Claim, string(f.Severity))}).Render()
	codeLedgerWorld(t, r, &ledger)
	r.fixRound([]ReportFinding{f}, ScopeFilterResult{}, "")
	r.verdictClean(topReport2)
	steps := []wftest.Step{designDone(), codeDrained(), wftest.SubmitAt("fakeRoastRound", repeatRoastResult(func() RoastResult {
		wftest.Set(r.world, git.Head(topWT), advancedHead)
		return RoastResult{Verdict: NotConverged, Blocking: 1, ReviewedHead: firstHead, Report: wf.Ref[RoastReport]{Path: topReport1}}
	})), wftest.SubmitAt("StepBackAgent", stepBackLocal()), r.scopeStep()}
	steps = append(steps, codePlanned(id)...)
	fix := drainedCodeResult()
	fix.Landings = []TaskLanding{{ID: "FIX", Base: advancedHead, Head: strings.Repeat("c", 40)}}
	steps = append(steps, wftest.SubmitAt("fakeCodeRun", fix), roastRound(Converged, 0, topReport2))
	tr := r.run(t, Options{Autonomous: true}, steps...)
	inputs := roastInputsSpawned(t, tr)
	if len(inputs) != 2 || inputs[0].Head != firstHead || inputs[1].Cycle == nil || inputs[1].Cycle.Base != firstHead {
		t.Fatalf("ROAST request bases = %+v, want reviewed head %s", inputs, firstHead)
	}
}

func TestRepeatRoundWithoutRosterCannotUseGenericFixRoute(t *testing.T) {
	t.Parallel()
	r := newTopRun(t)
	baseline := roastFinding("Blocking", "baseline.go:10")
	f := roastIn(baseline.Location, baseline.Claim, string(baseline.Severity))
	ledger := NewLedger().Merge(SourceCodeRoast, 1, []Finding{f}).Render()
	codeLedgerWorld(t, r, &ledger)
	r.fixRound([]ReportFinding{baseline}, ScopeFilterResult{}, "")
	steps := []wftest.Step{designDone(), codeDrained(), roastRound(NotConverged, 1, topReport1),
		wftest.SubmitAt("StepBackAgent", stepBackLocal()), r.scopeStep()}
	steps = append(steps, codePlanned(f.ID)...)
	fix := drainedCodeResult()
	fix.Landings = []TaskLanding{{ID: "FIX", Base: strings.Repeat("a", 40), Head: strings.Repeat("b", 40)}}
	steps = append(steps, wftest.SubmitAt("fakeCodeRun", fix),
		wftest.SubmitAt("fakeRoastRound", repeatRoastResult(func() RoastResult {
			l, err := Parse(ledger)
			if err != nil {
				t.Fatal(err)
			}
			escaped := roastIn("earlier.go:20", "existing recoverable flaw", "Blocking")
			ledger = l.Merge(SourceFinalReview, 1, []Finding{escaped}).Render()
			return RoastResult{Verdict: Degraded}
		})))
	tr := r.run(t, Options{Autonomous: true}, append(steps, reportSteps()...)...)
	if n := routeVisits(tr, "ReenterCode"); n != 1 {
		t.Errorf("re-entry visits = %d, want the single R1 batch", n)
	}
}

func TestMixedRepeatRoundExcludesAlreadyAttemptedBlocking(t *testing.T) {
	t.Parallel()
	r := newTopRun(t)
	baseline := roastFinding("Blocking", "baseline.go:10")
	earlier := roastFinding("Blocking", "earlier.go:20")
	fresh := roastFinding("Blocking", "regression.go:30")
	id := func(f ReportFinding) string { return roastIn(f.Location, f.Claim, string(f.Severity)).ID }
	ledger := NewLedger().Merge(SourceCodeRoast, 1, []Finding{roastIn(baseline.Location, baseline.Claim, string(baseline.Severity))}).Render()
	codeLedgerWorld(t, r, &ledger)
	r.fixRound([]ReportFinding{baseline}, ScopeFilterResult{}, "")
	r.setRoast(topReport2, roastResult("Blocking", nil, earlier, fresh))
	wftest.Set(r.world, punchFileRead("/records/demo-roast-pr-2-punch-list.json"), shell.Result{})
	steps := []wftest.Step{designDone(), codeDrained(), roastRound(NotConverged, 1, topReport1),
		wftest.SubmitAt("StepBackAgent", stepBackLocal()), r.scopeStep()}
	steps = append(steps, codePlanned(id(baseline))...)
	fix := drainedCodeResult()
	fix.Landings = []TaskLanding{{ID: "FIX", Base: strings.Repeat("a", 40), Head: strings.Repeat("b", 40)}}
	written := false
	steps = append(steps, wftest.SubmitAt("fakeCodeRun", fix),
		wftest.SubmitAt("fakeRoastRound", repeatRoastResult(func() RoastResult {
			if !written {
				l, err := Parse(ledger)
				if err != nil {
					t.Fatal(err)
				}
				ledger = roastLedgerMerge(l, SourceCodeRoast, 2, []ReportFinding{earlier, fresh}, nil, "aaaaaaaaaaaa").
					Attempt("code-roast", []string{id(earlier)}).Render()
				written = true
			}
			return RoastResult{Verdict: NotConverged, Blocking: 2, Report: wf.Ref[RoastReport]{Path: topReport2},
				RoundFindings: []RoundFinding{{ID: id(earlier), Severity: string(earlier.Severity), Provenance: ProvenanceEarlier},
					{ID: id(fresh), Severity: string(fresh.Severity), Provenance: ProvenanceRegression}}}
		})), wftest.SubmitAt("StepBackAgent", stepBackLocal()), r.scopeStep())
	steps = append(steps, codePlanned(id(fresh))...)
	steps = append(steps, wftest.SubmitAt("fakeCodeRun", CodeResult{Outcome: CodeBlockedOutcome, ReviewVerdict: "not-run", EpicID: "E1"}))
	r.run(t, Options{Autonomous: true}, append(steps, reportSteps()...)...)
	l, err := Parse(ledger)
	if err != nil {
		t.Fatal(err)
	}
	if attempts := Attempts(mustEntry(t, l, id(earlier)), "code-roast"); attempts != 1 {
		t.Errorf("earlier Blocking got %d attempts, want the existing one", attempts)
	}
}
