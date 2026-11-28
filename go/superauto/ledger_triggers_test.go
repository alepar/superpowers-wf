package superauto

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

// ledgerTriggersAnswer answers the read of a findings ledger's `triggers:`
// line with res.
func ledgerTriggersAnswer(d wf.ObservationDesc, res shell.Result) (json.RawMessage, bool) {
	if argv, _ := json.Marshal(d.Args["argv"]); d.Adapter != "shell" || !strings.Contains(string(argv), `"ledger-triggers"`) {
		return nil, false
	}
	out, _ := json.Marshal(res)
	return out, true
}

// Cross-review finding 2. The mechanical triggers are findings-ledger's, so
// the thrash test (recurrence with no progress) reads them from the ledger's
// own `triggers:` line. The seat's `triggers` list decides nothing: a seat
// that claims both against a ledger showing none does not end the loop, and
// a seat that lists none against a ledger showing both does not hide a
// thrash.
var ledgerTriggerCases = []struct {
	name   string
	seat   []StepBackTrigger
	ledger string
	thrash bool
}{
	{"seat claims both, ledger shows none", []StepBackTrigger{"no-progress", "recurrence"}, "triggers: none", false},
	{"seat claims none, ledger shows both", []StepBackTrigger{}, "triggers: recurrence(regressedB=1, returned=2), no-progress(r1 Blocking keys all re-confirmed in r2: 1)", true},
}

func thrashEdgeTaken(tr *wftest.Trace, state string) bool {
	for _, r := range tr.Journal() {
		if r.Kind == wf.JournalAccepted && strings.HasSuffix(r.State, state) && strings.Contains(string(r.Data), `"Label":"thrash`) {
			return true
		}
	}
	return false
}

func TestDesignThrashReadsTheLedgerTriggers(t *testing.T) {
	t.Parallel()
	for _, tc := range ledgerTriggerCases {
		t.Run(tc.name, func(t *testing.T) {
			w := designWorld(bd.Issue{ID: "l1"})
			gateOnRead(w, func(d wf.ObservationDesc) (json.RawMessage, bool) {
				if out, ok := ledgerTriggersAnswer(d, shell.Result{Stdout: tc.ledger + "\n"}); ok {
					return out, true
				}
				return designScriptReads(d)
			})
			local := stepBackLocal()
			local.Triggers = tc.seat
			steps := append(designThroughCoverage(), roastRound(NotConverged, 1, "/records/demo-roast-design-1.md"), wftest.SubmitAt("Step1", local))
			tr := runDesignAt(t, realStepBackRoot(t), Options{Autonomous: true}, w, nil, steps...)
			if visitsOf(tr, "StepBranch") != 1 {
				t.Fatalf("StepBranch not reached once: %v", tr.Route())
			}
			if got := thrashEdgeTaken(tr, "StepBranch"); got != tc.thrash {
				t.Errorf("thrash exit taken = %v, want %v (seat %v, ledger %q); route %v", got, tc.thrash, tc.seat, tc.ledger, tr.Route())
			}
			if got := visitsOf(tr, "DesignFixItems") == 1; got == tc.thrash {
				t.Errorf("the local fix round entered = %v, want %v; route %v", got, !tc.thrash, tr.Route())
			}
		})
	}
}

func TestCodeThrashReadsTheLedgerTriggers(t *testing.T) {
	t.Parallel()
	for _, tc := range ledgerTriggerCases {
		t.Run(tc.name, func(t *testing.T) {
			rf := roastFinding("Blocking", "a.go:1")
			f := roastIn(rf.Location, rf.Claim, "Blocking")
			ledger := NewLedger().Merge(SourceCodeRoast, 1, []Finding{f}).Render()
			r := newTopRunRealStepBack(t)
			codeLedgerWorld(t, r, &ledger)
			findings := rInvalidReads.get(r.world)
			rInvalidReads.set(r.world, func(d wf.ObservationDesc) (json.RawMessage, bool) {
				if out, ok := ledgerTriggersAnswer(d, shell.Result{Stdout: tc.ledger + "\n"}); ok {
					return out, true
				}
				return findings(d)
			})
			codeRoundsNeverConverge(r, 2, rf)
			local := stepBackLocal()
			local.Triggers = tc.seat
			tr := r.run(t, Options{Autonomous: true}, designDone(), codeDrained(),
				roastRound(NotConverged, 1, "/records/demo-roast-pr-1.md"), wftest.SubmitAt("StepBackAgent", local))
			if routeVisits(tr, "CapThrashTest") != 1 {
				t.Fatalf("CapThrashTest not reached once: %v", tr.Route())
			}
			if got := thrashEdgeTaken(tr, "CapThrashTest"); got != tc.thrash {
				t.Errorf("thrash exit taken = %v, want %v (seat %v, ledger %q); route %v", got, tc.thrash, tc.seat, tc.ledger, tr.Route())
			}
			if got := routeVisits(tr, "ScopeAgent") == 1; got == tc.thrash {
				t.Errorf("the local fix round entered = %v, want %v; route %v", got, !tc.thrash, tr.Route())
			}
		})
	}
}

// Adoption: a run journaled before StepTriggers existed went from StepLedger
// straight to Step1. Its journal (a real run cut at that transition, under an
// older definition hash) folds onto the current definition and goes on: the
// step-back is issued and answered, and the branch decides. The round's
// triggers were never read, so the breach test has none to act on for that
// one round, whatever the seat lists; the next round reads its own.
func TestRunJournaledBeforeStepTriggersAdopts(t *testing.T) {
	t.Parallel()
	w := designWorld(bd.Issue{ID: "l1"})
	gateOnRead(w, func(d wf.ObservationDesc) (json.RawMessage, bool) {
		if out, ok := ledgerTriggersAnswer(d, shell.Result{Stdout: "triggers: none\n"}); ok {
			return out, true
		}
		return designScriptReads(d)
	})
	root := realStepBackRoot(t)
	tr := runDesignAt(t, root, Options{Autonomous: true}, w, nil,
		append(designThroughCoverage(), roastRound(NotConverged, 1, "/records/demo-roast-design-1.md"))...)
	if visitsOf(tr, "StepTriggers") != 1 || visitsOf(tr, "Step1") != 1 || tr.Terminal() != "" {
		t.Fatalf("the recorded run did not wait at round 1's step-back: %v", tr.Route())
	}
	// The older journal: StepLedger's edge led to Step1, and nothing after it
	// was journaled yet.
	var old []wf.JournalRecord
	cut := false
	for _, r := range tr.Journal() {
		r.DefHash = "sha256:before-step-triggers"
		if strings.HasSuffix(r.State, "StepLedger") {
			r.Data = json.RawMessage(strings.ReplaceAll(string(r.Data), `"To":"StepTriggers"`, `"To":"Step1"`))
		}
		if r.Kind == wf.JournalRunStarted {
			// The recorded shape had no such state.
			var data map[string]json.RawMessage
			var shape map[string]json.RawMessage
			if json.Unmarshal(r.Data, &data) != nil || json.Unmarshal(data["Shape"], &shape) != nil {
				t.Fatal("run_started carries no shape")
			}
			n := len(shape)
			for k := range shape {
				if strings.HasSuffix(k, "/StepTriggers") {
					delete(shape, k)
				}
			}
			if len(shape) == n {
				t.Fatal("the recorded shape names no StepTriggers state")
			}
			data["Shape"], _ = json.Marshal(shape)
			// Engines from v0.4.6 also record each state's identity.
			var ids map[string]string
			if raw, ok := data["StateIDs"]; ok && json.Unmarshal(raw, &ids) == nil {
				for k := range ids {
					if strings.HasSuffix(k, "/StepTriggers") || k == "StepTriggers" {
						delete(ids, k)
					}
				}
				data["StateIDs"], _ = json.Marshal(ids)
			}
			r.Data, _ = json.Marshal(data)
		}
		old = append(old, r)
		if r.Kind == wf.JournalTransition && strings.HasSuffix(r.State, "StepLedger") {
			cut = true
			break
		}
	}
	if !cut {
		t.Fatal("no StepLedger transition in the recorded journal")
	}
	for _, r := range old {
		if d := string(r.Data); strings.Contains(d, `/StepTriggers"`) || strings.Contains(d, `"StepTriggers"`) {
			t.Fatalf("the older journal still names the StepTriggers state: %s %s", r.Kind, r.State)
		}
	}
	j := wf.MemJournal()
	run := old[0].Run
	unlock, err := j.Lock(run)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range old {
		if err := j.Append(r); err != nil {
			t.Fatal(err)
		}
	}
	unlock()
	reg := wf.NewAdapters()
	if err := reg.Register(w); err != nil {
		t.Fatal(err)
	}
	e := wf.NewEngine(j, reg, wf.EngineOptions{Workspace: absoluteTestPath(t, "."), Assets: root, Defs: []*wf.Def{designHarness("")}, Adopt: true, RunDir: func(wf.RunID) string { return t.TempDir() }})
	answered, reachedFix := false, false
	for step := 0; step < 20 && !reachedFix; step++ {
		ins, err := e.Next(run, "")
		if err != nil {
			t.Fatalf("next: %v", err)
		}
		if len(ins) == 0 {
			t.Fatal("nothing to do")
		}
		for _, in := range ins {
			switch {
			case strings.HasSuffix(in.State, "Step1"):
				// A seat of the older prompt copied the mechanical names.
				local := stepBackLocal()
				local.Triggers = []StepBackTrigger{"no-progress", "recurrence"}
				b, _ := json.Marshal(local)
				if _, err := e.Submit(run, wf.Submission{Token: in.Token, Child: in.Child, Output: b}); err != nil {
					t.Fatalf("submit Step1: %v", err)
				}
				answered = true
			case strings.HasSuffix(in.State, "FixPropose"):
				reachedFix = true
			default:
				t.Fatalf("unexpected instruction %s %s", in.Kind, in.State)
			}
		}
	}
	if !answered || !reachedFix {
		t.Fatalf("the adopted run did not answer its step-back and reach the fix round (answered %v, fix %v)", answered, reachedFix)
	}
	unlock, err = j.Lock(run)
	if err != nil {
		t.Fatal(err)
	}
	recs, err := j.Records(run)
	unlock()
	if err != nil {
		t.Fatal(err)
	}
	adopted := false
	for _, r := range recs[len(old):] {
		switch {
		case r.Kind == wf.JournalMigrated:
			adopted = true
		case strings.HasSuffix(r.State, "StepTriggers"):
			t.Errorf("the adopted round visited StepTriggers: %s", r.Kind)
		case r.Kind == wf.JournalAccepted && strings.HasSuffix(r.State, "StepBranch") && strings.Contains(string(r.Data), `"Label":"thrash`):
			t.Errorf("the adopted round took the thrash exit on the seat's list")
		}
	}
	if !adopted {
		t.Error("the run was not adopted")
	}
}

// A ledger whose `triggers:` line cannot be read is never read as "no
// triggers" on an ordinary edge. The design loop stops, as its other ledger
// reads do. The code loop degrades as its ledger rebuild does: the step-back
// runs without the triggers, on a journaled edge of its own.
func TestUnreadableLedgerTriggersTakeTheirOwnEdge(t *testing.T) {
	t.Parallel()
	unreadable := shell.Result{Exit: 2, Stderr: "grep: /records/findings-ledger.md: No such file or directory"}
	edgeTaken := func(tr *wftest.Trace, label string) bool {
		for _, r := range tr.Journal() {
			if strings.HasSuffix(r.State, "StepTriggers") && strings.Contains(string(r.Data), label) {
				return true
			}
		}
		return false
	}
	t.Run("design: stops", func(t *testing.T) {
		w := designWorld(bd.Issue{ID: "l1"})
		gateOnRead(w, func(d wf.ObservationDesc) (json.RawMessage, bool) {
			if out, ok := ledgerTriggersAnswer(d, unreadable); ok {
				return out, true
			}
			return designScriptReads(d)
		})
		tr := runDesignAt(t, realStepBackRoot(t), Options{Autonomous: true}, w, nil,
			append(designThroughCoverage(), roastRound(NotConverged, 1, "/records/demo-roast-design-1.md"), wftest.Resume())...)
		if !edgeTaken(tr, "StepTriggers failed x1: ledger triggers unreadable") || visitsOf(tr, "Step1") != 0 || tr.Terminal() != "DesignStopped" {
			t.Errorf("terminal %q, want the stop on the unreadable edge with no step-back; route %v", tr.Terminal(), tr.Route())
		}
	})
	t.Run("code: step-back without them", func(t *testing.T) {
		rf := roastFinding("Blocking", "a.go:1")
		f := roastIn(rf.Location, rf.Claim, "Blocking")
		ledger := NewLedger().Merge(SourceCodeRoast, 1, []Finding{f}).Render()
		r := newTopRunRealStepBack(t)
		codeLedgerWorld(t, r, &ledger)
		findings := rInvalidReads.get(r.world)
		rInvalidReads.set(r.world, func(d wf.ObservationDesc) (json.RawMessage, bool) {
			if out, ok := ledgerTriggersAnswer(d, unreadable); ok {
				return out, true
			}
			return findings(d)
		})
		codeRoundsNeverConverge(r, 2, rf)
		tr := r.run(t, Options{Autonomous: true}, designDone(), codeDrained(),
			roastRound(NotConverged, 1, "/records/demo-roast-pr-1.md"), wftest.SubmitAt("StepBackAgent", stepBackLocal()))
		if !edgeTaken(tr, "ledger triggers unreadable: step-back without them") {
			t.Errorf("the unreadable edge was not taken; route %v", tr.Route())
		}
		if routeVisits(tr, "ScopeAgent") != 1 || thrashEdgeTaken(tr, "CapThrashTest") {
			t.Errorf("the round did not go on to its local fix; route %v", tr.Route())
		}
	})
}

func TestCodeLedgerThrashSurvivesBlockedStepBack(t *testing.T) {
	t.Parallel()
	type StepBackAgent struct{}
	rf := roastFinding("Blocking", "a.go:1")
	ledger := NewLedger().Merge(SourceCodeRoast, 1, []Finding{roastIn(rf.Location, rf.Claim, "Blocking")}).Render()
	r := newTopRunRealStepBack(t)
	codeLedgerWorld(t, r, &ledger)
	findings := rInvalidReads.get(r.world)
	rInvalidReads.set(r.world, func(d wf.ObservationDesc) (json.RawMessage, bool) {
		triggers := "triggers: recurrence(regressedB=1, returned=2), no-progress(r1 Blocking keys all re-confirmed in r2: 1)\n"
		if out, ok := ledgerTriggersAnswer(d, shell.Result{Stdout: triggers}); ok {
			return out, true
		}
		return findings(d)
	})
	codeRoundsNeverConverge(r, 2, rf)
	tr := r.run(t, Options{Autonomous: true}, designDone(), codeDrained(),
		roastRound(NotConverged, 1, "/records/demo-roast-pr-1.md"),
		wftest.Fail[StepBackAgent, StepBackResult](nil, wf.FailBlocked, "the step-back cannot read the ledger"))
	if !thrashEdgeTaken(tr, "CapThrashTest") || routeVisits(tr, "ScopeAgent") != 0 {
		t.Errorf("want the ledger to end the loop through thrash before local scoping; route %v", tr.Route())
	}
}
