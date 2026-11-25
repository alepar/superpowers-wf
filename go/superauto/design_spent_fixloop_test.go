package superauto

import (
	"slices"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

// Step-back and fix exhaustion: a fix round's step-back, proposer or fixer
// that cannot hand back spends its part of the round; the design goes on
// (design_spent.go).

func fixLoopSteps() []wftest.Step {
	return append(designThroughCoverage(), roastRound(NotConverged, 1, "/records/demo-roast-design-1.md"))
}

// A step-back that cannot be had is not a stop: the round goes on as a local
// fix without a record, and the entry is a gap: the round ran without one.
func TestSpentStepBackGoesOnAsALocalFix(t *testing.T) {
	t.Parallel()
	for name, fails := range map[string][]wftest.Step{
		"blocked":      {failAt("Step1", wf.FailBlocked, "the ledger names a report that is gone")},
		"failed twice": {failAt("Step1", wf.FailTransient, "crashed"), failAt("Step1", wf.FailTransient, "crashed")},
	} {
		t.Run(name, func(t *testing.T) {
			w, _, _, _ := crossCheckWorld(t)
			tr := runDesignWithParams(t, "", Options{Autonomous: true}, w, map[string]string{DepthParam: DepthStandard}, append(fixLoopSteps(), fails...)...)
			route := tr.Route()
			spent := slices.Index(route, "super-design/Step1Spent")
			if tr.Terminal() == "DesignStopped" || spent < 0 || spent+1 >= len(route) || route[spent+1] != "super-design/StepBranch" || visitsOf(tr, "FixPropose") != 1 {
				t.Fatalf("terminal %q, want Step1Spent, the branch and the local fix's proposal: %v", tr.Terminal(), route)
			}
			entries := gateLedgerEntries(w)
			if len(entries) != 1 || !strings.Contains(entries[0], gateGap) || !strings.Contains(entries[0], "- [gap] Step1 could not act: ") || !strings.Contains(entries[0], "local fix without one") {
				t.Errorf("gate ledger entries %q, want one gap naming the step", entries)
			}
		})
	}
	w, _, _, _ := crossCheckWorld(t)
	steps := append(slices.Insert(fixLoopSteps(), 3, wftest.AnswerAt("TopSplit", string(splitDecline))), failAt("Step1", wf.FailBlocked, "the ledger names a report that is gone"))
	if tr := runDesignWithParams(t, "", Options{}, w, map[string]string{DepthParam: DepthStandard}, steps...); tr.Terminal() != "DesignStopped" || len(gateLedgerEntries(w)) != 0 {
		t.Errorf("attended: terminal %q with %d entries, want the stop and no gap: %v", tr.Terminal(), len(gateLedgerEntries(w)), tr.Route())
	}
}

// A fix round whose proposer or fixer cannot hand back has spent its round:
// the design re-roasts, and the next round's fixer has the work again. While
// the depth schedule has a fix round left the next round runs; with the
// rounds spent the re-roast is the capped round and the ledger exit parks the
// open findings. The entry is a gap either way.
func TestSpentFixRoundReRoasts(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, state string
		before      func(f Finding) []wftest.Step
	}{
		{"proposer", "FixPropose", func(Finding) []wftest.Step { return nil }},
		{"fixer", "Fix", func(f Finding) []wftest.Step {
			return []wftest.Step{proposeStep(f.ID, crossCheckOther.ID), crossCheckClean()}
		}},
	} {
		for depth, disposition := range map[string]string{"6": gateGap, "": gateGap} {
			for _, class := range []wf.FailureClass{wf.FailBlocked, wf.FailTransient} {
				t.Run(tc.name+"/"+depth+"/"+string(class), func(t *testing.T) {
					w, _, f, _ := crossCheckWorld(t)
					params := map[string]string{}
					if depth != "" {
						params[DesignRoundsParam] = depth // roast rounds: one fewer fix rounds
					}
					fail := failAt(tc.state, class, "the work items name a spec that is gone")
					steps := append(append(fixLoopSteps(), wftest.SubmitAt("Step1", stepBackLocal())), tc.before(f)...)
					steps = append(steps, fail)
					if class == wf.FailTransient {
						steps = append(steps, fail)
					}
					tr := runDesignWithParams(t, "", Options{Autonomous: true}, w, params, steps...)
					route := tr.Route()
					spent := slices.Index(route, "super-design/"+tc.state+"Spent")
					if tr.Terminal() == "DesignStopped" || spent < 0 || spent+1 >= len(route) || route[spent+1] != "super-design/DesignRoast" || visitsOf(tr, "DesignRoast") != 2 || visitsOf(tr, "DesignFixClaims") != 0 {
						t.Fatalf("terminal %q, want %sSpent then the re-roast, with no claims recorded: %v", tr.Terminal(), tc.state, route)
					}
					entries := gateLedgerEntries(w)
					status := "- [gap] "
					if disposition == gateReturned {
						status = "- [open] "
					}
					if len(entries) != 1 || !strings.Contains(entries[0], disposition) || !strings.Contains(entries[0], status+tc.state+" could not act: ") || !strings.Contains(entries[0], "fix round 1") {
						t.Errorf("gate ledger entries %q, want one %q entry naming the step and the round", entries, disposition)
					}
					// The spent round is counted: the re-roast is round 2, and at
					// the default depth it is the capped round.
					ins := designRoastInputs(t, tr)
					if len(ins) != 2 || ins[1].Iteration != 2 || (depth == "") != (ins[1].Cap == 2) {
						t.Errorf("roast inputs %+v, want round 2 after the spent fix round, capped only when the rounds are spent", ins)
					}
				})
			}
		}
	}
	w, _, _, _ := crossCheckWorld(t)
	steps := append(slices.Insert(fixLoopSteps(), 3, wftest.AnswerAt("TopSplit", string(splitDecline))), wftest.SubmitAt("Step1", stepBackLocal()), failAt("FixPropose", wf.FailBlocked, "gone"))
	if tr := runDesignWithParams(t, "", Options{}, w, map[string]string{DepthParam: DepthStandard}, steps...); tr.Terminal() != "DesignStopped" || len(gateLedgerEntries(w)) != 0 {
		t.Errorf("attended: terminal %q with %d entries, want the stop and no gap: %v", tr.Terminal(), len(gateLedgerEntries(w)), tr.Route())
	}
}

// A conflict step-back that reports blocked is an impasse, as one that fails
// twice already was: the conflicting fixes are escalated and the rest applies.
func TestBlockedConflictStepBackIsAnImpasse(t *testing.T) {
	t.Parallel()
	w, _, f, h := crossCheckWorld(t)
	steps := append(append(fixLoopSteps(), wftest.SubmitAt("Step1", stepBackLocal())), conflictSteps(f, h)...)
	steps = append(steps, failAt("ConflictStepBack", wf.FailBlocked, "the conflicts file is gone"))
	tr := runDesignWithParams(t, "", Options{Autonomous: true}, w, map[string]string{DepthParam: DepthStandard}, steps...)
	if tr.Terminal() == "DesignStopped" || visitsOf(tr, "ConflictStepBack") != 1 || visitsOf(tr, "FixImpasse") != 1 || visitsOf(tr, "Fix") != 1 {
		t.Fatalf("terminal %q, want the blocked conflict step-back taken as an impasse and the rest of the plan applied: %v", tr.Terminal(), tr.Route())
	}
}
