package superauto

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

// r3-terra (vision ruling, 2026-11-20): on the local fix path the ledger exit
// settles landed fixes only once the loop ends, so ConvergedTest read every
// final-review Blocking ever raised as open (R5's roast converged and the
// gate held it open), and every fix round re-filed each one (f5ed59e86434:
// five attempts, applied only at the end). A landed fix is settled where the
// loop reads the ledger: it neither holds the loop open nor is filed again.
//
// Two final-review Blocking entries: A's fix lands in fix round 1 (its bead
// closes); B's first fix does not, its second does. Round 2's roast converges
// and is held open by B alone. Fix round 2 files B only. The run settles both
// findings and finishes because round 2 granted no further roast.
func TestLandedFinalReviewFixesAreSettledInTheLoop(t *testing.T) {
	t.Parallel()
	var fs []Finding
	for _, fx := range []string{"bl-sonnet-seq5600.json", "bl-sonnet-seq6814.json"} {
		for _, f := range keptFindings(finalReviewSubmission(t, fx).Findings) {
			fs = append(fs, ReviewInput(f))
		}
	}
	base := NewLedger().Merge(SourceFinalReview, 1, fs)
	open := openFinalReviewEntries(base)
	if len(open) != 2 {
		t.Fatalf("fixture: %d open final-review entries, want 2", len(open))
	}
	a, b := open[0], open[1]
	ledger := base.Render()
	r := newTopRun(t)
	codeLedgerWorld(t, r, &ledger)
	var epicFixBeads func(Ledger) []bd.Issue
	// The roast child's exit merges each code-roast round into the ledger
	// (roastLedgerMerge: a RoundMark of the code owner, with the round's
	// unjudged ids) before ConvergedTest reads the round's report. The fake
	// roast child does not, so the read of round N's report applies that merge,
	// once per round.
	merged := map[string]bool{}
	wftest.WrapRead(r.world, func(next func(wf.ObservationDesc) (json.RawMessage, bool)) func(wf.ObservationDesc) (json.RawMessage, bool) {
		return func(d wf.ObservationDesc) (json.RawMessage, bool) {
			if d.Adapter == "bd" && d.Op == "list" && d.Args["label"] == "sp:E1" {
				if l, err := Parse(ledger); err == nil {
					out, _ := json.Marshal(epicFixBeads(l))
					return out, true
				}
			}
			argv, _ := json.Marshal(d.Args["argv"])
			if m := reRoundReport.FindStringSubmatch(string(argv)); d.Adapter == "shell" && m != nil && !merged[m[1]] {
				merged[m[1]] = true
				if l, err := Parse(ledger); err == nil {
					n, _ := strconv.Atoi(m[1])
					ledger = roastLedgerMerge(l, SourceCodeRoast, n, nil, nil, "ffffffffffff").Render()
				}
			}
			return next(d)
		}
	})
	// The progress ledger records the landed fix beads as merged.
	wftest.Set(r.world, shell.Observe(shell.Run("bash", "-c", receiptReadScript, "progress", "/records/sdd/E1-plan/progress.md")),
		shell.Result{Stdout: "Merge: FA1 — complete [code-merge]\nMerge: FB2 — complete [code-merge]\n"})
	line := func(id string, seq int) string { return fmt.Sprintf("\nentry: %s seq: %d", id, seq) }
	r.fixRound(nil, ScopeFilterResult{}, "")
	// The epic's fix beads as Code leaves them, by the attempts the ledger
	// holds: A's first fix lands (its bead closes); B's first does not, its
	// second does.
	epicFixBeads = func(l Ledger) []bd.Issue {
		out := []bd.Issue{{ID: "S1", Title: "Integration sweep: demo"}, {ID: "G1", Title: "Gate: fix loop exited"}}
		seqs := func(id string) []int {
			var ss []int
			for _, ev := range mustEntry(t, l, id).History {
				if ev.Event == EventAttempt {
					ss = append(ss, ev.Seq)
				}
			}
			return ss
		}
		if sa := seqs(a.ID); len(sa) > 0 {
			out = append(out, bd.Issue{ID: "FA1", Title: "fix-code-1: A", Status: bd.Closed, Parent: "E1", Description: "A" + line(a.Ref(), sa[0])})
		}
		for i, sb := range seqs(b.ID) {
			st := bd.Open
			if i > 0 {
				st = bd.Closed
			}
			out = append(out, bd.Issue{ID: fmt.Sprintf("FB%d", i+1), Title: fmt.Sprintf("fix-code-%d: B", i+1), Status: st, Parent: "E1", Description: "B" + line(b.Ref(), sb)})
		}
		return out
	}
	wftest.Set(r.world, shell.Observe(shell.Run("cat", "/records/demo-roast-pr-2-punch-list.txt")), shell.Result{})
	r.verdictClean(topReport1)
	r.verdictClean(topReport2)
	filed := map[string]int{}
	r.onApply = func(e wf.ExternalEffect) {
		if e.Adapter == "bd" && e.Op == "create" {
			raw, _ := json.Marshal(e.Args["issue"])
			for _, x := range []LedgerEntry{a, b} {
				if strings.Contains(string(raw), x.Anchor) {
					filed[x.ID]++
				}
			}
		}
	}
	fixRound := func(landing TaskLanding, ids ...string) []wftest.Step {
		fix := drainedCodeResult()
		fix.Landings = []TaskLanding{landing}
		return []wftest.Step{
			wftest.SubmitAt("StepBackAgent", stepBackLocal()),
			r.scopeStep(),
			wftest.SubmitAt("CodeFixPropose", planOf(ids...)),
			wftest.SubmitAt("CodeFixCrossCheck", crossCheckOut{Conflicts: []planConflict{}}),
			wftest.SubmitAt("fakeCodeRun", fix),
		}
	}
	steps := []wftest.Step{designDone(), codeDrained(), roastRound(Converged, 0, topReport1)}
	firstTip := strings.Repeat("b", 40)
	steps = append(steps, fixRound(TaskLanding{ID: "FA1", Base: strings.Repeat("a", 40), Head: firstTip}, a.ID, b.ID)...)
	steps = append(steps, roastRound(Converged, 0, topReport2))
	steps = append(steps, fixRound(TaskLanding{ID: "FB2", Base: firstTip, Head: strings.Repeat("c", 40)}, b.ID)...)
	tr := r.run(t, Options{Autonomous: true}, append(steps, reportSteps()...)...)
	if tr.Terminal() != "Done" {
		t.Fatalf("terminal %q, want Done; route %v", tr.Terminal(), tr.Route())
	}
	if n := routeVisits(tr, "RoastCode"); n != 2 {
		t.Errorf("ordinary roast visits = %d, want 2 without a further grant", n)
	}
	if filed[a.ID] != 1 || filed[b.ID] != 2 {
		t.Errorf("fix beads filed A %d, B %d; want 1 and 2 (a landed fix is never filed again)", filed[a.ID], filed[b.ID])
	}
	l, err := Parse(ledger)
	if err != nil {
		t.Fatal(err)
	}
	if n := Attempts(mustEntry(t, l, a.ID), "code-roast"); n != 1 {
		t.Errorf("A attempted %d times, want 1", n)
	}
	for id, bead := range map[string]string{a.ID: "FA1", b.ID: "FB2"} {
		e := mustEntry(t, l, id)
		if e.Status != StatusApplied || e.Bead != bead {
			t.Errorf("entry %s: got %s by %q, want applied by %q", id, e.Status, e.Bead, bead)
		}
	}
}

// reRoundReport is a read of round N's roast report result.
var reRoundReport = regexp.MustCompile(`demo-roast-pr-([0-9]+)\.report\.json`)

// Review round 2: the loop settles by the exit's own latest-fix evidence. An
// older closed, merged bead never settles an entry whose latest fix is still
// open: the latest attempt governs, as in codeFixSettlement.
func TestMidLoopSettlementReadsTheLatestFix(t *testing.T) {
	t.Parallel()
	f := roastIn("calc.go:7", "Div by zero panics", "Blocking")
	l := NewLedger().Merge(SourceCodeRoast, 1, []Finding{f})
	l = l.Attempt("code-roast", []string{f.ID})
	first := lastAttemptSeq(mustEntry(t, l, f.ID), "code-roast")
	l = roastLedgerMerge(l, SourceCodeRoast, 2, nil, nil)
	l = l.Attempt("code-roast", []string{f.ID})
	second := lastAttemptSeq(mustEntry(t, l, f.ID), "code-roast")
	l = roastLedgerMerge(l, SourceCodeRoast, 3, nil, nil)
	beads := []bd.Issue{
		{ID: "C1", Title: "fix-code-1: C", Status: bd.Closed, Parent: "E1", Description: fmt.Sprintf("C\nentry: %s seq: %d", f.ID, first)},
		{ID: "C2", Title: "fix-code-2: C", Status: bd.Open, Parent: "E1", Description: fmt.Sprintf("C\nentry: %s seq: %d", f.ID, second)},
	}
	merged := map[string]bool{"C1": true}
	if e := mustEntry(t, settledCode(l, beads, merged, "h"), f.ID); e.Status != StatusOpen {
		t.Errorf("an older closed bead settled the entry %+v; its latest fix is open", e)
	}
	beads[1].Status, merged["C2"] = bd.Closed, true
	if e := mustEntry(t, settledCode(l, beads, merged, "h"), f.ID); e.Status != StatusApplied {
		t.Errorf("entry %+v, want applied once its latest fix landed", e)
	}
	// A closed bead with no merge record is not landed.
	delete(merged, "C2")
	if e := mustEntry(t, settledCode(l, beads, merged, "h"), f.ID); e.Status != StatusOpen {
		t.Errorf("a closed, unmerged latest fix settled the entry %+v", e)
	}
}

// Settle review round 3: the code loop's exit settles by the same predicate
// as the loop (latestFixLanded). An adopted ledger carries two fix attempts:
// the first fix's bead C1 closed and merged, the latest fix's bead C2 still
// open. The exit's LedgerCheck must not write the entry applied by C1: it
// stays open, routes back while the quick schedule allows, and is parked.
func TestCodeExitSettlesByTheLatestFix(t *testing.T) {
	t.Parallel()
	f := roastIn("calc.go:7", "Div by zero panics", "Blocking")
	l := NewLedger().Merge(SourceCodeRoast, 1, []Finding{f}).Attempt("code-roast", []string{f.ID})
	first := lastAttemptSeq(mustEntry(t, l, f.ID), "code-roast")
	l = roastLedgerMerge(l, SourceCodeRoast, 2, nil, nil).Attempt("code-roast", []string{f.ID})
	second := lastAttemptSeq(mustEntry(t, l, f.ID), "code-roast")
	ledger := roastLedgerMerge(l, SourceCodeRoast, 3, nil, nil).Render()
	r := newTopRun(t)
	r.params[DepthParam] = DepthQuick
	codeLedgerWorld(t, r, &ledger)
	wftest.Set(r.world, bd.ListByLabel("sp:E1"), []bd.Issue{
		{ID: "S1", Title: "Integration sweep: demo"}, {ID: "G1", Title: "Gate: fix loop exited"},
		{ID: "C1", Title: "fix-code-1: C", Status: bd.Closed, Parent: "E1", Description: fmt.Sprintf("C\nentry: %s seq: %d", f.ID, first)},
		{ID: "C2", Title: "fix-code-2: C", Status: bd.Open, Parent: "E1", Description: fmt.Sprintf("C\nentry: %s seq: %d", f.ID, second)}})
	wftest.Set(r.world, shell.Observe(shell.Run("bash", "-c", receiptReadScript, "progress", "/records/sdd/E1-plan/progress.md")),
		shell.Result{Stdout: "Merge: C1 — complete [code-merge]\n"})
	r.verdictClean(topReport1)
	unlanded := drainedCodeResult()
	unlanded.Landings = nil
	steps := []wftest.Step{designDone(), codeDrained(), roastRound(Converged, 0, topReport1),
		wftest.SubmitAt("fakeCodeRun", unlanded)}
	tr := r.run(t, Options{Autonomous: true}, append(steps, reportSteps()...)...)
	if tr.Terminal() != "Done" {
		t.Fatalf("terminal %q; route %v", tr.Terminal(), tr.Route())
	}
	if n := routeVisits(tr, "RoastCode"); n != 1 {
		t.Errorf("ordinary roast visits = %d, want 1 without an accepted R1 fix", n)
	}
	l, err := Parse(ledger)
	if err != nil {
		t.Fatal(err)
	}
	if e := mustEntry(t, l, f.ID); e.Status == StatusApplied {
		t.Errorf("the exit wrote the entry applied by bead %s; its latest fix C2 is open", e.Bead)
	}
}
