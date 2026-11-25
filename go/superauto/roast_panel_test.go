package superauto

import (
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
	"testing"
)

func TestRoastPanelRequiresTiebreak(t *testing.T) {
	for _, tc := range []struct {
		name  string
		first []wftest.Step
		want  string
	}{
		{"severity split", []wftest.Step{wftest.SubmitAt("RoastSeatJudge", RoastSeatVote{Verdict: "CONFIRM", Severity: "Blocking", Evidence: "ground", Command: "go run probe.go", Output: "panic: nil pointer dereference", Scenario: "Input nil; specified dereference produces panic instead of error"}), wftest.SubmitAt("RoastSeatJudge", RoastSeatVote{Verdict: "CONFIRM", Severity: "Nit", Evidence: "reproduce", Command: "go run probe.go", Output: "panic: nil pointer dereference", Scenario: "Input nil; specified dereference produces panic instead of error"})}, "confirmed"},
		{"both inconclusive", []wftest.Step{wftest.SubmitAt("RoastSeatJudge", RoastSeatVote{Verdict: "UNVERIFIED", Severity: "FYI", Evidence: "unknown", Command: "go run probe.go", Output: "panic: nil pointer dereference", Scenario: "Input nil; specified dereference produces panic instead of error"}), wftest.SubmitAt("RoastSeatJudge", RoastSeatVote{Verdict: "UNVERIFIED", Severity: "FYI", Evidence: "unknown", Command: "go run probe.go", Output: "panic: nil pointer dereference", Scenario: "Input nil; specified dereference produces panic instead of error"})}, "unverified"},
		{"lost ground", script(exhaust(2, wftest.SubmitAt("RoastSeatJudge", RoastSeatVote{})), wftest.SubmitAt("RoastSeatJudge", RoastSeatVote{Verdict: "REJECT", Severity: "FYI", Evidence: "passes", Command: "go run probe.go", Output: "panic: nil pointer dereference", Scenario: "Input nil; specified dereference produces panic instead of error"})), "rejected"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRoastRun(t, prInput(2), []string{"correctness"}, readyOK, false)
			steps := append(tc.first, wftest.SubmitAt("RoastSeatJudge", RoastSeatVote{Verdict: "REJECT", Severity: "FYI", Evidence: "refuted", Command: "go run probe.go", Output: "panic: nil pointer dereference", Scenario: "Input nil; specified dereference produces panic instead of error"}))
			tr := r.run(prRound(steps, okReport)...)
			seats := issued(t, tr, "RoastSeatJudge")
			mustContain(t, "last seat", seats[len(seats)-1].Prompt, "SEAT refute")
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
func TestReproduceConfirmationNeedsExecutableEvidence(t *testing.T) {
	r := newRoastRun(t, prInput(2), []string{"correctness"}, readyOK, false)
	steps := []wftest.Step{
		wftest.SubmitAt("RoastSeatJudge", RoastSeatVote{Verdict: "CONFIRM", Severity: "Blocking", Evidence: "read proof", Command: "go run probe.go", Output: "panic: nil pointer dereference", Scenario: "Input nil; specified dereference produces panic instead of error"}),
		wftest.SubmitAt("RoastSeatJudge", RoastSeatVote{Verdict: "CONFIRM", Severity: "Blocking", Evidence: "static proof only"}),
		wftest.SubmitAt("RoastSeatJudge", RoastSeatVote{Verdict: "CONFIRM", Severity: "Blocking", Evidence: "reproduced", Command: "go run ./probe.go", Output: "panic: nil pointer dereference"}),
	}
	tr := r.run(prRound(steps, okReport)...)
	seats := issued(t, tr, "RoastSeatJudge")
	if len(seats) != 3 {
		t.Fatalf("got %d instructions, want ground plus rejected/retried reproduce", len(seats))
	}
	mustContain(t, "retried reproduce", seats[2].Prompt, "SEAT reproduce")
}

func TestReproductionEvidenceContract(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, seat string
		mode       RoastMode
		vote       RoastSeatVote
		valid      bool
	}{
		{"ground can reason", "ground", ModePR, RoastSeatVote{Verdict: "CONFIRM", Severity: "Blocking", Evidence: "source proof"}, true},
		{"PR cannot reason only", "reproduce", ModePR, RoastSeatVote{Verdict: "CONFIRM", Severity: "Blocking", Evidence: "source proof"}, false},
		{"PR cannot omit output", "reproduce", ModePR, RoastSeatVote{Verdict: "CONFIRM", Severity: "Blocking", Evidence: "proof", Command: "go run probe.go"}, false},
		{"PR cannot spoof seat", "reproduce", ModePR, RoastSeatVote{Seat: "ground", Verdict: "CONFIRM", Severity: "Blocking", Evidence: "proof"}, false},
		{"PR run evidence", "reproduce", ModePR, RoastSeatVote{Verdict: "CONFIRM", Severity: "Blocking", Evidence: "proof", Command: "go run probe.go", Output: "panic: nil dereference"}, true},
		{"design needs scenario", "reproduce", ModeDesign, RoastSeatVote{Verdict: "CONFIRM", Severity: "Blocking", Evidence: "unsupported assertion"}, false},
		{"design worked scenario", "reproduce", ModeDesign, RoastSeatVote{Verdict: "CONFIRM", Severity: "Blocking", Evidence: "spec section 2", Scenario: "Input two writers. Both read 0 per step 1, then both write 1 per step 2; expected 2, actual 1."}, true},
		{"inconclusive is accepted", "reproduce", ModePR, RoastSeatVote{Verdict: "UNVERIFIED", Severity: "FYI", Evidence: "could not construct fair probe"}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := checkSeatEvidence(tc.vote, RoastSeat{Name: tc.seat, Mode: tc.mode})
			if (err == nil) != tc.valid {
				t.Fatalf("valid=%v error=%v", tc.valid, err)
			}
		})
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
