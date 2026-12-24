package superauto

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/form"
	"github.com/alepar/super-workflow/docs/proposals/go-api/git"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

func finishTestHarness() *wf.Def {
	finishDef := Finish()
	type (
		Finish struct{}
		Done   struct{}
	)
	d := wf.New("finish-harness")
	d.Param("worktree").Path(wf.WorkspaceRelative)
	d.Param("records").Path(wf.WorkspaceRelative)
	d.Param("slug")
	d.Param("base")
	d.Param(CoordinatorParam)
	d.Param(CoordinatorSourceParam)
	d.Param(HandoffParam)
	sub := wf.NewSub[Finish](d, finishDef, func(wf.Ctx) FinishInput {
		return FinishInput{
			Assessment: ReadinessAssessment{
				Outcome:    wf.Success,
				Ready:      true,
				StatusLine: "ready",
			},
			ReportPath:   filepath.Join("/records", ReportPath),
			HandoffMsg:   "branch ready for merge",
			Branch:       "super-auto/demo",
			BaseBranch:   "main",
			WorktreePath: ".worktrees/super-auto/demo",
			Tip:          "1111111111111111111111111111111111111111",
			Options:      Options{},
		}
	})
	done := wf.NewTerminal[Done](d, wf.Success)
	sub.Exits(
		wf.OnExit[FinishDone](sub.To(done, "done")),
		wf.OnExit[FinishStalled](sub.To(done, "stalled")),
	)
	return d
}

func finishTestParams(t *testing.T) map[string]string {
	t.Helper()
	return map[string]string{
		"slug":                 "demo",
		"worktree":             ".worktrees/super-auto/demo",
		"records":              filepath.Join(t.TempDir(), "records"),
		"base":                 "main",
		CoordinatorParam:       "",
		CoordinatorSourceParam: "",
		HandoffParam:           "",
	}
}

func finishTestWorld() *wftest.World {
	w := wftest.NewWorld()
	const tip = "1111111111111111111111111111111111111111"
	wftest.Set(w, git.RevParse("{worktree}", "refs/heads/{branch}"), tip)
	wftest.Set(w, git.Status("{worktree}"), git.StatusResult{Clean: true})
	wftest.Stdout(w, "https://github.com/org/repo/pull/1\n", "bash", "-c", finishPRScript)
	return w
}

func TestReservedFinishGateDelivery(t *testing.T) {
	t.Parallel()
	assets := skillsRootDir(t)
	for _, gate := range []string{"Menu", "ConfirmDiscard"} {
		t.Run(gate, func(t *testing.T) {
			factory := func() *wftest.Sim {
				return wftest.New(finishTestHarness(),
					wftest.WithAssets(assets),
					wftest.WithParams(finishTestParams(t)),
					wftest.WithWorld(finishTestWorld()))
			}
			var steps []wftest.Step
			answer := "merge"
			if gate == "ConfirmDiscard" {
				steps = []wftest.Step{wftest.AnswerAt("finish/Menu", "discard")}
				answer = "discard"
			}
			report := wftest.CheckReservedGateDelivery(factory, "finish/"+gate, answer, steps...)
			if report.PositiveControls != 8 || len(report.FixtureGaps) > 0 || len(report.Problems) > 0 {
				t.Fatal(report)
			}
		})
	}
}

func landInfraTestHarness() *wf.Def {
	type (
		RunLand struct{}
		Done    struct{}
	)
	d := wf.New("land-infra-harness")
	d.Param("slug")
	sg := wf.NewSpawnGraph[RunLand](d, func(wf.Ctx) (wf.GraphSpec, error) {
		return wf.GraphSpec{
			Nodes: []wf.NodeSpec{{
				ID:       "T2-land",
				Template: "land-task",
				Writes:   []string{"integration-branch"},
				Input: LandTaskInput{
					TaskID:            "T2",
					Worktree:          ".worktrees/super-auto/demo-task-t2",
					Branch:            "super-auto/demo-task-t2",
					Head:              "1111111111111111111111111111111111111111",
					IntegrationTree:   ".worktrees/super-auto/demo",
					IntegrationBranch: "super-auto/demo",
					SuiteCommand:      "true",
					BuildCommand:      "",
				},
			}},
		}, nil
	}).
		Template("land-task", landTaskChild().Def()).
		Bounds(wf.GraphBounds{MaxNodes: 4, MaxDepth: 2, MaxExpandRounds: 2}).
		OnSiblingFailure(wf.ContinueSiblings)
	done := wf.NewTerminal[Done](d, wf.Success)
	sg.Join(wf.AllSettled(), sg.To(done, "settled"), sg.To(done, "partial"))
	return d
}

func TestReservedLandInfraGateDelivery(t *testing.T) {
	t.Parallel()
	factory := func() *wftest.Sim {
		w := wftest.NewWorld()
		wftest.Set(w, git.RevParse(".worktrees/super-auto/demo", "HEAD"), "2222222222222222222222222222222222222222")
		wftest.FailApply(w, "git", "merge", "git.merge: record ownership: open .git/worktrees/demo/workflow-merge-owner: read-only file system")
		return wftest.New(landInfraTestHarness(),
			wftest.WithParams(map[string]string{"slug": "demo"}),
			wftest.WithWorld(w))
	}
	report := wftest.CheckReservedGateDelivery(factory, "land-task/LandInfraGate", string(LandInfraAbort))
	if report.PositiveControls != 8 || len(report.FixtureGaps) > 0 || len(report.Problems) > 0 {
		t.Fatal(report)
	}
}

// All four entry graphs must only contain the finish Menu and ConfirmDiscard,
// land-task LandInfraGate, and DesignGate wf.Reserved gates covered above.
func TestReservedDesignGateDelivery(t *testing.T) {
	t.Parallel()
	assets := skillsRootDir(t)
	spec := form.MustParse[form.RepoPath]("docs/superpowers/specs/demo/design.md")
	plan := DesignPlan{
		SpecPath: &spec,
		Summary:  "demo design",
		Tasks: []TaskSpec{{
			ID:    "T1",
			Title: "impl",
			Goal:  "implement",
			Paths: []form.Of[form.RepoPath]{form.MustParse[form.RepoPath]("README.md")},
		}},
	}
	for _, tc := range []struct {
		name string
		def  *wf.Def
		opts Options
	}{
		{name: EntrySuperAuto, def: Definition(), opts: Options{Autonomous: true, SkipPlanRoast: true}},
		{name: EntrySuperDesign, def: SuperDesign(), opts: Options{Autonomous: true, SkipPlanRoast: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			factory := func() *wftest.Sim {
				w := wftest.NewWorld()
				wftest.Set(w, git.MergeBase(".", "main", "HEAD"), "1111111111111111111111111111111111111111")
				wftest.Set(w, git.WorktreeList("."), []git.Worktree{})
				params := map[string]string{
					"goal":                     "demo goal",
					"slug":                     "demo",
					"runTag":                   "demo-tag",
					"repo":                     ".",
					"base":                     "main",
					"tools":                    DefaultTools,
					"skillVersion":             "0.1.0",
					"suite-command":            "true",
					"build-command":            "",
					DesignModeParam:            string(DesignModeInteractive),
					DesignRoastParam:           string(DepthOff),
					CodeRoastParam:             string(DepthOff),
					measurementExecutableParam: "super",
				}
				if tc.name == EntrySuperAuto {
					params["pluginRepo"] = DefaultPluginRepo
					params["pluginRef"] = "v0.1.0"
				}
				return wftest.New(tc.def,
					wftest.WithAssets(assets),
					wftest.WithParams(params),
					wftest.WithOptions(tc.opts),
					wftest.WithWorld(w))
			}
			trimOut := DesignTrimResult{
				Plan: plan,
				Decisions: []DesignTrimDecision{{
					Item:        "T1",
					Requirement: "demo goal",
					Action:      "kept",
					Reason:      "Needed to satisfy demo goal.",
				}},
			}
			report := wftest.CheckReservedGateDelivery(factory, "DesignGate", string(DesignGateAbort),
				wftest.SubmitAt("Design", plan),
				wftest.SubmitAt("DesignTrim", trimOut))
			if report.PositiveControls != 8 || len(report.FixtureGaps) > 0 || len(report.Problems) > 0 {
				t.Fatal(report)
			}
		})
	}
}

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
	landGates := 0
	for _, state := range wf.Inspect(landTaskChild().Def()).States {
		if state.Reservation == "reserved" {
			tested[state.Name] = state
			landGates++
		}
	}
	if landGates != 1 {
		t.Fatalf("add delivery scenarios for changed land-task gates: %v", tested)
	}
	designGates := 0
	for _, state := range wf.Inspect(SuperDesign()).States {
		if state.Reservation == "reserved" {
			tested[state.Name] = state
			designGates++
		}
	}
	if designGates != 1 {
		t.Fatalf("add delivery scenarios for changed design gates: %v", tested)
	}
	for _, entry := range Registrations() {
		var walk func(wf.DefView)
		walk = func(def wf.DefView) {
			for _, state := range def.States {
				if state.Reservation != "reserved" {
					continue
				}
				want, ok := tested[state.Name]
				sameScope := strings.HasSuffix(state.Path, "/"+want.Path) || state.Name == "DesignGate"
				if !ok || !sameScope || state.Question != want.Question || !reflect.DeepEqual(state.Cases, want.Cases) {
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
