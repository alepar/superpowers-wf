package superauto

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/form"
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
	t.Parallel()
	if testing.Short() {
		t.Skip("long scenario; the pin gate runs it without -short")
	}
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
	uncertainBaseline := readUncertainBaseline(t)
	for _, registration := range Registrations() {
		t.Run(registration.Def.Name(), func(t *testing.T) {
			t.Parallel()
			maxRuns, maxSteps := checkerBudget(registration.Def.Name())
			if exhaustive {
				maxRuns, maxSteps = 0, 128
			}
			factory := registeredCheckerFactory(t, registration)
			result := wftest.Check(factory, wftest.CheckConfig{MaxRuns: maxRuns, Variants: checkerVariants(registration.Def.Name()), CalibrationConfig: wftest.CalibrationConfig{Corpus: corpora[registration.Def.Name()], Progress: checkerProgress(registration.Def.Name()), Seeds: 4, MaxSteps: maxSteps}})
			t.Log(result)
			if registration.Def.Name() == EntrySuperAuto && result.Coverage != nil {
				addSuperAutoFaultCoverage(t, factory, result.Coverage)
			}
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
			// sw-478p: a crashed keyed effect that ends in manual verification is a
			// failure unless the shrink-only baseline lists its state.
			for _, state := range manualUncertainStates(result.Advisories) {
				if !slices.ContainsFunc(uncertainBaseline, func(path string) bool { return path == state || strings.HasSuffix(path, "/"+state) }) {
					t.Errorf("uncertain effect at %s ends in manual verification: give the state a Blocked route (OnFailureAs takes it) or its own Uncertain route", state)
				}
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

// Exercise startup faults the bounded search may miss, including a refused
// root filing now that it belongs to the brainstorm edge.
func addSuperAutoFaultCoverage(t *testing.T, factory func() *wftest.Sim, coverage *wftest.FuzzCoverage) {
	t.Helper()
	result := wftest.Fuzz(factory, wftest.FuzzConfig{
		MaxSteps: 1,
		// SkillVersion reads plugin.json in DoneWhen and again in its compute.
		RepeatPrelude: true,
		PreludeFault:  &wftest.FuzzFault{State: "SkillVersion", Adapter: "gh", Op: "plugin_json", Class: "observation-error"},
		Fault:         &wftest.FuzzFault{State: "Workspace", Adapter: "git", Op: "merge_base", Class: "observation-error"},
	})
	if result.Finding != nil || !result.PreludeFaultInjected || !result.FaultInjected || result.Status.Terminal != "StopHard" {
		t.Fatalf("startup read fault fixture: %s", result)
	}
	fixture := wftest.NewFuzzCoverage(factory, nil)
	fixture.Add(result)
	for _, edge := range []string{"superauto/SkillVersion/edge[3]", "superauto/Workspace/edge[0]"} {
		if fixture.EdgesReached[edge] == 0 {
			t.Fatalf("startup read fault fixture missed %s", edge)
		}
	}
	coverage.Add(result)
	t.Log("startup read fault fixture covered degraded plugin lookup and workspace hard stop")

	rootFile := checkRootFilingFault(t, factory)
	coverage.Add(rootFile)
	t.Log("root filing fault fixture covered the brainstorm edge's blocked route")
}

func checkRootFilingFault(t *testing.T, factory func() *wftest.Sim) *wftest.FuzzResult {
	t.Helper()
	result := wftest.Fuzz(factory, wftest.FuzzConfig{
		MaxSteps: 4,
		Progress: checkerProgress(EntrySuperAuto),
		Fault: &wftest.FuzzFault{
			State: "super-design/RootBrainstorm", Adapter: "bd", Op: "create", Class: "effect-adverse",
		},
	})
	if result.Finding != nil || !result.FaultInjected {
		t.Fatalf("root filing fault fixture: %s", result)
	}
	covered := wftest.NewFuzzCoverage(factory, nil)
	covered.Add(result)
	if covered.EdgesReached["superauto/super-design/RootBrainstorm/edge[2]"] == 0 {
		t.Fatalf("root filing failure did not take the brainstorm's blocked route: %s", result)
	}
	return result
}

func TestRootFilingFaultFixture(t *testing.T) {
	t.Parallel()
	for _, registration := range Registrations() {
		if registration.Def.Name() == EntrySuperAuto {
			checkRootFilingFault(t, registeredCheckerFactory(t, registration))
			return
		}
	}
	t.Fatal("superauto registration is missing")
}

func checkerBaselineSpec(goal string) string {
	return "# Design\n\n## Requirement baseline\n\nSource: run input\n\n### Human request\n\n> " + goal +
		"\n\n### Requirements\n\n- B1 · \"" + goal + "\" · source: run input · cites: SRC-1\n" +
		"\n### Source spans without requirements\n\n- none\n\n### Human scope changes\n\n- none\n"
}

func checkerRootBrainstorm(goal string) brainstormOut {
	spec := checkerBaselineSpec(goal)
	return brainstormOut{Spec: Spec{Goal: goal}, BaselineCommit: checkExampleHead,
		BaselineSpecSHA256: baselineDigest(spec), BaselineLaunchSHA256: baselineLaunchIdentity(spec)}
}

func checkerBaselineRead(d wf.ObservationDesc, goal string) (json.RawMessage, bool) {
	switch {
	case isArgvRead(d, baselineSpecReadScript):
		encoded := base64.StdEncoding.EncodeToString([]byte(checkerBaselineSpec(goal)))
		return marshalCheckerExample(shell.Result{Stdout: encoded}), true
	case isArgvRead(d, baselineDeliveryCommand):
		argv := argvOfRead(d)
		read := baselineDelivery{Path: argv[4]}
		if goal != "" {
			out := checkerRootBrainstorm(goal)
			read = baselineDelivery{
				Path:   filepath.Join(filepath.Dir(argv[3]), "spec-"+out.BaselineSpecSHA256+".md"),
				Commit: out.BaselineCommit, SpecSHA256: out.BaselineSpecSHA256,
				SourceSHA256: baselineDigest(goal), LaunchBaselineSHA256: out.BaselineLaunchSHA256,
			}
			if argv[len(argv)-1] == "scope-snapshot" {
				read.Snapshot = checkerBaselineSpec(goal)
			}
		}
		return marshalCheckerExample(shell.Result{Stdout: string(marshalCheckerExample(read))}), true
	}
	return nil, false
}

// Progress fixtures are explicit successful answers, separate from the hostile
// harvested output pool. Each world uses the same heads and tracker IDs.
func checkerProgress(entry string) map[string][]json.RawMessage {
	progress := map[string][]json.RawMessage{
		"RoastTriage":              {json.RawMessage(`{"lanes":[],"domains":[]}`)},
		"RoastScoutRun":            {json.RawMessage(`{"findings":[]}`)},
		"RoastScoutRunOther":       {json.RawMessage(`{"findings":[]}`)},
		"RoastScoutFixReview":      {json.RawMessage(`{"findings":[],"reviewedFixIds":[]}`)},
		"RoastScoutFixReviewOther": {json.RawMessage(`{"findings":[],"reviewedFixIds":[]}`)},
		"RoastDedupe":              {json.RawMessage(`{"groups":[]}`)},
		"RoastReporter":            {marshalCheckerExample(okReport)},
	}
	if entry == EntrySuperAuto {
		// The checker’s sound graph fixture has an empty admitted leaf roster.
		input := ScopeGradeInput{
			Checkpoint: "pre-code", Head: "tip1", PersonRequest: "demo goal",
			Baseline: []ScopeGradeBaseline{{ID: "B1", Text: "demo goal"}},
			Binding: topScopeDigest(struct {
				Epic string
				Rows map[string]string
			}{"e1", map[string]string{}}),
		}
		packets, err := packScopeGrade(input)
		if err != nil || len(packets) != 1 {
			panic(fmt.Sprintf("seal checker scope fixture: %v", err))
		}
		progress["ScopeGradeReview"] = []json.RawMessage{marshalCheckerExample(ScopeGradeResult{
			PacketID: packets[0].PacketID, Rows: []ScopeGradeRow{}, Route: "proceed", Gaps: []string{},
		})}
	}
	if entry == EntrySuperAuto || entry == EntrySuperDesign {
		for name, value := range map[string]any{
			"RootBrainstorm": checkerRootBrainstorm("demo goal"),
			"Decompose":      designPlan{EpicID: "e1"},
			"PromoReview":    promoOut{Status: promoComplete},
			"CoverageCanon":  coverageCanonSample, "CoverageReview": coverageReviewSample,
			"CoverageReview2": coverageReviewSample, "CoverageUnion": coverageUnionSample,
			"CoverageApply": coverageApplied{}, "GraphJudge": graphProposal{},
			"Step1": stepBackLocal(), "super-design/Fix": fixOut{Fixed: true},
			"FixPropose": planOf(), "FixCrossCheck": crossCheckOut{Conflicts: []planConflict{}}, "ConflictStepBack": stepBackLocal(),
		} {
			progress[name] = []json.RawMessage{marshalCheckerExample(value)}
		}
	}
	if entry == EntrySuperAuto || entry == EntrySuperCode {
		for name, value := range map[string]any{
			"Implement": codeImplOut{Status: implDone, Head: headH1},
			"Triage":    codeTriageOut{Verdict: triageResolve, Detail: "the brief settles it"},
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
	t.Parallel()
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
	t.Parallel()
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
// codeBeads, when given, replaces supercode's one-task tracker; the epic tree
// then comes from the tracker, so writes made outside the run show in it.
func checkerScopeObservation(d wf.ObservationDesc) (json.RawMessage, bool) {
	if d.Adapter != "shell" || d.Op != "run" {
		return nil, false
	}
	var argv []string
	raw, _ := json.Marshal(d.Args["argv"])
	if json.Unmarshal(raw, &argv) != nil || len(argv) < 5 || argv[0] != "bash" || argv[1] != "-c" {
		return nil, false
	}
	switch argv[3] {
	case "graph-gate-members":
		body, _ := json.Marshal(map[string]any{"root": argv[4], "lost": []string{}})
		return marshalCheckerExample(shell.Result{Stdout: string(body)}), true
	case "scope-replacement-record":
		return marshalCheckerExample(shell.Result{}), true
	case "scope-grade-read":
		return marshalCheckerExample(shell.Result{Stdout: "0\n"}), true
	}
	return nil, false
}

func registeredCheckerFactory(t *testing.T, registration wf.Registration, codeBeads ...func(*wftest.World) *tracker) func() *wftest.Sim {
	t.Helper()
	assets := fixtureAssets(t)
	params := entryParamsFor(t)
	params["skillVersion"], params["pluginRepo"], params["pluginRef"] = "6.8", "o/p", "v6.8"
	params["tools"] = "subagents"
	if registration.Def.Name() == EntrySuperRoast {
		params["mode"], params["target"], params["profile"] = "pr", "main..HEAD", ""
		// A temp workdir of its own, by absolute path, so no test changes directory.
		dir := t.TempDir()
		params["records"] = filepath.Join(dir, "records")
		params["workdir"], params["integrationWorktree"] = dir, dir
	}
	return func() *wftest.Sim {
		world := newGateWorld()
		nested := newCheckerNestedFiles(assets)
		runParams := params
		switch registration.Def.Name() {
		case EntrySuperAuto:
			r := newTopRunWithRecords(t, assets, t.TempDir())
			world, runParams = r.world, r.params
			wftest.Set(world, shell.Observe(shell.Run("bash", "-c", topScopeSpecScript, "scope-accepted-spec", demoPath(SpecPath)).In(topWT)),
				shell.Result{Stdout: "tip1\n" + checkerBaselineSpec(runParams["goal"])})
			r.onApply = nested.apply
			for _, epic := range []string{"lf2-eoe", "lf3-eh7"} {
				wftest.Set(world, bd.ListByLabel("sp:"+epic), []bd.Issue{{ID: epic + ".1", Parent: epic}})
			}
			wftest.Set(world, bd.ListByLabel("sp:e1"), []bd.Issue{{ID: "l1", Parent: "e1"}})
			wftest.Set(world, bd.Show("e1"), bd.Issue{ID: "e1", Status: bd.Open})
			// The synthetic root has an open blocked child: no ready work,
			// and no authority to close the root.
			wftest.Set(world, bd.Ready("e1"), []bd.Issue{})
			wftest.Set(world, bd.CloseEligible("e1"), []string{})
			wftest.Set(world, bd.ListByLabel("blocker"), []bd.Issue{})
			wftest.Set(world, bd.ListByLabel("verify-for:e1"), []bd.Issue{})
			// The run record's reader: a new run has written no run.md the
			// checker world follows, so it reads as none.
			wftest.Set(world, shell.Observe(shell.Run("node", filepath.Join(assets, "super-auto", "scripts", "run-record.mjs"), "read", "--run", filepath.Join(runParams["records"], "run.md"))),
				shell.Result{Stdout: `{"marker":false,"legacy":""}`})
			// A new run has no carried phase/epic or stalled bucket to resume.
			for _, field := range []string{"phase", "epic"} {
				wftest.Set(world, shell.Observe(shell.Run("bash", "-c", runFieldReadScript, "run-field-read", filepath.Join(runParams["records"], "run.md"), field, filepath.Join(assets, "super-auto", "scripts", "run-record.mjs"))), shell.Result{})
			}
			wftest.WrapRead(world, func(next func(wf.ObservationDesc) (json.RawMessage, bool)) func(wf.ObservationDesc) (json.RawMessage, bool) {
				return func(d wf.ObservationDesc) (json.RawMessage, bool) {
					if raw, ok := checkerScopeObservation(d); ok {
						return raw, true
					}
					if value, ok := next(d); ok {
						return value, true
					}
					// The real design child uses the standalone design fixture's
					// read-only scripts; keep the top world's own answers first.
					return designScriptReads(d)
				}
			})
		case EntrySuperCode:
			checkerCodeReportFacts(world, runParams, assets)
			if len(codeBeads) > 0 {
				codeBeads[0](world)
			} else {
				newTracker(world, trackedBead{ID: "t1"})
				wftest.Set(world, bd.ListByLabel("sp:E1"), []bd.Issue{{ID: "t1", Parent: "E1"}})
			}
			world = withNoLedger(world)
			wftest.Set(world, shell.Observe(shell.Run("bash", "-c", receiptReadScript, "deferrals", "/records/final-review-deferrals.json").In(runParams["integrationWorktree"])), shell.Result{})
			// Match the receipt and current identity, as the standalone acceptance fixtures do.
			id := testIdentity(headH1)
			wftest.Stdout(world, greenMeasurement(id), "bash", "-c", suiteScript, "suite")
			receipt := marshalCheckerExample(wf.RunResult{Stdout: greenMeasurement(id)})
			wftest.Set(world, shell.Observe(shell.Run("cat", "/records/suite-receipt.json").In(runParams["integrationWorktree"])), shell.Result{Stdout: string(receipt)})
			wftest.Set(world, shell.Observe(shell.Run("bash", "-c", suiteIdentityScript+`dir=$1; capture; exit 0`, "suite-identity", "/records").In(runParams["integrationWorktree"])), shell.Result{Stdout: string(marshalCheckerExample(id))})
			wftest.Set(world, shell.Observe(shell.Run("bash", "-c", parkedReadScript, "parked-read", "/records/"+ParkedPath)), shell.Result{}) // nothing parked
			// A merge or PR at the finish menu reads the landed tip (RequireLandedTip).
			wftest.Set(world, git.RevParse("/wt", "refs/heads/super-auto/s1"), headH1)
			// Merge removes the worktree before the cleanup facts; no process is left.
			wftest.Set(world, fsx.Exists("/wt"), false)
			wftest.Set(world, git.Status("/wt"), git.StatusResult{Clean: true})
			wftest.Set(world, shell.Observe(shell.Run("bash", assets+"/super-code/scripts/stop-run-processes", "--check", "/wt").In(".")), shell.Result{})
		case EntrySuperDesign:
			runParams = maps.Clone(params)
			runParams["goal"] = "demo goal"
			runParams["records"] = t.TempDir()
			world = designWorld(bd.Issue{ID: "l1"})
			wftest.OnApply(world, nested.apply)
			// The synthetic design has no promotion or degraded-coverage ledgers.
			wftest.Set(world, shell.Observe(shell.Run("bash", "-c", promoLedgersScript, "promo-ledgers", runParams["records"])), shell.Result{})
			wftest.Set(world, git.Status(runParams["integrationWorktree"]), git.StatusResult{Clean: true})
			// This retained recording names hb5-jme; give its synthetic probe a matching tree.
			for _, epic := range []string{"hb5-jme", "hbc-2ym"} {
				wftest.Set(world, bd.ListByLabel("sp:"+epic), []bd.Issue{{ID: epic + ".1", Parent: epic}})
			}
		case EntrySuperRoast:
			runParams = maps.Clone(params)
			dir, err := os.MkdirTemp(params["workdir"], "probe-")
			if err != nil {
				t.Fatal(err)
			}
			runParams["records"] = filepath.Join(dir, "records")
			r := newRoastRunWithRecords(t, prInput(1), []string{"correctness"}, readyOK, false, assets, runParams["records"])
			world = r.world
		}
		// Round one has a fixture selection for the captured range. Later
		// rounds have no assembler-produced selection; design declares this
		// read too, but its readiness consumes only git tree facts.
		if registration.Def.Name() == EntrySuperDesign || registration.Def.Name() == EntrySuperAuto {
			epic, tag := "E1", "tag1"
			if registration.Def.Name() == EntrySuperAuto {
				epic, tag = "e1", "t1"
			}
			path := filepath.Join(runParams["records"], "sdd", epic+"-plan", "assembled", "roast-code-"+tag+"-r1", "review-inputs.json")
			wftest.Set(world, fsx.ReadJSON[RoastSelection](path, ""), RoastSelection{Status: "complete", Base: checkExampleBase, Head: checkExampleHead, Gaps: []string{}})
			// Only these exact later-round fixture paths are declared absent;
			// other paths remain gaps (redesign can advance round indices).
			for round := 2; round <= 6; round++ {
				path := filepath.Join(runParams["records"], "sdd", epic+"-plan", "assembled", "roast-code-"+tag+"-r"+itoa(round), "review-inputs.json")
				wftest.Unavailable(world, fsx.ReadJSON[RoastSelection](path, ""))
			}
		}
		if registration.Def.Name() == EntrySuperAuto || registration.Def.Name() == EntrySuperDesign {
			wftest.WrapRead(world, func(next func(wf.ObservationDesc) (json.RawMessage, bool)) func(wf.ObservationDesc) (json.RawMessage, bool) {
				return func(d wf.ObservationDesc) (json.RawMessage, bool) {
					if raw, ok := checkerBaselineRead(d, runParams["goal"]); ok {
						return raw, true
					}
					if raw, ok := nested.read(d); ok {
						return raw, true
					}
					return next(d)
				}
			})
		}
		wftest.Set(world, bd.Ready(""), []bd.Issue{})
		wftest.Set(world, gh.PluginJSON("o/p", "v6.8"), gh.Plugin{Name: "superpowers", Version: "6.8"})
		wftest.Set(world, git.WorktreeList(runParams["repo"]), []git.Worktree{})
		wftest.Set(world, git.MergeBase(runParams["repo"], "main", "HEAD"), checkExampleBase)
		wftest.Set(world, git.Head(runParams["integrationWorktree"]), checkExampleHead)
		wftest.Set(world, git.RevParse(runParams["integrationWorktree"], "HEAD"), checkExampleHead)
		wftest.Set(world, git.RevParse(runParams["integrationWorktree"], "main"), checkExampleBase)
		wftest.Set(world, git.MergeBase(runParams["integrationWorktree"], "main", "HEAD"), checkExampleBase)
		// Keep the scenario's explicit repository and records inputs: the World
		// keys its observations by those values. Derive omitted CLI parameters
		// against the actual simulated workspace, never /fixture/super.
		workspace, err := os.Getwd()
		if err != nil {
			t.Fatal(err)
		}
		runParams = maps.Clone(runParams)
		delete(runParams, measurementExecutableParam)
		if err := registration.ResolveRunParams(runParams, wf.RunContext{Assets: assets, Workspace: workspace}); err != nil {
			t.Fatal(err)
		}
		return wftest.New(registration.Def, wftest.WithWorkspace(workspace), wftest.WithAssets(assets), wftest.WithOptions(registration.DefaultOptions), wftest.WithParams(runParams), wftest.WithWorld(world))
	}
}

// The code entry owns report/finish after its child returns. Supply its exact
// synthetic repository facts, just as the top-level auto fixture does.
func checkerCodeReportFacts(w *wftest.World, p map[string]string, assets string) {
	wt, records := p["integrationWorktree"], p["records"]
	observe := func(stdout string, argv ...string) {
		wftest.Set(w, shell.Observe(shell.Run(argv...).In(wt)), shell.Result{Stdout: stdout})
	}
	observe(`{"Run":"fuzz"}`, "cat", filepath.Join(records, statusFileName))
	observe("", "bash", "-c", scopeHistoryReadScript, "scope-history", filepath.Join(records, "design-scope-fuzz-decisions.jsonl"))
	observe("", "bash", "-c", scopeHistoryReadScript, "kept-brief-declined", filepath.Join(records, keptBriefDeclinedPath))
	observe("", "bash", "-c", scopeGradeReceiptsScript, "scope-grade-receipts", records)
	observe("", "bash", "-c", briefGatesScript, "brief-gates", "E1")
	observe(records, "printf", "%s", records)
	observe("status: clean\n", "bash", filepath.Join(assets, "super-auto/scripts/report-status"), filepath.Join(records, RunMDPath), "--tip", checkExampleHead, "--predecessor", "")
	// The report's pair: the merge base the world sets above, and the head.
	observe("", "git", "log", "--format=%H %s", "--end-of-options", checkExampleBase+".."+checkExampleHead)
	wftest.Set(w, git.DiffNames(wt, checkExampleBase, checkExampleHead, reviewPathspec()...), []form.Of[form.RepoPath]{})
	observe("[]", "bash", "-c", epicTreeBeadsScript, "epic-tree-beads", filepath.Join(assets, "super-code/scripts/epic-tree"), "E1")
	wftest.Set(w, bd.ListByLabel("blocker"), []bd.Issue{})
	wftest.Set(w, bd.ListByLabel("verify-for:E1"), []bd.Issue{})
	wftest.Set(w, fsx.Exists(filepath.Join(records, ReportPath)), true)
	wftest.Set(w, fsx.Exists(wt), true)
	wftest.Set(w, git.Status(wt), git.StatusResult{Clean: true})
	wftest.Set(w, bd.CloseEligible("E1"), []string{"E1"})
	wftest.Set(w, shell.Observe(shell.Run("bash", filepath.Join(assets, "super-code/scripts/stop-run-processes"), "--check", wt).In(".")), shell.Result{})
	wftest.Set(w, shell.Observe(shell.Run("cat", filepath.Join(records, RunMDPath))), shell.Result{Stdout: "phase: finish\n"})
}

// manualUncertainAdvisory is the sentence wftest's checker writes when a
// state's uncertain effect has no Uncertain route and ends in manual
// verification (wftest fuzz.go externalStop): "no Uncertain route: uncertain
// effect at <state> ends in manual verification". wftest reports it only as
// text; the state it names is checked by membership in the baseline.
const manualUncertainPrefix, manualUncertainSuffix = "no Uncertain route: uncertain effect at ", " ends in manual verification"

// manualUncertainStates is the states the checker's advisories name as ending
// in manual verification.
func manualUncertainStates(advisories []string) []string {
	var out []string
	for _, a := range advisories {
		if state, ok := strings.CutPrefix(a, manualUncertainPrefix); ok {
			if state, ok = strings.CutSuffix(state, manualUncertainSuffix); ok {
				out = append(out, state)
			}
		}
	}
	return out
}
