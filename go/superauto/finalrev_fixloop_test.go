package superauto

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

// finalReviewLedger merges a recorded FinalRev output into a fresh ledger the
// way FinalRevLedger does.
// finalReviewSubmission loads a recorded final review fixture.
func finalReviewSubmission(t *testing.T, fixture string) FinalReviewSubmission {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "finalrev", fixture))
	if err != nil {
		t.Fatal(err)
	}
	var sub FinalReviewSubmission
	if err := json.Unmarshal(raw, &sub); err != nil {
		t.Fatal(err)
	}
	return sub
}

func finalReviewLedger(t *testing.T, fixture string) Ledger {
	t.Helper()
	sub := finalReviewSubmission(t, fixture)
	var fs []Finding
	for _, f := range keptFindings(sub.Findings) {
		fs = append(fs, ReviewInput(f))
	}
	return NewLedger().Merge(SourceFinalReview, 1, fs)
}

// bl-sonnet's two final reviews (seq 5600: a Blocking on the crawl math left
// on superseded constants; seq 6814: a Blocking for two failing player
// tests) each leave one open Blocking final-review entry in the ledger; the
// ledger's Counts tally only the severities that make no entry, so a Counts of
// Nits alone is no sign the Blocking was dropped. Each open entry is a punch
// item for the code fix loop with its ledger entry, unless the round's items
// already cover that entry or the punch list deferred its key.
func TestOpenFinalReviewFindingsAreFixLoopItems(t *testing.T) {
	t.Parallel()
	for fixture, path := range map[string]string{
		"bl-sonnet-seq5600.json": "internal/scene/crawlmath.go",
		"bl-sonnet-seq6814.json": "internal/player/player_test.go",
	} {
		l := finalReviewLedger(t, fixture)
		open := openFinalReviewEntries(l)
		if len(open) != 1 || open[0].Severity != SeverityBlocking || open[0].Anchor != path {
			t.Fatalf("%s: open final-review entries %+v, want one Blocking on %s", fixture, open, path)
		}
		if l.Counts[SeverityBlocking] != 0 {
			t.Errorf("%s: Counts %v holds the Blocking, which is an entry", fixture, l.Counts)
		}
		items := finalReviewPunchItems(l, nil, nil)
		if len(items) != 1 || items[0].Entry != open[0].ID || items[0].Location != path || !strings.Contains(items[0].Title, path) {
			t.Fatalf("%s: punch items %+v", fixture, items)
		}
		if got := finalReviewPunchItems(l, items, nil); len(got) != 0 {
			t.Errorf("%s: an item the round already covers was added again: %+v", fixture, got)
		}
		if got := finalReviewPunchItems(l, nil, []string{items[0].Key}); len(got) != 0 {
			t.Errorf("%s: a deferred key was filed: %+v", fixture, got)
		}
	}
}

// A code roast that confirms nothing does not converge while the ledger holds
// an open Blocking final-review finding (bl-sonnet): the fix loop runs and
// files a bead for it although the roast never re-found it. Once the ledger
// shows it fixed, the next clean roast converges and the run finishes.
func TestConvergedRoastStillFilesOpenFinalReviewFindings(t *testing.T) {
	t.Parallel()
	r := newTopRun(t)
	r.fixRound(nil, ScopeFilterResult{}, "", bd.Issue{ID: "F1", Title: "fix-code-1: crawl"})
	r.verdictClean(topReport1)
	r.verdictClean(topReport2)
	l := finalReviewLedger(t, "bl-sonnet-seq5600.json")
	entry := openFinalReviewEntries(l)[0]
	fixed := false
	r.onApply = func(e wf.ExternalEffect) {
		if e.Adapter == "bd" && e.Op == "create" {
			b, _ := json.Marshal(e.Args["issue"])
			if strings.Contains(string(b), "crawlmath.go") {
				fixed = true
			}
		}
	}
	wftest.WrapRead(r.world, func(next func(wf.ObservationDesc) (json.RawMessage, bool)) func(wf.ObservationDesc) (json.RawMessage, bool) {
		return func(d wf.ObservationDesc) (json.RawMessage, bool) {
			if b, _ := json.Marshal(d.Args); strings.Contains(string(b), `"findings"`) {
				cur := l
				if fixed { // the fix round applied it
					cur = l.Update(LedgerEntry{ID: entry.ID, Severity: entry.Severity, Anchor: entry.Anchor, Text: entry.Text, Keys: entry.Keys, Source: entry.Source, Owner: entry.Owner, Status: StatusApplied, History: entry.History})
				}
				doc, _ := json.Marshal(cur)
				out, _ := json.Marshal(shell.Result{Stdout: string(doc)})
				return out, true
			}
			return next(d)
		}
	})
	steps := append([]wftest.Step{
		designDone(), codeDrained(),
		roastRound(Converged, 0, topReport1),
		wftest.SubmitAt("StepBackAgent", stepBackLocal()),
		r.scopeStep(),
		// The round's item names the final review's entry: it is planned.
		wftest.SubmitAt("CodeFixPropose", planOf(entry.ID)),
		wftest.SubmitAt("CodeFixCrossCheck", crossCheckOut{Conflicts: []planConflict{}}),
		wftest.SubmitAt("fakeCodeRun", drainedCodeResult()),
		roastRound(Converged, 0, topReport2),
	}, reportSteps()...)
	tr := r.run(t, Options{Autonomous: true}, steps...)
	if tr.Terminal() != "Done" {
		t.Fatalf("terminal %q, want Done; route %v", tr.Terminal(), tr.Route())
	}
	assertRouteOrderIn(t, tr.Route(), "", "RoastCode", "ConvergedTest", "StepKeys", "ScopeAgent", "FileFixBeads", "ReenterCode",
		"RoastCode", "ConvergedTest", "FinalSHAGate", "Done")
	if !fixed {
		t.Error("no fix bead was filed for the final review's Blocking on crawlmath.go")
	}
	if n := slices.Index(tr.Route(), "FileFixBeads"); n < 0 {
		t.Errorf("the fix loop never filed: %v", tr.Route())
	}
}

// The report's Gates name the final review's verdict and its failing checks,
// from the Code run that ran last: a not-ready review is never silent.
func TestFinalReviewGateRow(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile(filepath.Join("testdata", "finalrev", "bl-sonnet-seq6814.json"))
	if err != nil {
		t.Fatal(err)
	}
	var sub FinalReviewSubmission
	if err := json.Unmarshal(raw, &sub); err != nil {
		t.Fatal(err)
	}
	rev := sub.Review()
	notReady := CodeResult{ReviewVerdict: "not ready (Blocking finding unresolved: player tests fail)", ReviewResult: &rev}
	gates := withFinalReviewGate(nil, CodeResult{}, notReady, CodeResult{ReviewVerdict: "ready"})
	if len(gates) != 1 || gates[0].Name != "final review" || !strings.HasPrefix(gates[0].Result, "not ready (Blocking") || !strings.Contains(gates[0].Result, "failing checks: go test ./... at HEAD") {
		t.Errorf("gates %+v", gates)
	}
	if got := withFinalReviewGate(nil, CodeResult{}); len(got) != 0 {
		t.Errorf("a row with no verdict: %+v", got)
	}
}

// At the fix budget, a code finding the final review raised after the budget
// was spent (never attempted at the site) is parked with that cause and needs
// no decision; one the loop already attempted, and a roast finding, still
// escalate "cap reached" for a decision.
func TestLateFinalReviewFindingIsParkedAtTheCap(t *testing.T) {
	t.Parallel()
	l := finalReviewLedger(t, "bl-sonnet-seq5600.json")
	late := openFinalReviewEntries(l)[0]
	l = l.Merge(SourceCodeRoast, 1, []Finding{newFinding("r1a2b3c4d5e6", "a.go", SeverityShouldFix, "a roast finding", "a.go::a roast finding")})
	// Finish's escalate-only call (budget 0) still asks: the person's fix gate.
	if _, w0 := l.WorkSet(OwnerCode, "code-fix", 0); !slices.ContainsFunc(w0.Decide, func(e LedgerEntry) bool { return e.ID == late.ID }) {
		t.Errorf("Finish's escalate-only work set does not ask about the final review's finding: %+v", w0.Decide)
	}
	spent := l
	spent.RouteBacks = map[string]int{"code-fix": 1}
	out, w := spent.WorkSet(OwnerCode, "code-fix", 1)
	got, _ := out.Entry(late.ID)
	if got.Status != StatusEscalated || !got.Parked || got.Reason != "found by the final review after the fix budget was spent (round 1)" {
		t.Errorf("late final-review entry: %+v", got)
	}
	for _, e := range w.Decide {
		if e.ID == late.ID {
			t.Errorf("a late final-review finding asks for a decision: %+v", w.Decide)
		}
	}
	var roast LedgerEntry
	for _, e := range out.Entries {
		if e.Source == SourceCodeRoast {
			roast = e
		}
	}
	if roast.Reason != "cap reached" || roast.Parked || !slices.ContainsFunc(w.Decide, func(e LedgerEntry) bool { return e.ID == roast.ID }) {
		t.Errorf("roast entry at the cap: %+v (decide %v)", roast, w.Decide)
	}
}

// A finding the code roast reported first and the final review then
// confirmed again is a final-review finding: its confirmation is in History,
// not Source, and it still reaches the fix loop and the late-at-cap rule.
func TestFinalReviewConfirmationOfARoastFinding(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile(filepath.Join("testdata", "finalrev", "bl-sonnet-seq5600.json"))
	if err != nil {
		t.Fatal(err)
	}
	var sub FinalReviewSubmission
	if err := json.Unmarshal(raw, &sub); err != nil {
		t.Fatal(err)
	}
	var fs []Finding
	for _, f := range keptFindings(sub.Findings) {
		fs = append(fs, ReviewInput(f))
	}
	l := NewLedger().Merge(SourceCodeRoast, 1, fs).Merge(SourceFinalReview, 2, fs)
	open := openFinalReviewEntries(l)
	if len(open) != 1 || open[0].Source != SourceCodeRoast || open[0].Anchor != "internal/scene/crawlmath.go" {
		t.Fatalf("open final-review entries %+v, want the roast-first crawl entry", open)
	}
	if items := finalReviewPunchItems(l, nil, nil); len(items) != 1 || items[0].Entry != open[0].ID {
		t.Errorf("punch items %+v", items)
	}
	if !lateFinalReview(open[0], "code-fix") {
		t.Error("a final-review confirmation never attempted is not late at the cap")
	}
}

// A final review's finding identity is explicit both ways. A reworded
// re-report citing the open entry's id stays that one entry with its attempt;
// the same rewording without a citation, on a path that holds an open entry,
// is refused until the reviewer cites it or marks it new. A citation must name
// an open or escalated entry on the finding's own path: a new defect elsewhere
// citing the crawl entry is refused, so it can never take over that entry and
// lose its own fix item.
func TestFinalReviewCitedIDKeepsIdentity(t *testing.T) {
	t.Parallel()
	l := finalReviewLedger(t, "bl-sonnet-seq5600.json")
	entry := openFinalReviewEntries(l)[0]
	l = l.Attempt("code-fix", []string{entry.ID})
	reworded := ReviewFinding{Severity: SeverityBlocking, Path: repoPath(entry.Anchor), Title: "Crawl still draws with K=0.5*dmax and zfar=8", Detail: "constants not updated", LedgerID: entry.ID}
	if err := checkCitedIDs(l, []ReviewFinding{reworded}); err != nil {
		t.Fatalf("an open entry's id refused: %v", err)
	}
	cited := l.Merge(SourceFinalReview, 2, finalReviewFindings([]ReviewFinding{reworded}))
	if open := openFinalReviewEntries(cited); len(open) != 1 || open[0].ID != entry.ID || Attempts(open[0], "code-fix") != 1 {
		t.Errorf("cited re-report: open entries %+v, want the one entry with its attempt", open)
	}

	uncited := reworded
	uncited.LedgerID = ""
	if err := checkCitedIDs(l, []ReviewFinding{uncited}); err == nil || !strings.Contains(err.Error(), "cite one if this is the same finding, or mark it new: true") || !strings.Contains(err.Error(), entry.ID) {
		t.Errorf("an uncited finding on a path with an open entry: %v", err)
	}
	sub := finalReviewSubmission(t, "bl-sonnet-seq5600.json")
	for _, f := range keptFindings(sub.Findings) {
		if err := checkCitedIDs(l, []ReviewFinding{f}); err != nil {
			t.Errorf("the same path and title re-reported uncited (the same key, so the same id) refused: %v", err)
		}
	}
	marked := uncited
	marked.New = true
	if err := checkCitedIDs(l, []ReviewFinding{marked}); err != nil {
		t.Errorf("a finding marked new refused: %v", err)
	}
	if open := openFinalReviewEntries(l.Merge(SourceFinalReview, 2, finalReviewFindings([]ReviewFinding{marked}))); len(open) != 2 {
		t.Errorf("a finding marked new is its own entry: %d open", len(open))
	}

	elsewhere := ReviewFinding{Severity: SeverityBlocking, Path: repoPath("internal/io/unrelated.go"), Title: "Flush loses queued data", Detail: "d", LedgerID: entry.ID}
	if err := checkCitedIDs(l, []ReviewFinding{elsewhere}); err == nil || !strings.Contains(err.Error(), "an entry on "+entry.Anchor) || !strings.Contains(err.Error(), "internal/io/unrelated.go") {
		t.Errorf("a citation of an entry on another path: %v", err)
	}
	elsewhere.LedgerID = ""
	if err := checkCitedIDs(l, []ReviewFinding{elsewhere}); err != nil {
		t.Errorf("an uncited finding on a path with no open entry refused: %v", err)
	}

	unknown := reworded
	unknown.LedgerID = "0123456789ab"
	if err := checkCitedIDs(l, []ReviewFinding{unknown}); err == nil || !strings.Contains(err.Error(), "does not hold") {
		t.Errorf("an unknown id: %v", err)
	}
	applied, _ := l.Entry(entry.ID)
	applied.Status = StatusApplied
	if err := checkCitedIDs(l.Update(applied), []ReviewFinding{reworded}); err == nil || !strings.Contains(err.Error(), "not open or escalated") {
		t.Errorf("a settled id: %v", err)
	}
	both := reworded
	both.New = true
	if err := checkCitedIDs(l, []ReviewFinding{both}); err == nil || !strings.Contains(err.Error(), "choose one") {
		t.Errorf("cited and new: %v", err)
	}
}
