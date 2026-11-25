package superauto

import (
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

func TestRoastPanelRequiresTiebreak(t *testing.T) {
	for _, tc := range []struct {
		name  string
		first []wftest.Step
		want  string
	}{
		{"severity split", []wftest.Step{seatStep(RoastSeatVote{Verdict: "CONFIRM", Severity: "Blocking", Evidence: "ground"}), seatStep(RoastSeatVote{Verdict: "CONFIRM", Severity: "Nit", Evidence: "reproduce"})}, "confirmed"},
		{"both inconclusive", []wftest.Step{seatStep(RoastSeatVote{Verdict: "UNVERIFIED", Severity: "FYI", Evidence: "unknown"}), seatStep(RoastSeatVote{Verdict: "UNVERIFIED", Severity: "FYI", Evidence: "unknown"})}, "unverified"},
		{"lost ground", script(exhaust(2, seatStep(RoastSeatVote{})), seatStep(RoastSeatVote{Verdict: "REJECT", Severity: "FYI", Evidence: "passes"})), "rejected"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRoastRun(t, prInput(2), []string{"correctness"}, readyOK, false)
			steps := append(tc.first, seatStep(RoastSeatVote{Verdict: "REJECT", Severity: "FYI", Evidence: "refuted"}))
			tr := r.run(prRound(steps, okReport)...)
			seats := issued(t, tr, "RoastSeatJudge")
			mustContain(t, "last seat", seats[len(seats)-1].Prompt, "SEAT refute")
			if tc.name == "severity split" {
				if n := strings.Count(seats[len(seats)-1].Prompt, `/vote.md"`); n != 2 {
					t.Errorf("refute's priorVotes name %d vote.md files, want ground's and reproduce's", n)
				}
			}
			rep := issued(t, tr, "RoastReporter")
			if len(rep) != 1 {
				t.Fatalf("reporters=%d route=%v", len(rep), tr.Route())
			}
			mustContain(t, "majority route", rep[0].Prompt, `"defaultRoute":"`+tc.want+`"`)
			if tc.name == "severity split" {
				mustContain(t, "selected severity", rep[0].Prompt, `"severity":"Nit","defaultRoute":"confirmed"`)
			}
			// Roast policy rule 4: the lost seat is recorded on its verdict,
			// and the round's coverage stays whole (it never holds the round up).
			if tc.name == "lost ground" {
				mustContain(t, "lost seat recorded", rep[0].Prompt, `"lostSeats":1`)
				mustContain(t, "coverage whole", rep[0].Prompt, `"lowCoverage":false`)
			}
		})
	}
}

func TestStandaloneCleanRoastConvergesFirstRound(t *testing.T) {
	for _, mode := range []string{"pr", "design"} {
		t.Run(mode, func(t *testing.T) {
			in := roastInputSpawned(t, map[string]string{"slug": "s", "base": "main", "workdir": ".", "integrationWorktree": ".", "records": "/records", "mode": mode, "target": "docs/spec.md"})
			r := newRoastRun(t, in, []string{"correctness"}, readyOK, false)
			r.noAssembler = mode == "pr"
			tr := r.run(wftest.SubmitAt("RoastTriage", RoastTriageResult{Lanes: []string{}, Domains: []string{}}), wftest.SubmitAt("RoastScoutRun", RoastScoutResult{Findings: []RoastScoutFinding{}}), wftest.SubmitAt("RoastDedupe", RoastDedupeGroups{Groups: []RoastDedupeGroup{}}), wftest.SubmitAt("RoastReporter", okReport))
			if !routed(tr, "super-roast/RoastConverged") {
				t.Fatalf("clean standalone round did not converge: %v", tr.Route())
			}
		})
	}
}

// A static proof is not an executable reproduction, even when ground agrees.
// A seat's full evidence is its vote.md (sw-kjlr): a vote submitted without
// it is refused and the seat retried, and the reporter's packets carry each
// accepted vote's file.
func TestSeatVoteNeedsItsEvidenceFile(t *testing.T) {
	r := newRoastRun(t, prInput(2), []string{"correctness"}, readyOK, false)
	steps := []wftest.Step{
		seatStep(RoastSeatVote{Verdict: "CONFIRM", Severity: "Blocking", Evidence: "read proof"}),
		wftest.SubmitAt("RoastSeatJudge", RoastSeatVote{Verdict: "CONFIRM", Severity: "Blocking", Evidence: "no file"}),
		seatStep(RoastSeatVote{Verdict: "CONFIRM", Severity: "Blocking", Evidence: "reproduced"}),
	}
	tr := r.run(prRound(steps, okReport)...)
	seats := issued(t, tr, "RoastSeatJudge")
	if len(seats) != 3 {
		t.Fatalf("got %d instructions, want ground plus refused/retried reproduce", len(seats))
	}
	mustContain(t, "retried reproduce", seats[2].Prompt, "SEAT reproduce")
	reporters := issued(t, tr, "RoastReporter")
	if len(reporters) == 0 {
		t.Fatal("no reporter instruction")
	}
	if n := strings.Count(reporters[0].Prompt, `/vote.md"`); n != 2 {
		t.Errorf("reporter packets name %d vote.md files, want one per accepted vote (2)", n)
	}
}

func TestStandaloneConvergenceStillRequiresCompleteCleanReview(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name     string
		cov      RoastCoverage
		degraded bool
	}{
		{"open findings confirmed this round", RoastCoverage{ReadinessComplete: true, OpenConfirmed: 1, RoundConfirmed: 1}, false},
		{"lost coverage", RoastCoverage{ReadinessComplete: true, LowCoverage: true}, false},
		{"readiness incomplete", RoastCoverage{}, false},
		{"panel capped", RoastCoverage{ReadinessComplete: true, PanelCapped: true}, false},
		{"blocking", RoastCoverage{ReadinessComplete: true, Blocking: 1}, false},
		{"reporter degraded", RoastCoverage{ReadinessComplete: true}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if roastConverged(RoastInput{Iteration: 1, SinglePass: true}, tc.degraded, tc.cov) {
				t.Fatal("incomplete standalone review converged")
			}
		})
	}
}

func TestRoastPanelMajorityAndSeverity(t *testing.T) {
	t.Parallel()
	vote := func(verdict, severity string) RoastSeatVote {
		return RoastSeatVote{Verdict: verdict, Severity: severity, Evidence: "e"}
	}
	for _, tc := range []struct {
		name               string
		votes              []RoastSeatVote
		confirmed, unknown bool
		severity           string
	}{
		{"confirm majority", []RoastSeatVote{vote("CONFIRM", "Should-fix"), vote("REJECT", "FYI"), vote("CONFIRM", "Blocking")}, true, false, "Blocking"},
		{"reject majority", []RoastSeatVote{vote("CONFIRM", "Blocking"), vote("REJECT", "FYI"), vote("REJECT", "FYI")}, false, false, ""},
		{"inconclusive no quorum", []RoastSeatVote{vote("CONFIRM", "Blocking"), vote("UNVERIFIED", "FYI"), vote("REJECT", "FYI")}, false, true, ""},
		{"one surviving confirm", []RoastSeatVote{vote("CONFIRM", "Blocking")}, false, true, ""},
		{"severity minority cannot block", []RoastSeatVote{vote("CONFIRM", "Blocking"), vote("CONFIRM", "Nit"), vote("REJECT", "FYI")}, true, false, "Nit"},
		{"severity majority blocks", []RoastSeatVote{vote("CONFIRM", "Blocking"), vote("CONFIRM", "Nit"), vote("CONFIRM", "Should-fix")}, true, false, "Blocking"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := roastPanelVerdict("f1", tc.votes, 2)
			if got.Confirmed != tc.confirmed || got.NotVerified != tc.unknown || got.Severity != tc.severity {
				t.Fatalf("got %+v", got)
			}
		})
	}
}

func TestRoastJudgeScratchIsPerFindingAndSeat(t *testing.T) {
	r := newRoastRun(t, prInput(2), []string{"correctness"}, readyOK, false)
	steps := scoutedRound(2, func(i int) string { return "claim " + itoa(i) })
	for i := 0; i < 2; i++ {
		steps = append(steps, panelSteps(true, true, true)[:2]...)
	}
	steps = append(steps, wftest.SubmitAt("RoastReporter", okReport))
	tr := r.run(steps...)
	seen := map[string]bool{}
	for _, seat := range issued(t, tr, "RoastSeatJudge") {
		scratch := seat.Inputs["SCRATCH"]
		if scratch == "" || seen[scratch] {
			t.Errorf("missing or shared judge scratch: %q", scratch)
		}
		seen[scratch] = true
	}
}

// seatStep scripts one judge seat's vote with the vote.md its contract
// requires: the full evidence lives there, the JSON carries the summary.
func seatStep(v RoastSeatVote) wftest.Step {
	return wftest.SubmitAt("RoastSeatJudge", v).WithArtifacts(map[string]string{"vote.md": "## Evidence\n\n" + v.Evidence + "\n"})
}
