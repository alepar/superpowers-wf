package superauto

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/fsx"
	"github.com/alepar/super-workflow/docs/proposals/go-api/gh"
	"github.com/alepar/super-workflow/docs/proposals/go-api/git"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

// Check every actual registered entry. Unexpected findings fail the Go test gate;
// an assessment report or a successful subdefinition is not a passing entry.
// WF_CHECKER_EXHAUSTIVE=1 removes the search budget and requires full coverage.
// The default gate retains real findings and a deliberately maintained edge ratchet.
func TestRegisteredWorkflowCheck(t *testing.T) {
	corpora := checkerCorpora(t)
	known := checkerKnownFindings(t)
	raw, err := os.ReadFile("testdata/checker/covered-edges.json")
	if err != nil {
		t.Fatal(err)
	}
	var baseline map[string]int
	if err := json.Unmarshal(raw, &baseline); err != nil {
		t.Fatal(err)
	}
	exhaustive := os.Getenv("WF_CHECKER_EXHAUSTIVE") == "1"
	for _, registration := range Registrations() {
		t.Run(registration.Def.Name(), func(t *testing.T) {
			maxRuns, maxSteps := 64, 128
			if registration.Def.Name() == EntrySuperRoast {
				maxRuns, maxSteps = 16, 32
			}
			if exhaustive {
				maxRuns, maxSteps = 0, 128
			}
			factory := registeredCheckerFactory(t, registration)
			result := wftest.Check(factory, wftest.CheckConfig{MaxRuns: maxRuns, CalibrationConfig: wftest.CalibrationConfig{Corpus: corpora[registration.Def.Name()], Progress: checkerProgress(registration.Def.Name()), Seeds: 4, MaxSteps: maxSteps}})
			t.Log(result)
			covered := 0
			if result.Coverage != nil {
				for _, n := range result.Coverage.EdgesReached {
					if n > 0 {
						covered++
					}
				}
			}
			t.Logf("checker summary: runs=%d covered=%d real=%d coverage=%d", result.Runs, covered, len(result.RealProblems), len(result.CoverageProblems))
			minimum, ok := baseline[registration.Def.Name()]
			if !ok || minimum <= 0 {
				t.Errorf("missing positive covered-edge baseline for %s", registration.Def.Name())
			} else if covered < minimum {
				t.Errorf("covered edges fell from baseline %d to %d", minimum, covered)
			}
			for _, change := range checkerFindingChanges(registration.Def.Name(), result.RealProblems, known) {
				t.Error(change)
			}
			if exhaustive && len(result.RealProblems) != 0 {
				t.Errorf("%d exhaustive real problems", len(result.RealProblems))
			}
			if exhaustive && len(result.CoverageProblems) != 0 {
				t.Errorf("%d exhaustive coverage problems", len(result.CoverageProblems))
			}
		})
	}
}

// Progress fixtures are explicit successful answers, separate from the hostile
// harvested output pool. Each world uses the same heads and tracker IDs.
func checkerProgress(entry string) map[string][]json.RawMessage {
	progress := map[string][]json.RawMessage{
		"RoastTriage":      {json.RawMessage(`{"lanes":[],"domains":[]}`)},
		"RoastScoutRun":    {json.RawMessage(`{"findings":[]}`)},
		"RoastDedupe":      {json.RawMessage(`{"groups":[]}`)},
		"RoastReporter":    {marshalCheckerExample(okReport)},
		"UpstreamFeedback": {marshalCheckerExample(FeedbackDraft{Title: "Fixture feedback", Body: "No behavior changes."})},
	}
	if entry == EntrySuperAuto || entry == EntrySuperDesign {
		for name, value := range map[string]any{
			"RootBrainstorm": brainstormOut{Spec: Spec{Path: "docs/superpowers/specs/demo/demo-design.md", Goal: "demo goal"}},
			"KeyAbs":         keyAbsOut{Section: "## Key abstractions\n\nNo new abstractions; extends demo.\n"},
			"Decompose":      designPlan{EpicID: "e1", Items: []WorkItem{{Title: "t1"}}},
			"PromoReview":    promoOut{Status: promoComplete},
			"CoverageCanon":  coverageCanonSample, "CoverageReview": coverageReviewSample,
			"CoverageReview2": coverageReviewSample, "CoverageUnion": coverageUnionSample,
			"CoverageApply": coverageApplied{}, "GraphJudge": graphProposal{},
			"Step1": stepBackLocal(), "super-design/Fix": fixOut{Fixed: true},
		} {
			progress[name] = []json.RawMessage{marshalCheckerExample(value)}
		}
	}
	if entry == EntrySuperAuto || entry == EntrySuperCode {
		for name, value := range map[string]any{
			"Implement": codeImplOut{Status: implDone, Head: headH1},
			"Triage":    codeTriageOut{Verdict: triageResolve},
			"Review":    codeReviewVerdict{Verdict: verdictClean, Head: headH1},
			"Sweep":     codeSweepOut{Tip: headH1, Line: "sweep @ " + headH1},
			"FinalRev":  cleanReview(),
		} {
			progress[name] = []json.RawMessage{marshalCheckerExample(value)}
		}
	}
	return progress
}

func marshalCheckerExample(value any) json.RawMessage {
	b, err := json.Marshal(value)
	if err != nil {
		panic(err)
	}
	return b
}

func TestRoastCheckerProgress(t *testing.T) {
	for _, registration := range Registrations() {
		if registration.Def.Name() != EntrySuperRoast {
			continue
		}
		result := wftest.Fuzz(registeredCheckerFactory(t, registration), wftest.FuzzConfig{Seed: 0, MaxSteps: 128, Liveness: true, LivenessAfter: 0, Progress: checkerProgress(EntrySuperRoast)})
		if result.Finding != nil {
			t.Fatal(result)
		}
		if result.End != "success" {
			t.Fatalf("progress route ended at %s", result.End)
		}
	}
}

// A checker world that stops at preflight can emit thousands of misleading
// coverage gaps without exercising a single agent. Catch that setup regression
// independently of the longer coverage search.
func TestCheckerFactoriesReachAgents(t *testing.T) {
	for _, registration := range Registrations() {
		t.Run(registration.Def.Name(), func(t *testing.T) {
			result := wftest.Fuzz(registeredCheckerFactory(t, registration), wftest.FuzzConfig{Seed: 0, MaxSteps: 16, FailPercent: -1, SchemaPercent: -1})
			for _, action := range result.Script {
				if action.Kind == wftest.FuzzSubmit {
					return
				}
			}
			t.Fatalf("checker factory never issued an agent: %v", result.Finding)
		})
	}
}

// Every probe gets fresh mutable world state while sharing immutable assets.
func registeredCheckerFactory(t *testing.T, registration wf.Registration) func() *wftest.Sim {
	t.Helper()
	assets := fixtureAssets(t)
	params := entryParamsFor(t)
	params["skillVersion"], params["pluginRepo"], params["pluginRef"] = "6.8", "o/p", "v6.8"
	params["upstream-repo"] = "o/r"
	params["tools"] = "subagents"
	params["mode"], params["target"], params["profile"] = "pr", "main..HEAD", ""
	if registration.Def.Name() == EntrySuperRoast {
		t.Chdir(t.TempDir())
		params["records"] = "records"
		params["workdir"], params["integrationWorktree"] = ".", "."
	}
	return func() *wftest.Sim {
		world := newGateWorld()
		runParams := params
		switch registration.Def.Name() {
		case EntrySuperAuto:
			r := newTopRunWithAssets(t, assets)
			world, runParams = r.world, r.params
			wftest.Set(world, bd.ListByLabel("sp:e1"), []bd.Issue{{ID: "l1", Parent: "e1"}})
			// A new run has no carried phase/epic or stalled bucket to resume.
			for _, field := range []string{"phase", "epic"} {
				wftest.Set(world, demoLineRead(field), shell.Result{})
			}
			wftest.Set(world, demoStalledRead(), shell.Result{})
			wftest.WrapRead(world, func(next func(wf.ObservationDesc) (json.RawMessage, bool)) func(wf.ObservationDesc) (json.RawMessage, bool) {
				return func(d wf.ObservationDesc) (json.RawMessage, bool) {
					if value, ok := next(d); ok {
						return value, true
					}
					// The real design child uses the standalone design fixture's
					// read-only scripts; keep the top world's own answers first.
					return designScriptReads(d)
				}
			})
		case EntrySuperCode:
			newTracker(world, trackedBead{ID: "t1"})
			world = withNoLedger(world)
			wftest.Set(world, shell.Observe(shell.Run("bash", "-c", receiptReadScript, "deferrals", "/records/final-review-deferrals.json").In(runParams["integrationWorktree"])), shell.Result{})
			// Match the receipt and current identity, as the standalone acceptance fixtures do.
			id := testIdentity(headH1)
			wftest.Stdout(world, greenMeasurement(id), "bash", "-c", suiteScript, "suite")
			receipt := marshalCheckerExample(wf.RunResult{Stdout: greenMeasurement(id)})
			wftest.Set(world, shell.Observe(shell.Run("cat", "/records/suite-receipt.json").In(runParams["integrationWorktree"])), shell.Result{Stdout: string(receipt)})
			wftest.Set(world, shell.Observe(shell.Run("bash", "-c", suiteIdentityScript+`dir=$1; capture; exit 0`, "suite-identity", "/records").In(runParams["integrationWorktree"])), shell.Result{Stdout: string(marshalCheckerExample(id))})
		case EntrySuperDesign:
			world = designWorld(bd.Issue{ID: "l1"})
			// This retained recording names hb5-jme; give its synthetic probe a matching tree.
			for _, epic := range []string{"hb5-jme", "hbc-2ym"} {
				wftest.Set(world, bd.ListByLabel("sp:"+epic), []bd.Issue{{ID: epic + ".1", Parent: epic}})
			}
		case EntrySuperRoast:
			runParams = maps.Clone(params)
			dir, err := os.MkdirTemp(".", "probe-")
			if err != nil {
				t.Fatal(err)
			}
			runParams["records"] = filepath.Join(dir, "records")
			r := newRoastRunWithRecords(t, prInput(1), []string{"correctness"}, readyOK, false, assets, runParams["records"])
			world = r.world
		}
		// The scripted dispatch-text effect writes a selection for its own
		// fixture range. The standalone roast uses real temp files instead.
		if registration.Def.Name() == EntrySuperDesign || registration.Def.Name() == EntrySuperAuto {
			epic, tag := "E1", "tag1"
			if registration.Def.Name() == EntrySuperAuto {
				epic, tag = "e1", "t1"
			}
			path := "/records/sdd/" + epic + "-plan/assembled/roast-code-" + tag + "-r1/review-inputs.json"
			wftest.Set(world, fsx.ReadJSON[RoastSelection](path, ""), RoastSelection{Status: "complete", Base: checkExampleBase, Head: checkExampleHead, Gaps: []string{}})
		}
		wftest.Set(world, bd.Ready(""), []bd.Issue{})
		wftest.Set(world, gh.PluginJSON("o/p", "v6.8"), gh.Plugin{Name: "superpowers", Version: "6.8"})
		wftest.Set(world, git.WorktreeList(runParams["repo"]), []git.Worktree{})
		wftest.Set(world, git.MergeBase(runParams["repo"], "main", "HEAD"), checkExampleBase)
		wftest.Set(world, git.Head(runParams["integrationWorktree"]), checkExampleHead)
		wftest.Set(world, git.RevParse(runParams["integrationWorktree"], "main"), checkExampleBase)
		wftest.Set(world, git.MergeBase(runParams["integrationWorktree"], "main", "HEAD"), checkExampleBase)
		return wftest.New(registration.Def, wftest.WithAssets(assets), wftest.WithOptions(registration.DefaultOptions), wftest.WithParams(runParams), wftest.WithWorld(world))
	}
}
