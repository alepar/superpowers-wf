package superauto

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

func TestReservedFinishGateDelivery(t *testing.T) {
	t.Parallel()
	assets := skillsRootDir(t)
	for _, gate := range []string{"Menu", "ConfirmDiscard"} {
		t.Run(gate, func(t *testing.T) {
			factory := func() *wftest.Sim {
				return wftest.New(finishHarness(false), wftest.WithAssets(assets), wftest.WithParams(finishParams(t)), wftest.WithWorld(finishWorld(assets)))
			}
			var steps []wftest.Step
			answer := "merge"
			if gate == "ConfirmDiscard" {
				steps = []wftest.Step{wftest.AnswerAt("finish/Menu", "discard")}
				answer = "discard"
			}
			report := wftest.CheckReservedGateDelivery(factory, "finish/"+gate, answer, steps...)
			t.Log(report)
			if report.PositiveControls != 8 || len(report.FixtureGaps) > 0 || len(report.Problems) > 0 {
				t.Fatal(report)
			}
		})
	}
}

func TestReservedScopeGateDelivery(t *testing.T) {
	t.Parallel()
	factory := func() *wftest.Sim {
		params := map[string]string{measurementExecutableParam: "/super", "slug": "demo", "records": "/records", "workdir": "/wt", NetworkParam: "available", HostOSParam: "linux", HostArchParam: "amd64", DevicesParam: ""}
		return wftest.New(designHarness(""), wftest.WithAssets(skillsRootFor(t)), wftest.WithParams(params), wftest.WithOptions(Options{}), wftest.WithWorld(flatScopeWorld(t, 81)))
	}
	// Attended: an autonomous run freezes at admission and never reaches the gate.
	steps := append(attendedToScope(), wftest.SubmitAt("ScopeReason", scopeProposal{Reason: "The required tree declares 81 files.", Proposed: 90}))
	report := wftest.CheckReservedGateDelivery(factory, "super-design/ScopeExtension", "extend", steps...)
	if report.PositiveControls != 8 || len(report.FixtureGaps) > 0 || len(report.Problems) > 0 {
		t.Fatal(report)
	}
}

// All four entry graphs must use the actual finish gates covered above. A new
// Reserved gate needs an explicit executable delivery scenario, not an exemption.
func TestEveryRegisteredReservedGateHasDeliveryScenario(t *testing.T) {
	t.Parallel()
	tested := map[string]wf.StateView{}
	for _, state := range wf.Inspect(Finish().Def()).States {
		if state.Reservation == "reserved" {
			tested[state.Name] = state
		}
	}
	if len(tested) != 2 {
		t.Fatalf("add delivery scenarios for changed finish gates: %v", tested)
	}
	tested["ScopeExtension"] = designState(t, "ScopeExtension")
	tested["CursorRepairHold"] = designState(t, "CursorRepairHold")
	tested["AmendCoverageApproval"] = redesignState(t, "AmendCoverageApproval")
	tested["RequirementConflictDecision"] = findState(t, wf.Inspect(Code().Def()), "RequirementConflictDecision")
	for _, entry := range Registrations() {
		var walk func(wf.DefView)
		walk = func(def wf.DefView) {
			legacy := legacyHolds(def)
			for _, state := range def.States {
				if state.Reservation != "reserved" || legacy[state.Name] {
					continue // a legacy hold no route enters has nothing to deliver
				}
				want, ok := tested[state.Name]
				if !ok || !strings.HasSuffix(state.Path, "/"+want.Path) || state.Question != want.Question || !reflect.DeepEqual(state.Cases, want.Cases) {
					t.Errorf("%s: reserved gate needs delivery scenario: %s", entry.Def.Name(), state.Path)
				}
			}
			for _, child := range def.Children {
				walk(child)
			}
		}
		walk(wf.Inspect(entry.Def))
	}
}

func TestReservedRequirementConflictGateDelivery(t *testing.T) {
	t.Parallel()
	const spec = "## Requirement baseline\n### Requirements\n- B1 · Scheduled exit\n- B3 · Restore terminal\n"
	const canon = "R12 [design: B1] Scheduled exit in a permanent stall\n"
	factory := func() *wftest.Sim {
		world := newGateWorld()
		tracker := newTracker(world, trackedBead{ID: "t1"}, trackedBead{ID: "t2"}, trackedBead{ID: "t3", BlockedBy: "t2"})
		tracker.liveTree = true
		tracker.extraRead = func(desc wf.ObservationDesc) (json.RawMessage, bool) {
			var result shell.Result
			switch {
			case isArgvRead(desc, conflictSourcesScript):
				result.Stdout = strings.Join([]string{headH1, spec, canon, "", "", ""}, "\x00")
			case isArgvRead(desc, gateTreeScript):
				result.Stdout = `{"root":"E1","os":"linux","arch":"amd64","network":"available","tree":[{"id":"E1","issue_type":"epic","status":"open"},{"id":"t2","issue_type":"task","status":"open","parent":"E1"},{"id":"t3","issue_type":"task","status":"open","parent":"E1","dependencies":[{"type":"blocks","depends_on_id":"t2"}]}]}`
			default:
				return nil, false
			}
			raw, _ := json.Marshal(result)
			return raw, true
		}
		return wftest.New(codeHarness(false), wftest.WithAssets(skillsRootDir(t)),
			wftest.WithParams(harnessParams(t)), wftest.WithOptions(Options{}), wftest.WithWorld(withNoLedger(world)))
	}
	conflict := requirementConflict{
		Requirements: []conflictGuarantee{
			{Ref: "B3", Guarantee: "restore the display before returning"},
			{Ref: "R12", Guarantee: "return on time even when output never accepts bytes"},
		},
		Condition:             "permanent output stall",
		DirectCheck:           "restoring the display requires writing to the output that accepts zero bytes",
		SupportedCondition:    "output accepts restoration writes",
		ExceptionalLimitation: "display restoration can remain unconfirmed if output never returns",
	}
	steps := script(taskScript(headH1), exhaust(2, wftest.SubmitAt("Implement", codeImplOut{})),
		wftest.SubmitAt("Triage", codeTriageOut{Verdict: triageEscalate, RequirementConflict: &conflict}))
	for _, answer := range []string{"ordinary", "direction"} {
		t.Run(answer, func(t *testing.T) {
			report := wftest.CheckReservedGateDelivery(factory, "super-code/RequirementConflictDecision", answer, steps...)
			if report.PositiveControls != 8 || len(report.FixtureGaps) > 0 || len(report.Problems) > 0 {
				t.Fatal(report)
			}
		})
	}
}

func TestReservedAmendCoverageGateDelivery(t *testing.T) {
	t.Parallel()
	factory := func() *wftest.Sim {
		return redesignSim(t, coverageApprovalWorld(), planOut(t, BeadPlan{Items: []WorkItem{{Title: "t1"}}}), Options{})
	}
	report := wftest.CheckReservedGateDelivery(factory, "redesign-cycle/AmendCoverageApproval", "accept", amendDraft(AmendWritten, amendLastGood))
	if report.PositiveControls != 8 || len(report.FixtureGaps) > 0 || len(report.Problems) > 0 {
		t.Fatal(report)
	}
}

func TestReservedCursorRepairGateDelivery(t *testing.T) {
	t.Parallel()
	factory := func() *wftest.Sim {
		params := map[string]string{measurementExecutableParam: "/super", "slug": "demo", "records": "/records", "workdir": "/wt", NetworkParam: "available", HostOSParam: "linux", HostArchParam: "amd64", DevicesParam: ""}
		return wftest.New(designHarness(""), wftest.WithAssets(skillsRootFor(t)), wftest.WithParams(params), wftest.WithOptions(Options{Autonomous: true}), wftest.WithWorld(cursorInconsistentWorld()))
	}
	report := wftest.CheckReservedGateDelivery(factory, "super-design/CursorRepairHold", "stop", designThroughCoverage()[:3]...)
	if report.PositiveControls != 8 || len(report.FixtureGaps) > 0 || len(report.Problems) > 0 {
		t.Fatal(report)
	}
}

func redesignState(t *testing.T, name string) wf.StateView {
	t.Helper()
	for _, s := range wf.Inspect(Redesign().Def()).States {
		if s.Name == name {
			return s
		}
	}
	t.Fatalf("no state %s", name)
	return wf.StateView{}
}

// The person holds the workflow once invented (guard-audit ruling 8) are
// routes now. Their gates stay in the definitions for a run adopted while it
// was held there, behind one edge declared unreachable by design, so no
// script can deliver them: TestEveryRegisteredReservedGateHasDeliveryScenario
// accepts exactly that, and this pins which gates they are.
func TestLegacyHoldsAreUnreachableByDesign(t *testing.T) {
	t.Parallel()
	for def, names := range map[*wf.Def][]string{
		Design().Def():   {"ScopeSizeHold", "ScopeBriefHold"},
		Redesign().Def(): {"BeadsFiledHold", "AmendRoastSettledHold"},
	} {
		v := wf.Inspect(def)
		legacy := legacyHolds(v)
		for _, name := range names {
			if !legacy[name] {
				t.Errorf("%s/%s: a route still enters it; want every edge into it declared unreachable by design", v.Name, name)
			}
		}
	}
	if legacyHolds(wf.Inspect(Design().Def()))["CursorRepairHold"] {
		t.Error("CursorRepairHold is unreachable: a cursor whose own output is unusable must still hold")
	}
}

// legacyHolds are the states of v every edge into which is declared
// unreachable by design.
func legacyHolds(v wf.DefView) map[string]bool {
	in, live := map[string]int{}, map[string]int{}
	for _, s := range v.States {
		for _, e := range s.Edges {
			in[e.To]++
			if !e.Unreachable {
				live[e.To]++
			}
		}
	}
	out := map[string]bool{}
	for name, n := range in {
		out[name] = n > 0 && live[name] == 0
	}
	return out
}
