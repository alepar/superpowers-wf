package superauto

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

const site2Spec = "# Spec\n\n## Goal\n\ngoal text\n\n## Data\n\ndata text\n"

// site2World is redesignWorld with an in-memory findings.json and a given spec
// diff (the amend's lastGood..HEAD).
func site2World(t *testing.T, l *Ledger, diff string) *wftest.World {
	return site2WorldDiff(t, l, func() string { return diff })
}

// site2WorldDiff is site2World whose spec diff is read from diff on each read.
func site2WorldDiff(t *testing.T, l *Ledger, diff func() string) *wftest.World {
	w := redesignWorld()
	created := false
	gateOnRead(w, func(d wf.ObservationDesc) (json.RawMessage, bool) {
		if d.Adapter == "bd" && d.Op == "list" && strings.HasPrefix(d.Args["label"].(string), "sp:redesign-") && !created {
			return json.RawMessage(`[]`), true
		}
		if d.Adapter == "shell" && d.Op == "run" {
			argv, _ := json.Marshal(d.Args["argv"])
			switch {
			case strings.Contains(string(argv), `"findings"`):
				out, _ := json.Marshal(shell.Result{Stdout: l.Render()})
				return out, true
			case strings.Contains(string(argv), `"amend-diff"`):
				out, _ := json.Marshal(shell.Result{Stdout: diff()})
				return out, true
			case strings.Contains(string(argv), `"spec"`):
				out, _ := json.Marshal(shell.Result{Stdout: site2Spec})
				return out, true
			}
		}
		return redesignLedgerReads(d)
	})
	wftest.OnApply(w, func(e wf.ExternalEffect) {
		if e.Op == "create" {
			created = true
		}
		if a := argvOf(e); e.Adapter == "shell" && len(a) > 4 && a[3] == "coverage-file" && strings.HasSuffix(a[4], "/"+FindingsPath) {
			b, _ := base64.StdEncoding.DecodeString(e.Args["stdin"].(string))
			got, err := Parse(string(b))
			if err != nil {
				t.Errorf("ledger write: %v", err)
				return
			}
			*l = got
		}
	})
	return w
}

func claimedDraft(lastGood string, claimed ...string) wftest.Step {
	return wftest.SubmitAt("Started", AmendDraft{Status: AmendWritten, LastGood: lastGood, Claimed: claimed,
		Amend: AmendRecord{Loop: LoopDesign, Cycle: 1}})
}

// Spec Tests II termination: an Amend Mode designer that commits nothing is
// routed back only while an amend round is left under the cycle's cap (3 +
// cycle); then the entry is escalated cap reached, and its claims never reach
// applied. The harness cycle (round 2, cycle 1) leaves room for one.
func TestSiteTwoNoOpAmendTerminatesAtTheBudget(t *testing.T) {
	for _, base := range []int{0, 2} {
		t.Run(fmt.Sprintf("carried rounds %d", base), func(t *testing.T) { siteTwoBudget(t, base) })
	}
}

// siteTwoBudget is the budget case for a caller whose numbering starts after
// base carried design rounds (spw-666): the successor's route-back budget is
// its own, the same one route-back an unshifted run gets.
func siteTwoBudget(t *testing.T, base int) {
	redesignHarnessBase = base
	defer func() { redesignHarnessBase = 0 }()
	f := roastIn("§ Goal", "the goal omits rollback", "Should-fix")
	l := NewLedger().Merge(SourceDesignRoast, 1, []Finding{f})
	w := site2World(t, &l, "")
	steps := []wftest.Step{}
	for range 2 { // the first attempt and one route-back
		steps = append(steps, claimedDraft("last-good", f.ID))
	}
	tr := runRedesign(t, w, planOut(t, BeadPlan{}), append(steps, wftest.AnswerAt("FindingDecision", string(findingKeepAndFile)))...)
	if tr.Terminal() != "RedesignApplied" {
		t.Fatalf("terminal %q; route %v", tr.Terminal(), tr.Route())
	}
	if n := routeVisits(tr, "redesign-cycle/AmendRoast"); n != 0 {
		t.Errorf("a no-op amend ran %d amend roasts", n)
	}
	e := mustEntry(t, l, f.ID)
	if e.Status != StatusEscalated || e.Reason != "cap reached" || Attempts(e, "amend-design-1") != 1 || slices.ContainsFunc(e.History, func(ev LedgerEvent) bool { return ev.Event == EventApplied }) {
		t.Errorf("entry %+v", e)
	}
}

// A claimed entry whose section the amend did not touch is in the amend
// roast's Delta; a claim that a judging round then leaves unconfirmed settles
// applied.
func TestSiteTwoClaimedUntouchedSectionIsJudged(t *testing.T) {
	f := roastIn("§ Goal", "the goal omits rollback", "Should-fix")
	l := NewLedger().Merge(SourceDesignRoast, 1, []Finding{f})
	diff := diffOf(strings.Replace(site2Spec, "data text", "old data", 1), site2Spec) // only Data changed
	w := site2World(t, &l, diff)
	tr := runRedesign(t, w, planOut(t, BeadPlan{}), claimedDraft("last-good", f.ID), roastRound(Converged, 0, "r.md"))
	var in RoastInput
	for _, j := range tr.Journal() {
		if j.Kind == wf.JournalChildSpawned && j.State == "AmendRoast" {
			var spawn struct {
				Input RoastInput `json:"input"`
			}
			_ = json.Unmarshal(j.Data, &spawn)
			in = spawn.Input
		}
	}
	if !slices.Equal(in.Delta, []string{"Goal", "Data"}) {
		t.Errorf("amend roast Delta %v, want the changed Data and the claimed Goal", in.Delta)
	}
	// The fake roast wrote no mark: with no judging round after the claim the
	// entry stays open and routes back to the designer.
	if e := mustEntry(t, l, f.ID); e.Status != StatusOpen || Attempts(e, "amend-design-1") != 1 {
		t.Errorf("entry %+v", e)
	}
	if routeVisits(tr, "redesign-cycle/Started") != 2 {
		t.Errorf("no route-back to the designer: %v", tr.Route())
	}
}

// A rejected amend whose specs are restored claims nothing: the claims are
// written only after the specs commit.
func TestSiteTwoRestoredAmendLeavesEntriesOpen(t *testing.T) {
	f := roastIn("§ Goal", "the goal omits rollback", "Should-fix")
	l := NewLedger().Merge(SourceDesignRoast, 1, []Finding{f})
	w := site2World(t, &l, "")
	wftest.Exit(w, int(AmendRejected), "bash", "-c", amendCheckSpecsScript)
	tr := runRedesign(t, w, planOut(t, BeadPlan{}), claimedDraft("last-good", f.ID), claimedDraft("last-good", f.ID))
	if tr.Terminal() != "RedesignAborted" {
		t.Fatalf("terminal %q; route %v", tr.Terminal(), tr.Route())
	}
	if e := mustEntry(t, l, f.ID); e.Status != StatusOpen || slices.ContainsFunc(e.History, func(ev LedgerEvent) bool { return ev.Event == EventClaimed }) {
		t.Errorf("entry %+v", e)
	}
}

// A route-back attempt that produces no amend goes back to the exit; it never
// aborts the cycle past the first attempt's commit.
func TestAmendRouteBackNoAmendReturnsToTheExit(t *testing.T) {
	f := roastIn("§ Goal", "the goal omits rollback", "Should-fix")
	l := NewLedger().Merge(SourceDesignRoast, 1, []Finding{f})
	w := site2World(t, &l, "")
	// The route-back's designer records no lastGood: the attempt gives up.
	steps := append([]wftest.Step{claimedDraft("last-good", f.ID)}, exhaust(1, claimedDraft(""))...)
	tr := runRedesign(t, w, planOut(t, BeadPlan{}), append(steps, wftest.AnswerAt("FindingDecision", string(findingKeepAndFile)))...)
	if tr.Terminal() != "RedesignApplied" {
		t.Fatalf("terminal %q; route %v", tr.Terminal(), tr.Route())
	}
	if n := routeVisits(tr, "redesign-cycle/AmendGiveUp"); n != 1 {
		t.Errorf("AmendGiveUp entered %d times, want 1", n)
	}
}

// Site-2 landing (spec I2 condition 1): a claimed entry lands when its anchor,
// or a key's location, resolves to a changed section; one that resolves to no
// heading lands on any change; an unclaimed entry never does.
func TestAmendLanded(t *testing.T) {
	goal, data, loose, other := roastIn("§ Goal", "g", "Should-fix"), roastIn("§ Data", "d", "Should-fix"), roastIn("R7", "r", "Should-fix"), roastIn("§ Goal", "o", "Should-fix")
	l := NewLedger().Merge(SourceDesignRoast, 1, []Finding{goal, data, loose, other})
	got := amendLanded(l, []string{goal.ID, data.ID, loose.ID}, site2Spec, []string{"Data"})
	if !slices.Equal(got, []string{data.ID, loose.ID}) {
		t.Errorf("landed %v, want Data's and the unresolvable one", got)
	}
	if got := amendLanded(l, []string{loose.ID}, site2Spec, nil); len(got) != 0 {
		t.Errorf("landed on no change: %v", got)
	}
}

// Review B1: a route-back's amend roast is one more design round. The cycle
// routes back only while a round is left under its cap (3 + cycle; the
// harness starts at round 2, cycle 1, so one), reports every amend roast it
// ran in AmendRounds, and then escalates what is still open.
func TestSiteTwoCountsItsAmendRounds(t *testing.T) {
	f := roastIn("§ Goal", "the goal omits rollback", "Should-fix")
	l := NewLedger().Merge(SourceDesignRoast, 1, []Finding{f})
	diff := diffOf(strings.Replace(site2Spec, "goal text", "old goal", 1), site2Spec)
	w := site2World(t, &l, diff)
	tr := runRedesign(t, w, planOut(t, BeadPlan{}),
		claimedDraft("last-good", f.ID), roastRound(NotConverged, 1, "r1.md"),
		claimedDraft("last-good-2", f.ID), roastRound(NotConverged, 1, "r2.md"),
		wftest.AnswerAt("FindingDecision", string(findingKeepAndFile)))
	if tr.Terminal() != "RedesignApplied" {
		t.Fatalf("terminal %q; route %v", tr.Terminal(), tr.Route())
	}
	var res RedesignResult
	for _, j := range tr.Journal() {
		if j.Kind == wf.JournalChildSettled && j.State == "redesignRun" {
			var settled struct {
				Result RedesignResult `json:"Result"`
			}
			_ = json.Unmarshal(j.Data, &settled)
			res = settled.Result
		}
	}
	if res.AmendRounds != 2 {
		t.Errorf("AmendRounds %d, want 2 (the first attempt's roast and the route-back's)", res.AmendRounds)
	}
	var iters []int
	for _, j := range tr.Journal() {
		if j.Kind == wf.JournalChildSpawned && j.State == "AmendRoast" {
			var spawn struct {
				Input RoastInput `json:"input"`
			}
			_ = json.Unmarshal(j.Data, &spawn)
			iters = append(iters, spawn.Input.Iteration)
		}
	}
	if !slices.Equal(iters, []int{3, 4}) {
		t.Errorf("amend roast iterations %v, want [3 4]", iters)
	}
	if e := mustEntry(t, l, f.ID); e.Status != StatusEscalated || e.Reason != "cap reached" {
		t.Errorf("entry %+v", e)
	}
}
