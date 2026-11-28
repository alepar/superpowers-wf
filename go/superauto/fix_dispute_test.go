package superauto

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

func TestAutonomousFixerDisputeUsesExistingCrossCheck(t *testing.T) {
	t.Parallel()
	const fixerReason = "the caller enforces a hard cap"
	const judgeReason = "the guarded caller rejects the eleventh entry"
	f := DisputeInput("E1.3", "the cache is unbounded", "Should-fix")
	l := NewLedger().Merge(SourceTaskFix, 1, []Finding{f})
	asRecorded(l, &f)
	e, err := Escalate(mustEntry(t, l, f.ID), "disputed by fixer: "+fixerReason)
	if err != nil {
		t.Fatal(err)
	}
	ledger := l.Update(e).Render()
	r := newTopRun(t)
	r.params[DepthParam] = DepthQuick
	codeLedgerWorld(t, r, &ledger)
	r.verdictClean(topReport1)
	steps := []wftest.Step{
		designDone(), codeDrained(), roastRound(Converged, 0, topReport1),
		wftest.SubmitAt("CodeFixPropose", planOf(f.ID)),
		wftest.SubmitAt("CodeFixCrossCheck", map[string]any{
			"conflicts": []any{},
			"disputes":  []map[string]string{{"entry": f.ID, "verdict": "not-a-defect", "reason": judgeReason}},
		}),
	}
	tr := r.run(t, Options{Autonomous: true}, append(steps, reportSteps()...)...)
	if tr.Terminal() != "Done" || routeVisits(tr, "FindingDecision") != 0 || routeVisits(tr, "ReenterCode") != 0 {
		t.Fatalf("terminal %s; route %v", tr.Terminal(), tr.Route())
	}
	l, err = Parse(ledger)
	if err != nil {
		t.Fatal(err)
	}
	e = mustEntry(t, l, f.ID)
	if e.Status != StatusDeferred || !strings.Contains(e.Reason, "disputed: not a defect") ||
		!strings.Contains(e.Reason, fixerReason) || !strings.Contains(e.Reason, judgeReason) {
		t.Fatalf("dismissal lost its record: %+v", e)
	}
	if report := appliedReport(t, r.world); !strings.Contains(report, fixerReason) ||
		!strings.Contains(report, judgeReason) || !strings.Contains(report, notADefectCause) {
		t.Error("the report omitted the dispute's dismissal or either reason")
	}
}

func TestUpheldFixerDisputeGetsOneFixAttempt(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, reviewLabel, fixerSeverity, wantSeverity, judgeSeverity, repeatTask string
	}{
		{"Important", "Important: ", "Should-fix", "Should-fix", "", ""},
		{"Critical without fixer severity", "Critical: ", "", "Blocking", "", ""},
		{"Critical with fixer downgrade", "Critical: ", "Should-fix", "Blocking", "", ""},
		{"unlabelled legacy review", "", "Should-fix", "Blocking", "", ""},
		{"Important raised by judge", "Important: ", "", "Should-fix", "Blocking", ""},
		{"linked fix review raises Important to Critical", "Important: ", "", "Should-fix", "", "F1"},
		{"original task review raises Important to Critical", "Important: ", "", "Should-fix", "", "E1.3"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const reason = "the direct call bypasses the caller's cap"
			severity := tc.wantSeverity
			f := DisputeInput("E1.3", "the cache is unbounded", severity)
			reviewReason := tc.reviewLabel + f.Text
			_, _, _, l := disputeRun(t, false, []string{"E1.3"},
				wftest.SubmitAt("Implement", codeImplOut{Status: implDone, Head: headH1}),
				wftest.SubmitAt("Review", codeReviewVerdict{Verdict: verdictNeedsFix, Head: headH1, Reason: reviewReason}),
				wftest.SubmitAt("Fix", codeFixOut{Status: fixDisputed, Head: headH1,
					Disputes: []codeDispute{{Finding: f.Text, Reason: "the caller caps it", Severity: tc.fixerSeverity, ReviewReason: "Important: " + f.Text}},
				}))
			shown := l.canon(f.ID) // the ID the cross-check agent is shown
			if e := mustEntry(t, l, f.ID); e.Severity != severity {
				t.Errorf("task-fix severity %q, want %q from review %q", e.Severity, severity, reviewReason)
			}
			ledger := l.Render()
			r := newTopRun(t)
			r.params[DepthParam] = DepthQuick
			codeLedgerWorld(t, r, &ledger)
			r.verdictClean(topReport1)
			r.verdictClean(topReport2)
			isBlocking := severity == "Blocking" || tc.judgeSeverity == "Blocking" || tc.repeatTask != ""
			newReview := "Critical: " + f.Text
			if tc.repeatTask != "" {
				record := rInvalidFiles.get(r.world)
				rInvalidFiles.set(r.world, func(effect wf.ExternalEffect) {
					record(effect)
					if !strings.HasPrefix(effect.KeyID(), "run-buckets/reenter-") {
						return
					}
					current, err := Parse(ledger)
					if err != nil {
						t.Fatal(err)
					}
					var brief codeBriefOut
					if tc.repeatTask == "F1" {
						brief = codeBriefOut{Title: "fix-code-1: adjudicated",
							Description: entryLine(f.ID, lastAttemptSeq(mustEntry(t, current, f.ID), "code-roast"))}
					}
					finding := f.Text
					if tc.repeatTask == "E1.3" {
						// A fresh review of the original task quotes its new
						// severity label, but the code claim is still identical.
						finding = newReview
					}
					out := codeFixOut{Disputes: []codeDispute{{Finding: finding, Reason: "the argument has not changed"}}}
					reports := out.taskFixFindings(brief, codeReviewVerdict{Verdict: verdictNeedsFix, Head: headH1, Reason: newReview})
					current, _ = mergeTaskDisputes(current, 2, wf.MapResult[string, TaskResult]{Items: map[string]wf.Instance[TaskResult]{
						tc.repeatTask: {Result: TaskResult{Status: TaskBlockedStatus, Disputes: reports}},
					}})
					ledger = current.Render()
				})
			}
			wftest.WrapRead(r.world, func(next func(wf.ObservationDesc) (json.RawMessage, bool)) func(wf.ObservationDesc) (json.RawMessage, bool) {
				return func(d wf.ObservationDesc) (json.RawMessage, bool) {
					args, _ := json.Marshal(d.Args["argv"])
					if d.Adapter != "shell" || !strings.Contains(string(args), "/super-auto/scripts/report-status") ||
						!strings.Contains(string(args), `"--tip"`) {
						return next(d)
					}
					status := "status: clean"
					parked, open, _ := scanFindingsLedger(ledger)
					if len(parked)+len(open) > 0 {
						status = "status: not ready (an upheld finding did not land)"
					}
					out, _ := json.Marshal(shell.Result{Stdout: status + "\n"})
					return out, true
				}
			})
			// The attempted bead's sequence follows the recorded verdict. This is proof of an attempted but unlanded fix.
			wftest.Set(r.world, bd.ListByLabel("sp:E1"), []bd.Issue{
				{ID: "S1", Title: "Integration sweep: demo"},
				{ID: "G1", Title: "Gate: fix loop exited"},
				{ID: "F1", Title: "fix-code-1: adjudicated", Parent: "E1", Status: bd.Closed,
					Description: fmt.Sprintf("entry: %s seq: %d\nnot landed: remediation did not work", f.ID, l.Seq+2)},
			})
			wftest.Set(r.world, shell.Observe(shell.Run("bash", "-c", receiptReadScript, "progress", "/records/sdd/E1-plan/progress.md")), shell.Result{Stdout: "Task 1 (F1): BLOCKED [code-state]\n"})
			steps := []wftest.Step{
				designDone(), codeDrained(), roastRound(Converged, 0, topReport1),
				wftest.SubmitAt("CodeFixPropose", planOf(f.ID)),
			}
			if severity == "Blocking" {
				steps = append(steps, wftest.ValidateAt("CodeFixCrossCheck", crossCheckOut{Disputes: []fixDisputeVerdict{{Entry: shown, Verdict: disputeUpheld, Reason: reason, Severity: "Should-fix"}}}))
			}
			steps = append(steps,
				wftest.SubmitAt("CodeFixCrossCheck", crossCheckOut{Disputes: []fixDisputeVerdict{{Entry: shown, Verdict: disputeUpheld, Reason: reason, Severity: tc.judgeSeverity}}}),
				codeDrained(), roastRound(Converged, 0, topReport2),
			)
			tr := r.run(t, Options{Autonomous: true}, append(steps, reportSteps()...)...)
			if tr.Terminal() != "Done" || routeVisits(tr, "FindingDecision") != 0 || routeVisits(tr, "ReenterCode") != 1 || routeVisits(tr, "CodeFixCrossCheck") != 1 {
				t.Fatalf("terminal %q, route %v", tr.Terminal(), tr.Route())
			}
			if severity == "Blocking" && (len(tr.Validations()) != 1 || !strings.Contains(fmt.Sprint(tr.Validations()[0]), "cannot lower the review severity")) {
				t.Fatalf("judge downgrade was not refused: %+v", tr.Validations())
			}
			var workItems string
			for _, effect := range appliedKeys(r.world, "code-fix-dispute-items/") {
				text, _ := base64.StdEncoding.DecodeString(fmt.Sprint(effect.Args["stdin"]))
				workItems = string(text)
			}
			if !strings.Contains(workItems, "Original task review:\n    "+reviewReason) {
				t.Fatalf("the judge did not receive the original review: %q", workItems)
			}
			l, err := Parse(ledger)
			if err != nil {
				t.Fatal(err)
			}
			e := mustEntry(t, l, f.ID)
			if !e.Parked || isLimitation(e) == isBlocking || Attempts(e, "code-roast") != 1 || !strings.Contains(e.Reason, reason) {
				t.Errorf("unexpected result for unlanded %s: %+v", severity, e)
			}
			if tc.repeatTask != "" && (len(l.Entries) != 1 || e.Severity != "Blocking" || e.ReviewReason != newReview) {
				t.Errorf("the original entry lost the higher reviewer evidence: %+v", l.Entries)
			}
			found := false
			for _, is := range createdIssues(r.world) {
				if strings.HasPrefix(is.Title, "fix-code-") && strings.Contains(is.Description, reason) {
					found = true
				}
			}
			if !found {
				t.Error("the fix bead lacks the judge's reason")
			}
			for _, record := range records(tr, wf.JournalAccepted) {
				if record.State != "ReportInputs" || record.Instance != "" {
					continue
				}
				var got struct {
					Output struct{ Readiness FinalReview }
				}
				if err := json.Unmarshal(record.Data, &got); err != nil {
					t.Fatal(err)
				}
				if got.Output.Readiness.Ready == isBlocking {
					t.Errorf("readiness for %s: %+v", severity, got.Output.Readiness)
				}
			}
			want := wf.Success
			if isBlocking {
				want = wf.Partial
			}
			if got := runEndedOutcome(t, tr); got != want {
				t.Errorf("outcome %s, want %s", got, want)
			}
		})
	}
}

func TestAttendedFixerDisputeKeepsThePersonDecision(t *testing.T) {
	t.Parallel()
	f := DisputeInput("E1.3", "the cache is unbounded", "Should-fix")
	l := NewLedger().Merge(SourceTaskFix, 1, []Finding{f})
	asRecorded(l, &f)
	e, err := Escalate(mustEntry(t, l, f.ID), "disputed by fixer: the caller caps it")
	if err != nil {
		t.Fatal(err)
	}
	ledger := l.Update(e).Render()
	r := newTopRun(t)
	codeLedgerWorld(t, r, &ledger)
	r.verdictClean(topReport1)
	steps := []wftest.Step{designDone(), codeDrained(), roastRound(Converged, 0, topReport1),
		wftest.AnswerAt("FindingDecision", string(findingKeepAndFile))}
	tr := r.run(t, Options{}, append(steps, reportSteps()...)...)
	if tr.Terminal() != "Done" || routeVisits(tr, "FindingDecision") != 1 || routeVisits(tr, "CodeFixCrossCheck") != 0 {
		t.Fatalf("terminal %q, route %v", tr.Terminal(), tr.Route())
	}
}

func TestR7TerraUnfinishedFindingEndsAutonomousRunSuccessfully(t *testing.T) {
	t.Parallel()
	const task = "r1x-2fc.3"
	const finding = "TERM=dumb unconditionally substitutes xterm capabilities without checking terminal support"
	const reason = "The finding is valid and remains unresolved: TERM=dumb alone cannot identify the underlying terminal's capabilities, and a reliable portable capability probe was not implemented in this fix pass. This requires follow-up before release."
	// Exercise the real task Fix, merge and RoundEnd, then feed exactly its
	// findings ledger into the top-level roast, readiness and Finish path.
	_, _, _, l := disputeRun(t, false, []string{task}, append(needsFix(headH1),
		wftest.SubmitAt("Fix", codeFixOut{Status: fixDone, Head: headH2, Unfinished: []codeDispute{{Finding: finding, Reason: reason}}}))...)
	id := DisputeID(task, finding)
	ledger := l.Render()
	r := newTopRun(t)
	r.params[DepthParam] = DepthQuick
	codeLedgerWorld(t, r, &ledger)
	r.verdictClean(topReport1)
	r.verdictClean(topReport2)
	steps := []wftest.Step{designDone(), codeDrained(), roastRound(Converged, 0, topReport1)}
	steps = append(steps, codePlanned(id)...)
	steps = append(steps, codeDrained(), roastRound(Converged, 0, topReport2))
	tr := r.run(t, Options{Autonomous: true}, append(steps, reportSteps()...)...)
	if tr.Terminal() != "Done" || routeVisits(tr, "FindingDecision") != 0 || runEndedOutcome(t, tr) != wf.Success {
		t.Fatalf("terminal %q, route %v", tr.Terminal(), tr.Route())
	}
	l, err := Parse(ledger)
	if err != nil {
		t.Fatal(err)
	}
	if e := mustEntry(t, l, id); !isLimitation(e) || !strings.Contains(e.Reason, reason) {
		t.Fatalf("expected the valid unfinished finding as a limitation: %+v", e)
	}
}

func TestUnansweredAutonomousDisputeRemainsVisible(t *testing.T) {
	t.Parallel()
	f := DisputeInput("E1.3", "the cache is unbounded", "Should-fix")
	l := NewLedger().Merge(SourceTaskFix, 1, []Finding{f})
	asRecorded(l, &f)
	e, err := Escalate(mustEntry(t, l, f.ID), "disputed by fixer: the caller caps it")
	if err != nil {
		t.Fatal(err)
	}
	ledger := l.Update(e).Render()
	r := newTopRun(t)
	codeLedgerWorld(t, r, &ledger)
	r.verdictClean(topReport1)
	wftest.Set(r.world, shell.Observe(shell.Run("bash", r.skills+"/super-auto/scripts/report-status", rec(RunMDPath), "--tip", "tip1").In(topWT)),
		shell.Result{Stdout: "status: not ready (fixer dispute awaits review)\n"})
	steps := []wftest.Step{
		designDone(), codeDrained(), roastRound(Converged, 0, topReport1),
		wftest.SubmitAt("CodeFixPropose", planOf(f.ID)),
	}
	steps = append(steps, exhaust(2, wftest.SubmitAt("CodeFixCrossCheck", crossCheckOut{}))...)
	tr := r.run(t, Options{Autonomous: true}, append(steps, reportSteps()...)...)
	if tr.Terminal() != "Done" || routeVisits(tr, "FindingDecision") != 0 || routeVisits(tr, "ReenterCode") != 0 || runEndedOutcome(t, tr) != wf.Partial {
		t.Fatalf("terminal %q, route %v", tr.Terminal(), tr.Route())
	}
	l, err = Parse(ledger)
	if err != nil {
		t.Fatal(err)
	}
	if e := mustEntry(t, l, f.ID); !e.Parked || isLimitation(e) || e.Status != StatusEscalated {
		t.Fatalf("unanswered dispute must stay visible: %+v", e)
	}
}

func TestDisputeAttemptResumesAndRepeatCannotSettleAsLanded(t *testing.T) {
	t.Parallel()
	f := DisputeInput("T1", "the cache is unbounded", "Should-fix")
	l := NewLedger().Merge(SourceTaskFix, 1, []Finding{f})
	e, err := Escalate(mustEntry(t, l, f.ID), "disputed by fixer: the caller caps it")
	if err != nil {
		t.Fatal(err)
	}
	l = l.Update(e).decideFixerDisputes([]fixDisputeVerdict{{Entry: f.ID, Verdict: disputeUpheld, Reason: "direct call bypasses it"}})
	l, ready, _ := finishDisputeAttempts(l, "code-roast", 1, true, nil, "E1", nil)
	seq := lastAttemptSeq(mustEntry(t, l, f.ID), "code-roast")
	resumed, retried, _ := finishDisputeAttempts(l, "code-roast", 1, true, nil, "E1", nil)
	if len(ready) != 1 || len(retried) != 1 || resumed.Render() != l.Render() {
		t.Fatalf("unfiled attempt must resume at its original sequence %d", seq)
	}
	fix := bd.Issue{ID: "F1", Title: "fix-code-1: adjudicated", Parent: "E1", Status: bd.Closed, Description: entryLine(f.ID, seq)}
	// The follow-up task merged other changes but repeated the claim about the
	// same adjudicated code. Its task ID must not create a new dispute.
	out := codeFixOut{Disputes: []codeDispute{{Finding: f.Text, Reason: "still cannot fix the direct caller"}}}
	l, _ = mergeTaskDisputes(l, 2, wf.MapResult[string, TaskResult]{Items: map[string]wf.Instance[TaskResult]{
		fix.ID: {Result: TaskResult{Status: TaskMergedStatus, Disputes: out.taskFixFindings(codeBriefOut{Title: fix.Title, Description: fix.Description}, codeReviewVerdict{})}},
	}})
	e = mustEntry(t, l, f.ID)
	if len(l.Entries) != 1 || len(pendingFixerDisputes(l)) != 0 {
		t.Fatalf("the follow-up created a new dispute: %+v", l.Entries)
	}
	if _, landed := latestFixLanded(e, []bd.Issue{fix}, map[string]bool{fix.ID: true}); landed {
		t.Error("a task merge settled a finding that its fix still disputes")
	}
	esc, err := Escalate(e, SpentCause(1))
	if err != nil {
		t.Fatal(err)
	}
	kept, err := KeepEntry(esc, true)
	if err != nil {
		t.Fatal(err)
	}
	e = mustEntry(t, l.Update(kept), f.ID)
	followup := bd.Issue{ID: "F2", Parent: "E1", Status: bd.Closed, Description: entryLine(f.ID, keptSeq(e))}
	if _, landed := latestFixLanded(e, []bd.Issue{fix, followup}, map[string]bool{fix.ID: true, followup.ID: true}); !landed {
		t.Error("failure of the adjudicated attempt masked a later merged follow-up")
	}
}

func TestLegacyDisputeSeverityCannotKeepAnUnlandedLimitation(t *testing.T) {
	t.Parallel()
	f := DisputeInput("T1", "unbounded cache", "Should-fix")
	l := NewLedger().Merge(SourceTaskFix, 1, []Finding{f})
	asRecorded(l, &f)
	e, err := Escalate(mustEntry(t, l, f.ID), fixerDisputeCause+": the caller caps it")
	if err != nil {
		t.Fatal(err)
	}
	l = l.Update(e).decideFixerDisputes([]fixDisputeVerdict{{Entry: f.ID, Verdict: disputeUpheld, Reason: "the direct call bypasses the cap"}})
	e, err = Escalate(mustEntry(t, l, f.ID), LimitationCause(1, SpentCause(1)))
	if err != nil {
		t.Fatal(err)
	}
	e, err = KeepEntry(e, true)
	if err != nil {
		t.Fatal(err)
	}
	// A pre-upgrade writer stored this unresolved dispute as Should-fix.
	e.Severity, e.Limited = "Should-fix", []string{"F1"}
	l = l.Update(e).disputeSeverityFloor()
	e = mustEntry(t, l, f.ID)
	if e.Severity != "Blocking" || e.Reason != SpentCause(1) || isLimitation(e) || len(e.Limited) != 0 || !e.Parked {
		t.Fatalf("legacy dispute must remain a visible Blocking entry: %+v", e)
	}
}

func TestConflictingReviewLabelsKeepTheCriticalSeverity(t *testing.T) {
	t.Parallel()
	const claim = "cache.go:7: the direct caller bypasses the cap"
	review := "Important: " + claim + "\nCritical: " + claim
	if got := reviewedDisputeSeverity(review, "Important: "+claim); got != "Blocking" {
		t.Fatalf("severity %q, want Blocking when the reviewer also called the same finding Critical", got)
	}
}
