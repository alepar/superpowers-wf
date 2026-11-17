package superauto

import (
	"reflect"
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
