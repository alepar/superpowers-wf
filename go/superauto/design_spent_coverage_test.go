package superauto

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

// Coverage degradations: a coverage round's seat or script that cannot be
// had, and a design roast round that judged nothing, spend the round; the
// design goes on with the gap recorded (design_spent.go).

func init() {
	for i, state := range []string{"CoverageCanon", "CoverageReview", "CoverageReview2", "CoverageUnion", "CoverageApply"} {
		rootSpentCases = append(rootSpentCases, spentCase{state, coverageUpTo(3 + i), "DescendCursor", "coverage round 1"})
	}
}

// A spent coverage round is finished, not repeated in place: the design
// re-reads the tree, runs the second round as a fresh one, and a second spent
// round goes on to the sweep.
func TestSpentCoverageRoundsEndAtTheSweep(t *testing.T) {
	t.Parallel()
	w := designWorld(bd.Issue{ID: "l1"})
	blocked := failAt("CoverageCanon", wf.FailBlocked, "the seat cannot read its input")
	tr := runDesign(t, Options{Autonomous: true}, w, append(designThroughCoverage()[:3], blocked, blocked)...)
	if visitsOf(tr, "CoverageCanon") != 2 || visitsOf(tr, "CoverageCanonSpent") != 2 || visitsOf(tr, "Sweep") != 1 || tr.Terminal() == "DesignStopped" {
		t.Fatalf("terminal %q, want two spent coverage rounds then the sweep: %v", tr.Terminal(), tr.Route())
	}
	if n := len(gateLedgerEntries(w)); n != 2 {
		t.Errorf("%d gate ledger entries, want one gap per spent round", n)
	}
}

// A coverage script that refuses its input (exit 2) spends the round as a
// seat that cannot be had does; an attended run keeps the stop.
func TestCoverageScriptBadInputSpendsTheRound(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		script string
		steps  int
	}{{"coverage-inputs", 3}, {"coverage-precheck", 3}, {"requirements-tally", 7}, {"coverage-divergence", 7}} {
		t.Run(tc.script, func(t *testing.T) {
			root := skillsRootFor(t)
			w := designWorld(bd.Issue{ID: "l1"})
			wftest.Exit(w, 2, "bash", root+"/super-design/scripts/"+tc.script)
			tr := runDesignAt(t, root, Options{Autonomous: true}, w, nil, designThroughCoverage()[:tc.steps]...)
			route := tr.Route()
			spent := slices.Index(route, "super-design/CoverageScriptSpent")
			if tr.Terminal() == "DesignStopped" || spent < 0 || spent+1 >= len(route) || route[spent+1] != "super-design/DescendCursor" {
				t.Fatalf("terminal %q, want the round spent at CoverageScriptSpent and the tree re-read: %v", tr.Terminal(), route)
			}
			entries := gateLedgerEntries(w)
			// The script keeps refusing here, so the second round is spent too.
			if len(entries) == 0 || !strings.Contains(entries[0], "- [gap] the coverage round's scripts could not act: one of coverage-inputs") || !strings.Contains(entries[0], "coverage round 1") {
				t.Errorf("gate ledger entries %q, want a gap naming the scripts and the round", entries)
			}

			w = designWorld(bd.Issue{ID: "l1"})
			wftest.Exit(w, 2, "bash", root+"/super-design/scripts/"+tc.script)
			steps := slices.Insert(designThroughCoverage()[:tc.steps], 3, wftest.AnswerAt("TopSplit", string(splitDecline)))
			if tr := runDesignAt(t, root, Options{}, w, nil, steps...); tr.Terminal() != "DesignStopped" || len(gateLedgerEntries(w)) != 0 {
				t.Errorf("attended: terminal %q with %d entries, want the stop and no gap: %v", tr.Terminal(), len(gateLedgerEntries(w)), tr.Route())
			}
		})
	}
}

// A degraded design roast round judged nothing. An autonomous run records
// that as a gap and takes the roast exit; it never reads the round as empty
// keys, and an attended run keeps the stop.
func TestDegradedDesignRoastRoundIsAGap(t *testing.T) {
	t.Parallel()
	world := func() *wftest.World {
		w := designWorld(bd.Issue{ID: "l1"})
		b, _ := json.Marshal(roastResult("Should-fix", []string{RoastDegradedQualifier}))
		degraded, _ := json.Marshal(shell.Result{Stdout: string(b)})
		gateOnRead(w, func(d wf.ObservationDesc) (json.RawMessage, bool) {
			if argv, _ := json.Marshal(d.Args["argv"]); d.Adapter == "shell" && strings.Contains(string(argv), ".report.json") {
				return degraded, true
			}
			return designScriptReads(d)
		})
		return w
	}
	w := world()
	tr := runDesign(t, Options{Autonomous: true}, w, append(designThroughCoverage(), roastRound(Degraded, 0, "/records/demo-roast-design-1.md"))...)
	route := tr.Route()
	spent := slices.Index(route, "super-design/StepKeysSpent")
	if tr.Terminal() == "DesignStopped" || visitsOf(tr, "Step1") != 0 || spent < 0 || spent+1 >= len(route) || route[spent+1] != "super-design/RoastExitRound" {
		t.Fatalf("terminal %q, want StepKeysSpent then the roast exit, never Step 1: %v", tr.Terminal(), route)
	}
	entries := gateLedgerEntries(w)
	if len(entries) != 1 || !strings.Contains(entries[0], "- [gap] StepKeys could not act: ") || !strings.Contains(entries[0], "round 1") {
		t.Errorf("gate ledger entries %q, want one gap naming the step and the round", entries)
	}
	w = world()
	steps := append(slices.Insert(designThroughCoverage(), 3, wftest.AnswerAt("TopSplit", string(splitDecline))), roastRound(Degraded, 0, "/records/demo-roast-design-1.md"))
	if tr := runDesign(t, Options{}, w, steps...); tr.Terminal() != "DesignStopped" || len(gateLedgerEntries(w)) != 0 {
		t.Errorf("attended: terminal %q with %d entries, want the stop and no gap: %v", tr.Terminal(), len(gateLedgerEntries(w)), tr.Route())
	}
}
