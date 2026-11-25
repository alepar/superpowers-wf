package superauto

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

// Roast policy rule 4 (vision, 2026-11-20): a judge seat that fails or is
// lost is retried once, then recorded absent; the panel decides on the seats
// that answered, and a lost seat never holds up the round.
func TestPanelDecidesOnTheSeatsThatAnswered(t *testing.T) {
	t.Parallel()
	confirm := RoastSeatVote{Verdict: "CONFIRM", Severity: "Blocking", Evidence: "e"}
	reject := RoastSeatVote{Verdict: "REJECT", Evidence: "e"}
	for _, c := range []struct {
		name                      string
		votes                     []RoastSeatVote
		expected                  int
		confirmed, absent, notVer bool
	}{
		{"two seats, no loss", []RoastSeatVote{confirm, confirm}, 2, true, false, false},
		// A must-fix confirmation still needs two votes (reporter-prompt.md,
		// guard-audit F6): one Blocking vote leaves the finding unverified.
		{"one of three answered, confirms a Blocking", []RoastSeatVote{confirm}, 3, false, false, true},
		{"one of three answered, confirms a Nit", []RoastSeatVote{{Verdict: "CONFIRM", Severity: "Nit", Evidence: "e"}}, 3, true, false, false},
		{"one of three answered, rejects", []RoastSeatVote{reject}, 3, false, false, false},
		{"none answered: absent", nil, 2, false, true, false},
		{"two of three answered, split", []RoastSeatVote{confirm, reject}, 3, false, false, true},
	} {
		v := panelVerdict("f1", c.votes, c.expected)
		if v.Confirmed != c.confirmed || v.absent() != c.absent || (v.NotVerified && !c.absent) != c.notVer {
			t.Errorf("%s: %+v", c.name, v)
		}
		if lost := len(c.votes) < c.expected; v.LostSeat != lost {
			t.Errorf("%s: LostSeat %v, want %v (it is recorded)", c.name, v.LostSeat, lost)
		}
	}
}

// A lost seat or an absent panel is recorded but leaves the round's
// coverage whole: the round can converge on the panels that decided.
func TestLostSeatsDoNotHoldUpTheRound(t *testing.T) {
	t.Parallel()
	var cov RoastCoverage
	tallyJudges(&cov, wf.MapResult[string, RoastPanelVerdict]{Items: map[string]wf.Instance[RoastPanelVerdict]{
		"f1": {Result: RoastPanelVerdict{Finding: "f1", LostSeat: true}},                    // decided (rejected) on the seats that answered
		"f2": {Result: RoastPanelVerdict{Finding: "f2", NotVerified: true, LostSeat: true}}, // no seat answered
	}})
	if cov.LowCoverage || cov.NotVerifiedCount != 0 || cov.AbsentFindings != 1 || cov.RejectedFindings != 1 || cov.LostSeats != 2 {
		t.Errorf("coverage %+v: want whole, one rejected, one absent", cov)
	}
}

// Roast policy rules 1 and 2 (vision, 2026-11-20): Blocking and Should-fix
// candidates (and unrated ones) are judged, Nit and FYI never get a seat;
// one round judges at most the top N by severity (rank order kept inside a
// severity), and the rest are reported unjudged as overflow.
func TestJudgeSelectGatesBySeverityAndCaps(t *testing.T) {
	t.Parallel()
	var fs []RoastFinding
	add := func(n int, sev string) {
		for range n {
			fs = append(fs, RoastFinding{ID: fmt.Sprintf("f%d", len(fs)+1), SuggestedSeverity: sev})
		}
	}
	add(20, "Should-fix")
	add(5, "Nit")
	add(3, "Blocking")
	add(2, "FYI")
	judged, unjudged, overflowed := judgeSelect(fs, 12)
	if len(judged) != 12 || len(overflowed) != 11 || len(unjudged) != 7 {
		t.Fatalf("judged %d, unjudged %d, overflowed %d; want 12, 7 (Nit and FYI), 11", len(judged), len(unjudged), len(overflowed))
	}
	for i, f := range judged[:3] {
		if f.SuggestedSeverity != "Blocking" || f.ID != fmt.Sprintf("f%d", 26+i) {
			t.Errorf("judged[%d] = %+v, want the Blocking candidates first, in rank order", i, f)
		}
	}
	if judged[3].ID != "f1" || judged[11].ID != "f9" {
		t.Errorf("Should-fix judged %s..%s, want f1..f9 (rank order)", judged[3].ID, judged[11].ID)
	}
	for _, f := range append(unjudged, overflowed...) {
		if f.SuggestedSeverity == "Blocking" {
			t.Errorf("a Blocking candidate went unjudged: %+v", f)
		}
	}
	for _, f := range overflowed {
		if f.SuggestedSeverity != "Should-fix" {
			t.Errorf("overflowed %+v: only severe candidates overflow", f)
		}
	}
	// Nit and FYI are never judged, however high the cap.
	if j, _, _ := judgeSelect(fs, 100); len(j) != 23 {
		t.Errorf("cap 100 judged %d, want 23 (Blocking and Should-fix only)", len(j))
	}
}

// 57049267 review round 1, finding 2: 13 severe candidates under the default
// cap of 12, the 12 judged ones all rejected. The 13th is never a nit and
// never silently dropped: the round does not converge (panel capped), the
// reporter gets it as overflow, and the round's ledger merge holds it as an
// open entry at its suggested severity.
func TestSevereOverflowStaysOpen(t *testing.T) {
	r := newRoastRun(t, prInput(2), []string{"correctness"}, readyOK, false)
	steps := scoutedRound(13, func(i int) string { return "claim " + itoa(i) })
	for range 12 {
		steps = append(steps, panelSteps(false, false, false)[:2]...)
	}
	steps = append(steps, wftest.SubmitAt("RoastReporter", okReport))
	tr := r.run(steps...)
	if n := len(issued(t, tr, "RoastSeatJudge")); n != 24 {
		t.Fatalf("got %d seats, want 24 (12 judged panels)", n)
	}
	if routed(tr, "super-roast/RoastConverged") {
		t.Errorf("the round converged with a severe candidate unjudged: %v", tr.Route())
	}
	rep := issued(t, tr, "RoastReporter")
	if len(rep) != 1 {
		t.Fatalf("got %d reporters", len(rep))
	}
	mustContain(t, "reporter", rep[0].Prompt, `"panelCapped":true`, `"overflowedFindings":1`, `"defaultRoute":"overflow"`)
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
	open := 0
	for _, e := range merged.Entries {
		if e.Status == StatusOpen && e.Severity == "Should-fix" {
			open++
		}
	}
	if open != 1 {
		t.Errorf("%d open Should-fix entries after the merge, want 1 (the overflowed candidate)", open)
	}
}

// 26bb5927 post-cap, finding 1: the real report-status on the real merge
// output of the overflow round (13 candidates, 12 rejected, one severe
// overflow held open) is not ready: a live open Should-fix entry in
// findings.json is outstanding, as a parked one is.
func TestReportStatusCountsTheOpenOverflowEntry(t *testing.T) {
	clean, err := filepath.Abs("../../tests/super-auto/fixtures/report-status/clean.md")
	if err != nil {
		t.Fatal(err)
	}
	rs := realReportStatus(t) // resolved before the harness changes directory
	r := newRoastRun(t, prInput(2), []string{"correctness"}, readyOK, false)
	steps := scoutedRound(13, func(i int) string { return "claim " + itoa(i) })
	for range 12 {
		steps = append(steps, panelSteps(false, false, false)[:2]...)
	}
	tr := r.run(append(steps, wftest.SubmitAt("RoastReporter", okReport))...)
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
	dir := t.TempDir()
	run, err := os.ReadFile(clean)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "run.md"), run, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, FindingsPath), []byte(merged.Render()), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("bash", rs, filepath.Join(dir, "run.md"), "--tip", "3f9c2e1").Output()
	if err != nil {
		t.Fatalf("report-status: %v", err)
	}
	if got := strings.SplitN(string(out), "\n", 2)[0]; !strings.HasPrefix(got, "status: not ready") {
		t.Errorf("status %q, want not ready (one open Should-fix entry)", got)
	}
}
