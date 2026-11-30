package superauto

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"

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

// All four entry graphs must only contain the finish Menu and ConfirmDiscard
// wf.Reserved gates covered above.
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
