package superauto

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

// openSuiteIntent is the seq of state's suite effect intent that has neither
// a result nor a settlement, or 0.
func openSuiteIntent(recs []wf.JournalRecord, state string) int64 {
	closed := map[int64]bool{}
	var open int64
	for _, r := range recs {
		switch r.Kind {
		case wf.JournalEffectResult:
			var d wf.EffectResultData
			if json.Unmarshal(r.Data, &d) == nil {
				closed[d.Intent] = true
			}
		case wf.JournalEffectSettled:
			var d wf.EffectSettledData
			if json.Unmarshal(r.Data, &d) == nil {
				closed[d.Intent] = true
			}
		}
	}
	for _, r := range recs {
		var d wf.EffectIntentData
		if r.Kind == wf.JournalEffectIntent && r.State == state && json.Unmarshal(r.Data, &d) == nil &&
			strings.HasPrefix(d.Effect.Key, "suite/") && !closed[r.Seq] {
			open = r.Seq
		}
	}
	return open
}

// G4 (escalation-and-recovery): Finish's suite is a keyed, idempotent
// detached command. Settled not applied (it never ran, or ran with no result)
// it is issued again once with nothing spent, whether or not the state has a
// retry left; the second not-applied settlement is Blocked and takes
// VerifyTests' Blocked route. Finish then ends stalled with the suite not
// verified: the run reaches its end with an outcome, never a bare halt.
func TestFinishNotAppliedSuiteReissuedOnceThenBlocked(t *testing.T) {
	t.Parallel()
	assetsRoot := skillsRootDir(t)
	params := finishParams(t)
	w := finishWorld(assetsRoot)
	d := finishHarness(false)
	j, reg := wf.MemJournal(), wf.NewAdapters()
	if err := reg.Register(w); err != nil {
		t.Fatal(err)
	}
	runDir, fr := t.TempDir(), wftest.NewFakeRunner()
	e := wf.NewEngine(j, reg, wf.EngineOptions{Workspace: absoluteTestPath(t, "."), Assets: assetsRoot, Defs: []*wf.Def{d}, EffectRunner: fr,
		RunDir: func(wf.RunID) string { return runDir }, Clock: func() time.Time { return time.Date(2026, 11, 13, 12, 0, 0, 0, time.UTC) }})
	run, err := e.Run(d, params, nil)
	if err != nil {
		t.Fatal(err)
	}
	records := func() []wf.JournalRecord {
		unlock, err := j.Lock(run)
		if err != nil {
			t.Fatal(err)
		}
		defer unlock()
		recs, err := j.Records(run)
		if err != nil {
			t.Fatal(err)
		}
		return recs
	}
	settleOpen := func(what string) {
		t.Helper()
		if _, err := e.Next(run, ""); err != nil {
			t.Fatal(err)
		}
		seq := openSuiteIntent(records(), "VerifyTests")
		if seq == 0 {
			t.Fatalf("%s: no open suite intent", what)
		}
		if err := e.(*wf.Engine).SettleAs(run, seq, false, nil, "suite did not run: no output", wf.Operator{Name: "test", Reason: "scripted world", Harness: "generic"}); err != nil {
			t.Fatalf("%s: settle %d --not-applied: %v", what, seq, err)
		}
	}
	settleOpen("first launch")
	settleOpen("the re-issue")

	if n := len(fr.Started()); n != 2 {
		t.Errorf("%d suite launches, want 2: the first and its one free re-issue", n)
	}
	var settled []wf.EffectSettledData
	var route []string
	for _, r := range records() {
		switch r.Kind {
		case wf.JournalEffectSettled:
			var s wf.EffectSettledData
			if err := json.Unmarshal(r.Data, &s); err != nil {
				t.Fatal(err)
			}
			settled = append(settled, s)
		case wf.JournalTransition:
			route = append(route, r.State)
		}
	}
	if len(settled) != 2 || !settled[0].Reissued || settled[0].Refused == nil || settled[0].Refused.Spent {
		t.Fatalf("settlements %+v: want a free re-issue first", settled)
	}
	if s := settled[1]; s.Reissued || s.Refused == nil || s.Refused.Spent || s.Refused.Halt || s.Refused.Plan == nil {
		t.Fatalf("second settlement %+v: want the Blocked route, nothing spent and no halt", s)
	}
	if steps := settled[1].Refused.Plan.Steps; len(steps) == 0 || steps[0].Label != "suite blocked: not verified" || steps[0].To != "StallStatus" {
		t.Errorf("Blocked plan %+v, want VerifyTests' Blocked route to StallStatus", settled[1].Refused.Plan)
	}
	st, err := e.Status(run)
	if err != nil {
		t.Fatal(err)
	}
	if st.Phase != wf.RunEnded || st.Terminal != "finishHStalled" || !slices.Contains(route, "StallStatus") {
		t.Fatalf("status %s terminal %q route %v: want Finish ended stalled through StallStatus", st.Phase, st.Terminal, route)
	}
	// The stall records the suite as not verified in run.md (report-status --stalled finish).
	stalled := false
	for _, a := range wftest.Applied(w) {
		argv := argvString(a)
		stalled = stalled || (strings.Contains(argv, "report-status") && strings.Contains(argv, "--stalled finish"))
	}
	if !stalled {
		t.Error("no report-status --stalled finish ran: the stall is not recorded")
	}
}

// G4 for Code's standalone suite: the keyed, idempotent StandaloneSuite
// settled not applied is issued again once with nothing spent; the second
// not-applied settlement is Blocked and takes the state's Blocked route to the
// blocked snapshot. Code ends CodeBlocked with the suite not run, and the
// super-code run ends with that outcome (its Blocked hand-back), never a bare
// halt.
func TestStandaloneNotAppliedSuiteReissuedOnceThenBlocked(t *testing.T) {
	t.Parallel()
	w, params, assetsRoot := standaloneWorld(t, "")
	d := SuperCode()
	j, reg := wf.MemJournal(), wf.NewAdapters()
	if err := reg.Register(w); err != nil {
		t.Fatal(err)
	}
	runDir, fr := t.TempDir(), wftest.NewFakeRunner()
	e := wf.NewEngine(j, reg, wf.EngineOptions{Workspace: absoluteTestPath(t, "."), Assets: assetsRoot, Defs: []*wf.Def{d}, EffectRunner: fr,
		RunDir: func(wf.RunID) string { return runDir }, Clock: func() time.Time { return time.Date(2026, 11, 13, 12, 0, 0, 0, time.UTC) }})
	run, err := e.Run(d, params, nil)
	if err != nil {
		t.Fatal(err)
	}
	records := func() []wf.JournalRecord {
		unlock, err := j.Lock(run)
		if err != nil {
			t.Fatal(err)
		}
		defer unlock()
		recs, err := j.Records(run)
		if err != nil {
			t.Fatal(err)
		}
		return recs
	}
	settleOpen := func(what string) {
		t.Helper()
		if _, err := e.Next(run, ""); err != nil {
			t.Fatal(err)
		}
		seq := openSuiteIntent(records(), "StandaloneSuite")
		if seq == 0 {
			t.Fatalf("%s: no open standalone suite intent", what)
		}
		if err := e.(*wf.Engine).SettleAs(run, seq, false, nil, "suite did not run: no output", wf.Operator{Name: "test", Reason: "scripted world", Harness: "generic"}); err != nil {
			t.Fatalf("%s: settle %d --not-applied: %v", what, seq, err)
		}
	}
	settleOpen("first launch")
	settleOpen("the re-issue")
	if _, err := e.Next(run, ""); err != nil {
		t.Fatal(err)
	}

	if n := len(fr.Started()); n != 2 {
		t.Errorf("%d suite launches, want 2: the first and its one free re-issue", n)
	}
	var settled []wf.EffectSettledData
	var route []string
	var result *CodeResult
	for _, r := range records() {
		switch r.Kind {
		case wf.JournalEffectSettled:
			var s wf.EffectSettledData
			if err := json.Unmarshal(r.Data, &s); err != nil {
				t.Fatal(err)
			}
			settled = append(settled, s)
		case wf.JournalTransition:
			route = append(route, r.State)
		case wf.JournalChildSettled:
			var child wf.ChildSettledData
			if err := json.Unmarshal(r.Data, &child); err != nil {
				t.Fatal(err)
			}
			var res CodeResult
			if wf.DecodeRunValue(records(), runDir, child.Result, &res) == nil && res.EpicID == "E1" {
				result = &res
			}
		}
	}
	if len(settled) != 2 || !settled[0].Reissued || settled[0].Refused == nil || settled[0].Refused.Spent {
		t.Fatalf("settlements %+v: want a free re-issue first", settled)
	}
	if s := settled[1]; s.Reissued || s.Refused == nil || s.Refused.Spent || s.Refused.Halt || s.Refused.Plan == nil {
		t.Fatalf("second settlement %+v: want the Blocked route, nothing spent and no halt", s)
	}
	if steps := settled[1].Refused.Plan.Steps; len(steps) == 0 || steps[0].Label != "standalone suite blocked: not measured" || steps[0].To != "BlockedSnapshot" {
		t.Errorf("Blocked plan %+v, want StandaloneSuite's Blocked route to BlockedSnapshot", settled[1].Refused.Plan)
	}
	st, err := e.Status(run)
	if err != nil {
		t.Fatal(err)
	}
	if st.Phase != wf.RunEnded || st.Terminal != "Blocked" || !slices.Contains(route, "BlockedSnapshot") || slices.Contains(route, "FinalRev") {
		t.Fatalf("status %s terminal %q route %v: want the run ended Blocked through BlockedSnapshot, no final review", st.Phase, st.Terminal, route)
	}
	// The suite is listed as not run: no measurement, no review.
	if result == nil || result.Outcome != CodeBlockedOutcome || result.Sweep != "not-run" || result.Measurement != nil || result.ReviewVerdict != "not-run" {
		t.Fatalf("Code result %+v: want CodeBlocked with the suite not run", result)
	}
}
