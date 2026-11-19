package superauto

import (
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/git"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// Missing either side of a check's contract must fail the ordinary test suite.
func TestRegisteredCheckExamples(t *testing.T) {
	for _, registration := range Registrations() {
		t.Run(registration.Def.Name(), func(t *testing.T) {
			for _, problem := range registration.Def.LintChecks() {
				t.Error(problem.Line())
			}
		})
	}
}

// Probe contracts at real issued units so prior-result overrides must reference
// states in the actual child definition and be consumed by the named check.
func checkOpenContracts(t *testing.T, h *harness, run wf.RunID, d *wf.Def, name string) {
	t.Helper()
	var state wf.StateView
	var walk func(wf.DefView)
	walk = func(v wf.DefView) {
		for _, s := range v.States {
			if s.Name == name {
				state = s
			}
		}
		for _, child := range v.Children {
			walk(child)
		}
	}
	walk(wf.Inspect(d))
	for _, in := range h.next(run) {
		if in.Kind != wf.InstructionAgent || !(in.State == name || strings.HasSuffix(in.State, "/"+name)) {
			continue
		}
		checks := state.CheckExamples()
		if len(checks) == 0 {
			t.Fatalf("%s has no check examples", name)
		}
		for check, examples := range checks {
			for i, ex := range examples {
				refused, err := h.e.(*wf.Engine).CheckOutput(run, in.Name, ex.Output, check, ex.Observations...)
				if err != nil {
					t.Fatalf("%s/%s example %d: %v", name, check, i, err)
				}
				if ex.Refusal == "" && len(refused) != 0 || ex.Refusal != "" && (len(refused) != 1 || refused[check] != ex.Refusal) {
					t.Errorf("%s/%s example %d: want %q, got %v", name, check, i, ex.Refusal, refused)
				}
			}
		}
		return
	}
	t.Fatalf("%s has no open agent unit", name)
}

func TestTaskContextCheckContracts(t *testing.T) {
	d := codeHarness(false)
	w := newGateWorld()
	newTracker(w, trackedBead{ID: "t1"})
	h := newHarness(t, d, skillsRootDir(t), w)
	run, err := h.e.Run(d, harnessParams(t), Options{Autonomous: true})
	if err != nil {
		t.Fatal(err)
	}
	acceptAt(t, h, run, "Implement", codeImplOut{Status: implDone, Head: headH1})
	checkOpenContracts(t, h, run, d, "Review")
	acceptAt(t, h, run, "Review", codeReviewVerdict{Verdict: verdictNeedsFix, Head: headH1})
	checkOpenContracts(t, h, run, d, "Fix")
}

func TestRoastContextCheckContracts(t *testing.T) {
	r := newRoastRun(t, prInput(2), []string{"correctness"}, readyOK, false)
	d := roastHarness(r.in)
	h := newHarness(t, d, r.skills, r.world)
	run := h.run(d, map[string]string{"slug": roastTestSlug, "runTag": "tag1", "coordinatorSource": "none: test run", "records": "records", "workdir": ".", "integrationWorktree": ".", "base": "main"})
	acceptAt(t, h, run, "RoastAssembler", r.assembled)
	checkOpenContracts(t, h, run, d, "RoastTriage")
	acceptAt(t, h, run, "RoastTriage", RoastTriageResult{Lanes: []string{}, Domains: []string{}})
	acceptAt(t, h, run, "RoastScoutRun", RoastScoutResult{Findings: []RoastScoutFinding{sfA}})
	checkOpenContracts(t, h, run, d, "RoastDedupe")
}

func TestGateScopeContextCheckContracts(t *testing.T) {
	d := wf.New("scope-contract")
	before := wf.NewCompute[resultAccepted, gateOut](d, func(wf.Ctx) (gateOut, error) { return gateOut{}, nil })
	a := wf.NewAgent[resultAsk, gateRepairOut](d)
	end := wf.NewTerminal[resultDead](d, wf.Success)
	before.Then(before.To(a, "repair"))
	a.Spec(wf.PromptText("repair"), wf.Retry[resultAsk](wf.Const(0), a.To(end, "refused")), gateScopeCheck(before, "{epicId}"))
	a.Then(a.To(end, "accepted"))
	h := newHarness(t, d, skillsRootDir(t), nil)
	run := h.run(d, map[string]string{"epicId": "root", "workdir": "/work", HostOSParam: "linux", HostArchParam: "amd64", NetworkParam: "available", DevicesParam: ""})
	checkOpenContracts(t, h, run, d, "resultAsk")
}

// Exercise the declared contracts through the engine, including observation
// scoping. A missing read or an incorrect expected refusal fails here without
// depending on simulation reaching a late repair state.
func checkExampleContract[O any](t *testing.T, check wf.Check[O]) {
	t.Helper()
	t.Run(check.Name, func(t *testing.T) {
		d := wf.New("check-contract")
		a := wf.NewAgent[resultAsk, O](d)
		end := wf.NewTerminal[resultAccepted](d, wf.Success)
		dead := wf.NewTerminal[resultDead](d, wf.Stopped)
		a.Spec(wf.PromptText("answer"), wf.Retry[resultAsk](wf.Const(0), a.To(dead, "refused")), check)
		a.Then(a.To(end, "accepted"))
		h := newHarness(t, d, skillsRootDir(t), nil)
		run := h.run(d, map[string]string{"workdir": "/work", "workspace": "/work", "taskWorktree": "task", "taskBase": "base", "integrationBranch": "integration", "epicId": "root", HostOSParam: "linux", HostArchParam: "amd64", NetworkParam: "available", DevicesParam: ""})
		ins := h.next(run)
		if len(ins) != 1 || ins[0].Kind != wf.InstructionAgent {
			t.Fatalf("expected one agent: %v", ins)
		}
		for _, state := range wf.Inspect(d).States {
			for _, ex := range state.CheckExamples()[check.Name] {
				refused, err := h.e.(*wf.Engine).CheckOutput(run, ins[0].Name, ex.Output, check.Name, ex.Observations...)
				if err != nil {
					t.Fatal(err)
				}
				if ex.Refusal == "" && len(refused) != 0 || ex.Refusal != "" && (len(refused) != 1 || refused[check.Name] != ex.Refusal) {
					t.Errorf("output %s: want refusal %q, got %v", ex.Output, ex.Refusal, refused)
				}
			}
		}
	})
}

func TestIndependentCheckContracts(t *testing.T) {
	checkExampleContract(t, RoastReportResultCheck)
	checkExampleContract(t, RoastTriageResultCheck)
	checkExampleContract(t, RoastDedupeGroupsCheck)
	checkExampleContract(t, StepBackResultCheck)
	checkExampleContract(t, ScopeFilterResultCheck)
	checkExampleContract(t, CoverageCanonResultCheck)
	checkExampleContract(t, CoverageReviewResultCheck)
	checkExampleContract(t, CoverageUnionResultCheck)
	checkExampleContract(t, FinalReviewCheck())
	checkExampleContract(t, graphGateCheck(boundEpic[designPlan], nil, designPlan{EpicID: "example-root"}))
	checkExampleContract(t, promotionGateCheck("{epicId}"))
	checkExampleContract(t, promotionGateCheck("{epicId}", "example-root"))
	checkExampleContract(t, graphEdgesCheck("{epicId}"))
	checkExampleContract(t, taskHeadCheck(func(o codeRebaseOut) git.HeadFacts { return git.HeadFacts{Head: o.Head, Onto: o.Onto} }, codeRebaseOut{Status: rebaseDone, Head: checkExampleHead, Onto: checkExampleBase}, codeRebaseOut{Status: rebaseDone}))
	checkExampleContract(t, supersededEvidence)
}
