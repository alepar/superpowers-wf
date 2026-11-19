package superauto

import (
	"reflect"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

func TestReservedFinishGateDelivery(t *testing.T) {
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
	factory := func() *wftest.Sim {
		params := map[string]string{measurementExecutableParam: "/super", "slug": "demo", "records": "/records", "workdir": "/wt", NetworkParam: "available", HostOSParam: "linux", HostArchParam: "amd64", DevicesParam: ""}
		return wftest.New(designHarness(""), wftest.WithAssets(skillsRootFor(t)), wftest.WithParams(params), wftest.WithOptions(Options{Autonomous: true}), wftest.WithWorld(flatScopeWorld(t, 81)))
	}
	steps := append(designThroughCoverage()[:4], wftest.SubmitAt("ScopeReason", scopeProposal{Reason: "The required tree declares 81 files.", Proposed: 90}))
	report := wftest.CheckReservedGateDelivery(factory, "super-design/ScopeExtension", "extend", steps...)
	if report.PositiveControls != 8 || len(report.FixtureGaps) > 0 || len(report.Problems) > 0 {
		t.Fatal(report)
	}
}

// All four entry graphs must use the actual finish gates covered above. A new
// Reserved gate needs an explicit executable delivery scenario, not an exemption.
func TestEveryRegisteredReservedGateHasDeliveryScenario(t *testing.T) {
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
	tested["BeadsFiledHold"] = redesignState(t, "BeadsFiledHold")
	tested["AmendRoastSettledHold"] = redesignState(t, "AmendRoastSettledHold")
	tested["ScopeSizeHold"] = designState(t, "ScopeSizeHold")
	tested["ScopeBriefHold"] = designState(t, "ScopeBriefHold")
	for _, entry := range Registrations() {
		var walk func(wf.DefView)
		walk = func(def wf.DefView) {
			for _, state := range def.States {
				if state.Reservation != "reserved" {
					continue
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

func TestReservedCursorRepairGateDelivery(t *testing.T) {
	factory := func() *wftest.Sim {
		params := map[string]string{measurementExecutableParam: "/super", "slug": "demo", "records": "/records", "workdir": "/wt", NetworkParam: "available", HostOSParam: "linux", HostArchParam: "amd64", DevicesParam: ""}
		return wftest.New(designHarness(""), wftest.WithAssets(skillsRootFor(t)), wftest.WithParams(params), wftest.WithOptions(Options{Autonomous: true}), wftest.WithWorld(cursorInconsistentWorld()))
	}
	report := wftest.CheckReservedGateDelivery(factory, "super-design/CursorRepairHold", "stop", designThroughCoverage()[:4]...)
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

func TestReservedBeadsFiledHoldDelivery(t *testing.T) {
	root := skillsRootFor(t)
	factory := func() *wftest.Sim {
		w := redesignWorld()
		wftest.Set(w, bd.ListByLabel("sp:e1"), []bd.Issue{})
		filed := planOut(t, BeadPlan{Items: []WorkItem{{Title: "t1", Parent: "missing"}}})
		wftest.Set(w, shell.Observe(shell.Run("bash", root+"/super-design/scripts/amend-file-beads", "--amend", "/records/amend-design-1.md").In("/wt")), filed)
		params := map[string]string{measurementExecutableParam: "/super", "slug": "demo", "records": "/records", NetworkParam: "available", HostOSParam: "linux", HostArchParam: "amd64", DevicesParam: ""}
		return wftest.New(redesignHarness(), wftest.WithAssets(root), wftest.WithParams(params), wftest.WithOptions(Options{Autonomous: true}), wftest.WithWorld(w))
	}
	report := wftest.CheckReservedGateDelivery(factory, "redesign-cycle/BeadsFiledHold", string(beadsFiledStop), amendDraft(AmendWritten, "last-good"))
	if report.PositiveControls != 8 || len(report.FixtureGaps) > 0 || len(report.Problems) > 0 {
		t.Fatal(report)
	}
}

// A failed report listing with no trustworthy mark holds at
// AmendRoastSettledHold: the first amend roast degraded without a report.
func TestReservedAmendRoastSettledHoldDelivery(t *testing.T) {
	root := skillsRootFor(t)
	factory := func() *wftest.Sim {
		w := redesignWorld()
		withDesignReportsResult(w, func() shell.Result { return shell.Result{Exit: 1} })
		wftest.Set(w, shell.Observe(shell.Run("bash", root+"/super-design/scripts/amend-file-beads", "--amend", "/records/amend-design-1.md").In("/wt")), planOut(t, BeadPlan{}))
		params := map[string]string{measurementExecutableParam: "/super", "slug": "demo", "records": "/records", NetworkParam: "available", HostOSParam: "linux", HostArchParam: "amd64", DevicesParam: ""}
		return wftest.New(redesignHarness(), wftest.WithAssets(root), wftest.WithParams(params), wftest.WithOptions(Options{Autonomous: true}), wftest.WithWorld(w))
	}
	degraded := wftest.SubmitAt("fakeRoastRound", RoastResult{Verdict: Degraded, Findings: wf.Ref[FindingsLedger]{Path: "/records/demo-roast-design-3-findings.json"}})
	report := wftest.CheckReservedGateDelivery(factory, "redesign-cycle/AmendRoastSettledHold", string(amendSettledStop), amendDraft(AmendWritten, "last-good"), degraded)
	if report.PositiveControls != 8 || len(report.FixtureGaps) > 0 || len(report.Problems) > 0 {
		t.Fatal(report)
	}
}

// A size repair that fails twice holds at ScopeSizeHold; the person's stop
// ends design.
func TestReservedScopeSizeHoldDelivery(t *testing.T) {
	factory := func() *wftest.Sim {
		params := map[string]string{measurementExecutableParam: "/super", "slug": "demo", "records": "/records", "workdir": "/wt", NetworkParam: "available", HostOSParam: "linux", HostArchParam: "amd64", DevicesParam: ""}
		return wftest.New(designHarness(""), wftest.WithAssets(skillsRootFor(t)), wftest.WithParams(params), wftest.WithOptions(Options{Autonomous: true}), wftest.WithWorld(missingSizeWorld(t)))
	}
	steps := append(designThroughCoverage()[:4], exhaust(2, wftest.SubmitAt("ScopeSizeRepair", scopeSizeRepairOut{}))...)
	report := wftest.CheckReservedGateDelivery(factory, "super-design/ScopeSizeHold", string(scopeSizeStop), steps...)
	if report.PositiveControls != 8 || len(report.FixtureGaps) > 0 || len(report.Problems) > 0 {
		t.Fatal(report)
	}
}

// An attended run asks at ScopeBriefHold about a kept finding the repair
// could not brief; the person's set-aside parks it.
func TestReservedScopeBriefHoldDelivery(t *testing.T) {
	factory := func() *wftest.Sim {
		params := map[string]string{measurementExecutableParam: "/super", "slug": "demo", "records": "/records", "workdir": "/wt", NetworkParam: "available", HostOSParam: "linux", HostArchParam: "amd64", DevicesParam: ""}
		w, _ := keptBriefWorld(t)
		return wftest.New(designHarness(""), wftest.WithAssets(skillsRootFor(t)), wftest.WithParams(params), wftest.WithOptions(Options{}), wftest.WithWorld(w))
	}
	steps := append(append([]wftest.Step{}, designThroughCoverage()[:4]...), wftest.AnswerAt("TopSplit", "apply"),
		wftest.SubmitAt("ScopeSizeRepair", scopeSizeRepairOut{Unbriefed: []keptUnbriefed{{ID: "k1", Reason: "unclear"}}}))
	report := wftest.CheckReservedGateDelivery(factory, "super-design/ScopeBriefHold", string(keptBriefSetAside), steps...)
	if report.PositiveControls != 8 || len(report.FixtureGaps) > 0 || len(report.Problems) > 0 {
		t.Fatal(report)
	}
}
