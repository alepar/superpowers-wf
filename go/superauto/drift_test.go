package superauto

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

// Vision's drift rule (2026-11-20): a finding the panel downgraded from
// Should-fix to Nit in an earlier round counts as Nit, so drift between the
// two never buys a fix round. A re-report at Nit (or FYI) takes no judge seat
// (roast policy rule 1), so the round's merge records it: the live Should-fix
// entry is deferred as superseded by its Nit re-report, and a later Should-fix
// re-report leaves it deferred. A later Blocking re-report reopens it.
func TestShouldFixDowngradedToNitCountsAsNit(t *testing.T) {
	t.Parallel()
	x := ReportFinding{Location: "x.go:1", Claim: "the retry loop never backs off", Severity: "Should-fix"}
	id := RoastID(x.Location, x.Claim)
	l := roastLedgerMerge(NewLedger(), SourceCodeRoast, 2, []ReportFinding{x}, nil)
	l = l.DowngradeToNit([]string{id}, SourceCodeRoast, 3)
	e := mustEntry(t, l, id)
	if e.Status != StatusDeferred || !strings.HasPrefix(e.Reason, "superseded: downgraded to Nit") {
		t.Fatalf("after the Nit re-report: %+v, want deferred as downgraded to Nit", e)
	}
	l = roastLedgerMerge(l, SourceCodeRoast, 4, []ReportFinding{x}, nil)
	if e := mustEntry(t, l, id); e.Status != StatusDeferred {
		t.Errorf("a Should-fix re-report after the downgrade: %+v, want still deferred (counts as Nit)", e)
	}
	if got := lastRoundShouldFix(l); slices.Contains(got, id) {
		t.Errorf("a downgraded finding was given the extra round: %v", got)
	}
	b := x
	b.Severity = "Blocking"
	l = roastLedgerMerge(l, SourceCodeRoast, 5, []ReportFinding{b}, nil)
	if e := mustEntry(t, l, id); e.Status != StatusOpen || e.Severity != SeverityBlocking {
		t.Errorf("a Blocking re-report: %+v, want an open Blocking", e)
	}
	// Only a live Should-fix is downgraded: a Blocking, an applied and an
	// unknown id are left as they are.
	blk := ReportFinding{Location: "y.go:2", Claim: "the parser panics", Severity: "Blocking"}
	l2 := roastLedgerMerge(NewLedger(), SourceCodeRoast, 1, []ReportFinding{blk}, nil)
	if e := mustEntry(t, l2.DowngradeToNit([]string{RoastID(blk.Location, blk.Claim), "ffffffffffff"}, SourceCodeRoast, 2), RoastID(blk.Location, blk.Claim)); e.Status != StatusOpen {
		t.Errorf("a Blocking re-reported at Nit: %+v, want open", e)
	}
}

// nitReports are the ids of a round's candidates re-reported at Nit or FYI.
func TestNitReports(t *testing.T) {
	t.Parallel()
	got := nitReports([]RoastFinding{
		{Location: "a.go:1", Claim: "c1", SuggestedSeverity: "Nit"},
		{Location: "b.go:2", Claim: "c2", SuggestedSeverity: "FYI"},
		{Location: "c.go:3", Claim: "c3", SuggestedSeverity: "Should-fix"},
	})
	want := []string{RoastID("a.go:1", "c1"), RoastID("b.go:2", "c2")}
	if !slices.Equal(got, want) {
		t.Errorf("nitReports %v, want %v", got, want)
	}
}

// The drift rule through a real roast round: the ledger holds a live
// Should-fix; the round's deduper suggests Nit for the same finding (no judge
// seat); the round's ledger merge defers it as downgraded to Nit.
func TestRoastRoundDowngradesAShouldFixReReportedAtNit(t *testing.T) {
	r := newRoastRun(t, prInput(2), []string{"correctness"}, readyOK, false)
	x := ReportFinding{Location: "f0.go:1", Claim: "claim 0", Severity: "Should-fix"}
	id := RoastID(x.Location, x.Claim)
	if err := os.WriteFile(filepath.Join("records", FindingsPath), []byte(roastLedgerMerge(NewLedger(), SourceCodeRoast, 1, []ReportFinding{x}, nil).Render()), 0o644); err != nil {
		t.Fatal(err)
	}
	steps := []wftest.Step{
		wftest.SubmitAt("RoastTriage", RoastTriageResult{Lanes: []string{"security"}, Domains: []string{}}),
		wftest.SubmitAt("RoastScoutRun", RoastScoutResult{Findings: []RoastScoutFinding{}}),
		wftest.SubmitAt("RoastScoutRun", RoastScoutResult{Findings: []RoastScoutFinding{{Claim: "claim 0", Location: "f0.go:1", Category: "x", Evidence: "evidence 0"}}}),
		wftest.SubmitAt("RoastDedupe", groupOf(group("Nit", 1, 0))),
		wftest.SubmitAt("RoastReporter", okReport),
	}
	tr := r.run(steps...)
	var merged Ledger
	for _, j := range tr.Journal() {
		if j.Kind == wf.JournalAccepted && j.State == "RoastLedgerMerge" {
			var acc struct {
				Output Ledger `json:"Output"`
			}
			_ = json.Unmarshal(j.Data, &acc)
			merged = acc.Output
		}
	}
	e, ok := merged.Entry(id)
	if !ok || e.Status != StatusDeferred || !strings.HasPrefix(e.Reason, downgradedReason) {
		t.Errorf("after a Nit re-report through the roast: %+v (found %v), want deferred as downgraded to Nit; route %v", e, ok, tr.Route())
	}
}

// Drift review round 2: a downgrade needs the panel's own evidence. A Nit the
// deduper suggested (affirmative) and a Nit the panel confirmed (judged) are
// downgrades; a Nit mergeGroups synthesized for a raw finding the deduper
// left out is not, and neither is a disputed or unjudged finding.
func TestDowngradeIDsNeedThePanelsEvidence(t *testing.T) {
	t.Parallel()
	affirmed := RoastFinding{Location: "a.go:1", Claim: "affirmed", SuggestedSeverity: "Nit"}
	synth := RoastFinding{Location: "b.go:2", Claim: "left out", SuggestedSeverity: "Nit"}
	judgedNit := ReportFinding{Location: "c.go:3", Claim: "judged", Severity: "Nit"}
	judgedSF := ReportFinding{Location: "d.go:4", Claim: "still severe", Severity: "Should-fix"}
	got := downgradeIDs([]RoastFinding{affirmed, synth}, []string{RoastID(synth.Location, synth.Claim)}, []ReportFinding{judgedNit, judgedSF})
	want := []string{RoastID(affirmed.Location, affirmed.Claim), RoastID(judgedNit.Location, judgedNit.Claim)}
	if !slices.Equal(got, want) {
		t.Errorf("downgrades %v, want %v (the affirmed and the judged Nit; never the synthesized one)", got, want)
	}
}

// mergeGroups names the findings it synthesized for raw findings the deduper
// left out.
func TestMergeGroupsNamesSynthesizedFindings(t *testing.T) {
	t.Parallel()
	raw := []RoastRawFinding{{ID: 0, RoastScoutFinding: RoastScoutFinding{Claim: "claim 0", Location: "f0.go:1"}}, {ID: 1, RoastScoutFinding: RoastScoutFinding{Claim: "claim 1", Location: "f1.go:1"}}}
	fs, synth := mergeGroupsSynth(raw, []RoastDedupeGroup{{IDs: []int{1}, SuggestedSeverity: "Nit", Rank: 1}}, nil)
	if len(fs) != 2 || !slices.Equal(synth, []string{RoastID("f0.go:1", "claim 0")}) {
		t.Errorf("findings %d, synthesized %v, want 2 and [claim 0's id]", len(fs), synth)
	}
}

// A Blocking candidate for a drift-deferred id reaches the judges (so the
// merge can reopen it); any other deferred id is still filtered.
func TestJudgeFilterLetsABlockingReReportOfADowngradeThrough(t *testing.T) {
	t.Parallel()
	x := ReportFinding{Location: "x.go:1", Claim: "drifted", Severity: "Should-fix"}
	y := Finding{ID: RoastID("y.go:2", "deferred otherwise"), Anchor: "y.go:2", Text: "deferred otherwise", Severity: "Should-fix", Keys: []string{"[Should-fix] y.go:2"}}
	l := roastLedgerMerge(NewLedger(), SourceCodeRoast, 1, []ReportFinding{x}, nil).Merge(SourceCodeRoast, 1, []Finding{y})
	l = l.DowngradeToNit([]string{RoastID(x.Location, x.Claim)}, SourceCodeRoast, 2)
	other, err := Defer(mustEntry(t, l, y.ID), "out-of-scope: not this change")
	if err != nil {
		t.Fatal(err)
	}
	l = l.Update(other)
	groups := []RoastFinding{
		{Location: x.Location, Claim: x.Claim, SuggestedSeverity: "Blocking"},
		{Location: x.Location, Claim: x.Claim, SuggestedSeverity: "Should-fix"},
		{Location: "y.go:2", Claim: "deferred otherwise", SuggestedSeverity: "Blocking"},
	}
	kept, _ := judgeFilter(groups, l, "", nil)
	if len(kept) != 1 || kept[0].SuggestedSeverity != "Blocking" || kept[0].Location != x.Location {
		t.Errorf("kept %+v, want only the Blocking re-report of the drift-deferred finding", kept)
	}
}

// Through a real roast round: the deduper groups only raw finding 1 (Nit),
// so raw finding 0's Nit is synthesized. Both ids hold live Should-fix
// entries; only raw finding 1's is downgraded.
func TestRoastRoundDoesNotDowngradeASynthesizedNit(t *testing.T) {
	r := newRoastRun(t, prInput(2), []string{"correctness"}, readyOK, false)
	a := ReportFinding{Location: "f0.go:1", Claim: "claim 0", Severity: "Should-fix"}
	b := ReportFinding{Location: "f1.go:1", Claim: "claim 1", Severity: "Should-fix"}
	if err := os.WriteFile(filepath.Join("records", FindingsPath), []byte(roastLedgerMerge(NewLedger(), SourceCodeRoast, 1, []ReportFinding{a, b}, nil).Render()), 0o644); err != nil {
		t.Fatal(err)
	}
	tr := r.run(
		wftest.SubmitAt("RoastTriage", RoastTriageResult{Lanes: []string{"security"}, Domains: []string{}}),
		wftest.SubmitAt("RoastScoutRun", RoastScoutResult{Findings: []RoastScoutFinding{{Claim: "claim 0", Location: "f0.go:1", Category: "x", Evidence: "e0"}}}),
		wftest.SubmitAt("RoastScoutRun", RoastScoutResult{Findings: []RoastScoutFinding{{Claim: "claim 1", Location: "f1.go:1", Category: "x", Evidence: "e1"}}}),
		wftest.SubmitAt("RoastDedupe", groupOf(group("Nit", 1, 1))),
		wftest.SubmitAt("RoastReporter", okReport),
	)
	var merged Ledger
	for _, j := range tr.Journal() {
		if j.Kind == wf.JournalAccepted && j.State == "RoastLedgerMerge" {
			var acc struct {
				Output Ledger `json:"Output"`
			}
			_ = json.Unmarshal(j.Data, &acc)
			merged = acc.Output
		}
	}
	if e, _ := merged.Entry(RoastID(a.Location, a.Claim)); e.Status == StatusDeferred {
		t.Errorf("a synthesized Nit downgraded a live Should-fix: %+v", e)
	}
	if e, _ := merged.Entry(RoastID(b.Location, b.Claim)); e.Status != StatusDeferred {
		t.Errorf("the deduper's own Nit: %+v, want deferred; route %v", e, tr.Route())
	}
}

// Drift final round: the evidence is resolved per ledger id before any
// downgrade. Two raw reports with one location and claim: one group
// suggested Nit (unjudged), the other was judged and confirmed Should-fix.
// The confirmed Should-fix vetoes the weaker suggestion: no downgrade.
func TestDowngradeIDsLetAStrongerVerdictVetoAWeakerSuggestion(t *testing.T) {
	t.Parallel()
	nit := RoastFinding{Location: "s.go:1", Claim: "same claim", SuggestedSeverity: "Nit"}
	sf := ReportFinding{Location: "s.go:1", Claim: "same claim", Severity: "Should-fix"}
	if got := downgradeIDs([]RoastFinding{nit}, nil, []ReportFinding{sf}); len(got) != 0 {
		t.Errorf("downgrades %v, want none: the same id was confirmed Should-fix", got)
	}
	blk := sf
	blk.Severity = "Blocking"
	if got := downgradeIDs([]RoastFinding{nit}, nil, []ReportFinding{{Location: "s.go:1", Claim: "same claim", Severity: "Nit"}, blk}); len(got) != 0 {
		t.Errorf("downgrades %v, want none: a Blocking verdict on the same id vetoes", got)
	}
}
