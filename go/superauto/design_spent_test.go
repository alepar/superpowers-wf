package superauto

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

// A design step whose agent reports blocked, or whose hand-back fails twice,
// does not end an autonomous run (guard-audit: "a design gate never ends an
// autonomous run"). The step's Spent state records what the design goes on
// without in the root's promotion ledger and the design proceeds. An attended
// run keeps the stop it had.

// failAt scripts the agent at a design state failing with class.
func failAt(state string, class wf.FailureClass, reason string) wftest.Step {
	switch state {
	case "PromoReview":
		type PromoReview struct{}
		return wftest.Fail[PromoReview, promoOut](nil, class, reason)
	case "CoverageCanon":
		type CoverageCanon struct{}
		return wftest.Fail[CoverageCanon, CoverageCanonResult](nil, class, reason)
	case "CoverageReview":
		type CoverageReview struct{}
		return wftest.Fail[CoverageReview, CoverageReviewResult](nil, class, reason)
	case "CoverageReview2":
		type CoverageReview2 struct{}
		return wftest.Fail[CoverageReview2, CoverageReviewResult](nil, class, reason)
	case "CoverageUnion":
		type CoverageUnion struct{}
		return wftest.Fail[CoverageUnion, CoverageUnionResult](nil, class, reason)
	case "CoverageApply":
		type CoverageApply struct{}
		return wftest.Fail[CoverageApply, coverageApplied](nil, class, reason)
	case "CoverageDisposition":
		type CoverageDisposition struct{}
		return wftest.Fail[CoverageDisposition, coverageApplied](nil, class, reason)
	case "Step1":
		type Step1 struct{}
		return wftest.Fail[Step1, StepBackResult](nil, class, reason)
	case "FixPropose":
		type FixPropose struct{}
		return wftest.Fail[FixPropose, fixPlan](nil, class, reason)
	case "Fix":
		type Fix struct{}
		return wftest.Fail[Fix, fixOut](nil, class, reason)
	case "ConflictStepBack":
		type ConflictStepBack struct{}
		return wftest.Fail[ConflictStepBack, StepBackResult](nil, class, reason)
	}
	panic("failAt: no marker for " + state)
}

// spentCase is one routed step: the steps that reach it, the state its Spent
// state goes on to, and the gate-ledger disposition it records.
type spentCase struct {
	state  string
	prefix func() []wftest.Step
	onward string
	lost   string // a phrase of what the design went on without
}

// rootSpentCases are the root design's routed steps the table tests below
// run; a test file of another cause class adds its own (init).
var rootSpentCases = []spentCase{{"PromoReview", coverageUpTo(3), "TopSplit", "none was promoted"}}

// coverageUpTo is the first n steps of a design run through its first
// coverage round.
func coverageUpTo(n int) func() []wftest.Step {
	return func() []wftest.Step { return designThroughCoverage()[:n] }
}

// spentRoute asserts tr went from state through its Spent state to onward
// with one gap entry naming state and the cause.
func spentRoute(t *testing.T, tr *wftest.Trace, w *wftest.World, tc spentCase, cause string) {
	t.Helper()
	route := tr.Route()
	spent := slices.Index(route, "super-design/"+tc.state+"Spent")
	if tr.Terminal() == "DesignStopped" || spent < 0 || spent+1 >= len(route) || route[spent+1] != "super-design/"+tc.onward {
		t.Fatalf("%s: terminal %q, want the design to go on through %sSpent to %s: %v", tc.state, tr.Terminal(), tc.state, tc.onward, route)
	}
	entries := gateLedgerEntries(w)
	if len(entries) != 1 || !strings.Contains(entries[0], gateGap) || !strings.Contains(entries[0], "- [gap] "+tc.state+" could not act: ") ||
		!strings.Contains(entries[0], cause) || !strings.Contains(entries[0], tc.lost) {
		t.Errorf("%s: gate ledger entries %q, want one gap naming the step, %q and %q", tc.state, entries, cause, tc.lost)
	}
}

func TestBlockedDesignStepProceedsWithItsGapRecorded(t *testing.T) {
	for _, tc := range rootSpentCases {
		t.Run(tc.state, func(t *testing.T) {
			w := designWorld(bd.Issue{ID: "l1"})
			tr := runDesign(t, Options{Autonomous: true}, w, append(tc.prefix(), failAt(tc.state, wf.FailBlocked, "the seat cannot read its input"))...)
			spentRoute(t, tr, w, tc, "blocked: the seat cannot read its input")
		})
	}
}

func TestDesignStepFailedTwiceProceedsWithItsGapRecorded(t *testing.T) {
	for _, tc := range rootSpentCases {
		t.Run(tc.state, func(t *testing.T) {
			w := designWorld(bd.Issue{ID: "l1"})
			fail := failAt(tc.state, wf.FailTransient, "the seat crashed")
			tr := runDesign(t, Options{Autonomous: true}, w, append(tc.prefix(), fail, fail)...)
			spentRoute(t, tr, w, tc, "its hand-back failed or was refused twice")
		})
	}
}

// A person present keeps the stop: the Spent state ends the design as the
// step's own edge did, and records no gap.
func TestAttendedDesignStepStillStops(t *testing.T) {
	for _, tc := range rootSpentCases {
		t.Run(tc.state, func(t *testing.T) {
			w := designWorld(bd.Issue{ID: "l1"})
			steps := tc.prefix()
			// An attended run is asked the top split before coverage.
			if len(steps) > 3 {
				steps = slices.Insert(steps, 4, wftest.AnswerAt("TopSplit", string(splitDecline)))
			}
			tr := runDesign(t, Options{}, w, append(steps, failAt(tc.state, wf.FailBlocked, "the seat cannot read its input"))...)
			if tr.Terminal() != "DesignStopped" || len(gateLedgerEntries(w)) != 0 {
				t.Errorf("%s: terminal %q with %d ledger entries, want the attended stop and no gap: %v", tc.state, tr.Terminal(), len(gateLedgerEntries(w)), tr.Route())
			}
		})
	}
}

// A scope disposition that cannot be had leaves its request as it stands: the
// gap names the request and the next request is taken.
func TestSpentCoverageDispositionTakesTheNextRequest(t *testing.T) {
	requests := []coverageScopeRequest{{Kind: "ORPHAN", Subject: "task", Evidence: "no goal", Proposal: "delete"}, {Kind: "ORPHAN", Subject: "other", Evidence: "no goal", Proposal: "delete"}}
	for name, fails := range map[string][]wftest.Step{
		"blocked":      {failAt("CoverageDisposition", wf.FailBlocked, "the request names a bead that is gone")},
		"failed twice": {failAt("CoverageDisposition", wf.FailTransient, "crashed"), failAt("CoverageDisposition", wf.FailTransient, "crashed")},
	} {
		t.Run(name, func(t *testing.T) {
			w := designWorld(bd.Issue{ID: "l1"})
			steps := designThroughCoverage()
			steps[8] = wftest.SubmitAt("CoverageApply", coverageApplied{Requests: requests})
			tr := runDesign(t, Options{Autonomous: true}, w, append(append(steps, fails...), wftest.SubmitAt("CoverageDisposition", coverageApplied{}))...)
			if tr.Terminal() == "DesignStopped" || visitsOf(tr, "CoverageDispositionSpent") != 1 || visitsOf(tr, "CoverageDisposition") != 2 || visitsOf(tr, "CoverageSettled") != 1 {
				t.Fatalf("terminal %q, want the first request skipped, the second disposed and the round settled: %v", tr.Terminal(), tr.Route())
			}
			entries := gateLedgerEntries(w)
			if len(entries) != 1 || !strings.Contains(entries[0], "- [gap] CoverageDisposition could not act: ") || !strings.Contains(entries[0], "scope request r1/ORPHAN/task was not applied") {
				t.Errorf("gate ledger entries %q, want one gap naming the step and the request", entries)
			}
		})
	}
	// Attended: the person answers the gate, and the blocked disposition stops.
	w := designWorld(bd.Issue{ID: "l1"})
	steps := slices.Insert(designThroughCoverage(), 4, wftest.AnswerAt("TopSplit", string(splitDecline)))
	steps[9] = wftest.SubmitAt("CoverageApply", coverageApplied{Requests: requests})
	steps = append(steps, wftest.AnswerAt("CoverageOrphan", "apply"), failAt("CoverageDisposition", wf.FailBlocked, "the request names a bead that is gone"))
	if tr := runDesign(t, Options{}, w, steps...); tr.Terminal() != "DesignStopped" || len(gateLedgerEntries(w)) != 0 {
		t.Errorf("attended: terminal %q with %d entries, want the stop and no gap: %v", tr.Terminal(), len(gateLedgerEntries(w)), tr.Route())
	}
}

// fixLoopSteps drives a design to the first fix round's Step 1.
// A local level whose spec, abstractions or decomposition agent spends its
// attempts ends unfinished, not stopped: nothing in the environment failed,
// and the parent decides (TestUnfinishedLocalLevelIsSetAside). Its marker
// stays.
func TestLocalAgentSpentLeavesTheLevelUnfinished(t *testing.T) {
	type (
		LocalBrainstorm struct{}
		LocalKeyAbs     struct{}
		LocalDecompose  struct{}
	)
	for i, fail := range []wftest.Step{
		wftest.Fail[LocalBrainstorm, brainstormOut](nil, wf.FailTransient, "crashed"),
		wftest.Fail[LocalKeyAbs, keyAbsOut](nil, wf.FailTransient, "crashed"),
		wftest.Fail[LocalDecompose, designPlan](nil, wf.FailTransient, "crashed"),
	} {
		w := localPromotionWorld()
		tr := runLocalDesign(t, w, append(localDesignSteps()[:i], fail, fail)...)
		if tr.Terminal() != "LocalDesignUnfinished" || localMarkerClears(w) != 0 {
			t.Errorf("agent %d: terminal %q with %d marker clears, want LocalDesignUnfinished and the marker kept: %v", i, tr.Terminal(), localMarkerClears(w), tr.Route())
		}
	}
}

// A local promotion review that cannot be had promotes nothing: the gap goes
// into the level's ledger and the level completes as decomposed.
func TestSpentLocalPromotionReviewPromotesNothing(t *testing.T) {
	type LocalPromoReview struct{}
	for name, fails := range map[string][]wftest.Step{
		"blocked":      {wftest.Fail[LocalPromoReview, promoOut](nil, wf.FailBlocked, "the tree dump is gone")},
		"failed twice": {wftest.Fail[LocalPromoReview, promoOut](nil, wf.FailTransient, "crashed"), wftest.Fail[LocalPromoReview, promoOut](nil, wf.FailTransient, "crashed")},
	} {
		t.Run(name, func(t *testing.T) {
			w := localPromotionWorld()
			tr := runLocalDesign(t, w, append(localDesignSteps()[:3], fails...)...)
			if tr.Terminal() != "LocalDesignComplete" || !slices.Contains(tr.Route(), "design-local-s1/LocalPromoReviewSpent") || slices.Contains(tr.Route(), "design-local-s1/LocalPromote") {
				t.Fatalf("terminal %q, want the level complete through LocalPromoReviewSpent with nothing promoted: %v", tr.Terminal(), tr.Route())
			}
			entries := gateLedgerEntries(w)
			if len(entries) != 1 || !strings.Contains(entries[0], "- [gap] LocalPromoReview could not act: ") || !strings.Contains(entries[0], "none was promoted") {
				t.Errorf("gate ledger entries %q, want one gap naming the step", entries)
			}
			for _, e := range appliedKeys(w, "gate-ledger/") {
				if !slices.Contains(argvOf(e), "/records/child-promotion-ledger.md") {
					t.Errorf("the gap went to %v, want the level's promotion ledger", argvOf(e))
				}
			}
		})
	}
}

// The root sets an unfinished level aside in an autonomous run: the level is
// excluded from the run's descent, the gap is recorded, and the descent goes
// on. An attended run stops.
func TestUnfinishedLocalLevelIsSetAside(t *testing.T) {
	type LocalBrainstorm struct{}
	crashed := wftest.Fail[LocalBrainstorm, brainstormOut](nil, wf.FailTransient, "crashed")
	run := func(o Options, pre ...wftest.Step) (*wftest.Trace, *wftest.World) {
		w := designWorld(bd.Issue{ID: "e1.1", Parent: "e1", Type: "epic", Status: bd.Open, Labels: []string{"sp:e1", "sp:needs-design"}}, bd.Issue{ID: "l1"})
		selected := true
		gateOnRead(w, func(d wf.ObservationDesc) (json.RawMessage, bool) {
			if argv, _ := json.Marshal(d.Args["argv"]); d.Adapter == "shell" && strings.Contains(string(argv), `"local-cursor"`) {
				out := "next: none · depth: 1 · count: 0 · tripwire: none\n"
				if selected {
					out = "next: e1.1 · depth: 1 · count: 1 · tripwire: none\n" + `[{"id":"e1.1","description":"child goal"}]`
				}
				b, _ := json.Marshal(shell.Result{Stdout: out})
				return b, true
			}
			return designScriptReads(d)
		})
		wftest.OnApply(w, func(e wf.ExternalEffect) {
			if strings.HasPrefix(fmt.Sprint(e.Key), "cursor-exclude/") {
				selected = false
			}
		})
		steps := append(append(designThroughCoverage()[:4], pre...), crashed, crashed)
		return runDesign(t, o, w, steps...), w
	}
	tr, w := run(Options{Autonomous: true})
	route := tr.Route()
	spent := slices.Index(route, "super-design/DescendSpent")
	if tr.Terminal() == "DesignStopped" || spent < 0 || spent+1 >= len(route) || route[spent+1] != "super-design/DescendCursor" || visitsOf(tr, "Descend") != 1 {
		t.Fatalf("terminal %q, want the level set aside at DescendSpent and the cursor read again: %v", tr.Terminal(), route)
	}
	if ex := appliedKeys(w, "cursor-exclude/"); len(ex) != 1 || fmt.Sprint(ex[0].Key) != "cursor-exclude/e1.1" {
		t.Errorf("exclusions %v, want e1.1 excluded once", ex)
	}
	entries := gateLedgerEntries(w)
	if len(entries) != 1 || !strings.Contains(entries[0], "- [gap] Descend could not act: ") || !strings.Contains(entries[0], "e1.1 has no finished local design") {
		t.Errorf("gate ledger entries %q, want one gap naming the level", entries)
	}
	if tr, w := run(Options{}, wftest.AnswerAt("TopSplit", string(splitApply))); tr.Terminal() != "DesignStopped" || len(gateLedgerEntries(w)) != 0 {
		t.Errorf("attended: terminal %q with %d entries, want the stop and no gap: %v", tr.Terminal(), len(gateLedgerEntries(w)), tr.Route())
	}
}
