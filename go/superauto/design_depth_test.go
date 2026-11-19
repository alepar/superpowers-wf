package superauto

import (
	"encoding/json"
	"fmt"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

// The design roast follows the depth schedule (fix-loop-depth §4, §5): a
// loop that never converges runs the depth's fix rounds, the cycle's third
// round is a forced step-back, the round after the last fix round is the
// roast's capped round, and exhaustion parks the open Blocking finding at the
// ledger exit ("fix budget spent (round N)") and goes on to ready: no
// extension round, no CappedGate, no FindingDecision.
func TestDesignRoastFollowsTheDepthSchedule(t *testing.T) {
	for _, tc := range []struct {
		depth  string
		fixes  int
		forced []int // the fix rounds whose step-back is forced
	}{
		{DepthQuick, 2, nil},
		{DepthStandard, 5, []int{3}},
	} {
		t.Run(tc.depth, func(t *testing.T) {
			f := roastIn("§ Rollback", "the rollback path is undefined", "Blocking")
			l := NewLedger().Merge(SourceDesignRoast, 1, []Finding{f})
			w, _ := designLedgerWorld(t, &l, func(*Ledger) {}, bd.Issue{ID: "l1"})
			steps := designThroughCoverage()
			for r := 1; r <= tc.fixes; r++ {
				steps = append(steps, roastRound(NotConverged, 1, fmt.Sprintf("/records/demo-roast-design-%d.md", r)),
					wftest.SubmitAt("Step1", stepBackLocal()), wftest.SubmitAt("Fix", fixOut{Fixed: true}))
			}
			last := tc.fixes + 1
			steps = append(steps, roastRound(Capped, 1, fmt.Sprintf("/records/demo-roast-design-%d.md", last)),
				wftest.SubmitAt("GraphJudge", graphProposal{Applied: 1, Proposed: 1}))
			tr := runDesignWithParams(t, "", Options{Autonomous: true}, w, map[string]string{DepthParam: tc.depth}, steps...)
			if tr.Terminal() != "DesignReady" {
				t.Fatalf("terminal %q; route %v", tr.Terminal(), tr.Route())
			}
			if n := visitsOf(tr, "DesignRoast"); n != last {
				t.Errorf("%d design roast rounds, want %d", n, last)
			}
			for _, s := range []string{"CappedGate", "FindingDecision"} {
				if visitsOf(tr, s) != 0 {
					t.Errorf("the spent schedule visited %s", s)
				}
			}
			// Only the round after the last fix round is capped.
			var caps []int
			var forced []int
			step1 := 0
			for _, j := range tr.Journal() {
				switch {
				case j.Kind == wf.JournalChildSpawned && j.State == "DesignRoast":
					var spawn struct {
						Input durableRoastInput `json:"input"`
					}
					_ = json.Unmarshal(j.Data, &spawn)
					caps = append(caps, spawn.Input.Cap)
				case j.Kind == wf.JournalInstructionIssued && j.State == "Step1":
					step1++
					var d struct{ Prompt string }
					_ = json.Unmarshal(j.Data, &d)
					if strings.Contains(d.Prompt, roundKindForced) {
						forced = append(forced, step1)
					} else if !strings.Contains(d.Prompt, roundKindOrdinary) {
						t.Errorf("step-back %d names no round kind", step1)
					}
				}
			}
			wantCaps := make([]int, last)
			wantCaps[last-1] = last
			if !slices.Equal(caps, wantCaps) {
				t.Errorf("roast caps %v, want %v", caps, wantCaps)
			}
			if !slices.Equal(forced, tc.forced) {
				t.Errorf("forced step-backs at %v, want %v", forced, tc.forced)
			}
			e := mustEntry(t, l, f.ID)
			if e.Status != StatusEscalated || !e.Parked || e.Reason != fmt.Sprintf("fix budget spent (round %d)", last) {
				t.Errorf("entry %+v", e)
			}
		})
	}
}

// A degraded design coverage round's note (the CoverageSettled edge effect)
// is read back by the report's records read and listed as untested scope, one
// line per level and round; a schedule-spent finding reads "parked" in Needs
// your decision, a real escalation still "escalated".
func TestDegradedCoverageAndParkedFindingsReachTheReport(t *testing.T) {
	needBash(t)
	records := t.TempDir()
	for _, n := range []struct{ epic, round string }{{"e1", "1"}, {"e1.2", "2"}} {
		e := coverageFileEffect(wf.KeyOf("coverage-degraded", n.epic, n.round), filepath.Join(records, coverageDegradedPath(n.epic, n.round)), coverageDegradedNote(n.epic, n.round)).(wf.ExternalEffect)
		argv := argvStrings(e.Args["argv"])
		cmd := exec.Command(argv[0], argv[1:]...)
		cmd.Stdin = strings.NewReader(e.Args["stdin"].(string))
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: %v %s", argv, err, out)
		}
	}
	out, err := exec.Command("bash", "-c", promoLedgersScript, "promo-ledgers", records+"/").CombinedOutput()
	if err != nil {
		t.Fatalf("%v %s", err, out)
	}
	untested := degradedCoverageLines(string(out))
	if len(untested) != 2 || parkedPromotionLines(string(out)) != nil {
		t.Fatalf("untested %q from %s", untested, out)
	}

	f, g := roastIn("§ Rollback", "the rollback path is undefined", "Blocking"), roastIn("§ Cache", "the cache key is unowned", "Should-fix")
	l := EscalateSpent(NewLedger().Merge(SourceDesignRoast, 1, []Finding{f}), OwnerDesign, 6)
	kept, _ := KeepEntry(mustEntry(t, l, f.ID), true)
	l = l.Update(kept).Merge(SourceDesignRoast, 2, []Finding{g})
	esc, _ := Escalate(mustEntry(t, l, g.ID), "needs a decision: who owns the cache key")
	kept, _ = KeepEntry(esc, true)
	l = l.Update(kept)
	report := composeReport(ReportInput{StatusLine: "status", Untested: untested, Ledger: &l})
	for _, want := range []string{
		"design coverage round 1 of e1: fewer than two valid coverage reviews",
		"design coverage round 2 of e1.2: fewer than two valid coverage reviews",
		"(parked: fix budget spent (round 6))",
		"(escalated: needs a decision: who owns the cache key)",
	} {
		if !strings.Contains(report, want) {
			t.Errorf("report.md lacks %q:\n%s", want, report)
		}
	}
}

// The CoverageSettled edge of a degraded round (one valid review) writes the
// round's note; a round with two valid reviews writes none.
func TestDegradedCoverageRoundWritesItsNote(t *testing.T) {
	for _, valid := range []int{1, 2} {
		steps := designThroughCoverage()
		steps[7] = wftest.SubmitAt("CoverageUnion", CoverageUnionResult{Valid: valid, Findings: []CoverageFinding{}})
		w := designWorld(bd.Issue{ID: "l1"})
		runDesign(t, Options{Autonomous: true}, w, append(steps, roastRound(Converged, 0, "/records/demo-roast-design-1.md"))...)
		notes := 0
		for _, e := range wftest.Applied(w) {
			if strings.HasPrefix(fmt.Sprint(e.Key), "coverage-degraded/") {
				notes++
				if in, _ := e.Args["stdin"].(string); in == "" {
					t.Error("the note has no content")
				}
			}
		}
		if want := map[int]int{1: 1, 2: 0}[valid]; notes != want {
			t.Errorf("%d valid reviews: %d notes, want %d", valid, notes, want)
		}
	}
}
