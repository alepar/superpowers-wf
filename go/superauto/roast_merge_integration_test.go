package superauto

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

// roundConfirming scripts one roast round whose first scout reports f and the
// deduper ranks it Blocking; the panel confirms it 2-of-3 at Blocking. The
// second scout's finding is a Nit that reaches no judge.
func roundConfirming(f RoastScoutFinding) []wftest.Step {
	return append([]wftest.Step{
		wftest.SubmitAt("RoastTriage", RoastTriageResult{Lanes: []string{"security"}, Domains: []string{}}),
		wftest.SubmitAt("RoastScoutRun", RoastScoutResult{Findings: []RoastScoutFinding{f}}),
		wftest.SubmitAt("RoastScoutRun", RoastScoutResult{Findings: []RoastScoutFinding{sfB}}),
		wftest.SubmitAt("RoastDedupe", groupOf(group("Blocking", 1, 0), group("Nit", 2, 1))),
	}, append(panelStepsAt("Blocking", true, false, true), wftest.SubmitAt("RoastReporter", okReport))...)
}

// spw-1b4.19, the seam of the shared roast round exit: a design-roast, an
// amend-roast and a code-roast round each confirming a Blocking leave three
// entries of their own Source, one merged event per round; a second round of
// the same roast confirming the same finding adds an event to its entry, not
// an entry. Each roast is one definition run on the same records ledger.
func TestRoastRoundExitSeamAcrossTheThreeRoasts(t *testing.T) {
	design := RoastScoutFinding{Claim: "the goal omits rollback", Location: "spec.md:3", Category: "x", Evidence: "e"}
	amend := RoastScoutFinding{Claim: "the amend drops the cache", Location: "spec.md:9", Category: "x", Evidence: "e"}
	code := RoastScoutFinding{Claim: "the handle leaks", Location: "go/x.go:7", Category: "x", Evidence: "e"}
	amendIn := designInput(2)
	amendIn.Source = SourceAmendRoast
	runs := []struct {
		in      RoastInput
		roster  string
		finding RoastScoutFinding
	}{
		{designInput(1), "premortem", design},
		{designInput(2), "premortem", design}, // the same roast, the same finding, a second round
		{amendIn, "premortem", amend},
		{prInput(1), "correctness", code},
	}
	ledger := ""
	for _, run := range runs {
		r := newRoastRun(t, run.in, []string{run.roster}, readyOK, false)
		if ledger != "" { // the run's ledger so far, in this run's records root
			if err := os.WriteFile(filepath.Join("records", FindingsPath), []byte(ledger), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		r.run(roundConfirming(run.finding)...)
		ledger = readRoundLedger(t).Render()
	}
	l, err := Parse(ledger)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]struct {
		src    Source
		rounds int
	}{
		RoastID(design.Location, design.Claim): {SourceDesignRoast, 2},
		RoastID(amend.Location, amend.Claim):   {SourceAmendRoast, 1},
		RoastID(code.Location, code.Claim):     {SourceCodeRoast, 1},
	}
	if len(l.Entries) != len(want) {
		t.Fatalf("entries %+v, want three", l.Entries)
	}
	for id, w := range want {
		e := mustEntry(t, l, id)
		merged := 0
		for _, ev := range e.History {
			if ev.Event == EventMerged {
				merged++
			}
		}
		if e.Source != w.src || merged != w.rounds || e.Severity != "Blocking" {
			t.Errorf("entry %s: source %s, %d merged events, severity %s; want %s, %d, Blocking", id, e.Source, merged, e.Severity, w.src, w.rounds)
		}
	}
	if len(l.Rounds) != 4 {
		t.Errorf("round marks %+v, want one per round", l.Rounds)
	}
}
