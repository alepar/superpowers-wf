package superauto

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/form"
	"github.com/alepar/super-workflow/docs/proposals/go-api/fsx"
	"github.com/alepar/super-workflow/docs/proposals/go-api/git"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

func TestShape1DefinitionLintAndStates(t *testing.T) {
	t.Parallel()
	for _, d := range []*wf.Def{Definition(), SuperCode(), SuperDesign()} {
		if probs := d.Lint(); len(probs) > 0 {
			for _, p := range probs {
				t.Errorf("%s Lint: %s", d.Name(), p.Line())
			}
		}
	}

	view := wf.Inspect(Definition())
	states := map[string]wf.StateView{}
	var walk func(wf.DefView)
	walk = func(v wf.DefView) {
		for _, s := range v.States {
			states[v.Name+"/"+s.Name] = s
		}
		for _, c := range v.Children {
			walk(c)
		}
	}
	walk(view)

	for _, want := range []string{
		"superauto/PostTaskEval",
		"superauto/PostTaskEvalMerge",
		"superauto/TipAcceptPrep",
		"superauto/CritiqueVerifyReplay",
		"superauto/ProductCritiqueVerifyPrep",
		"superauto/ProductCritiqueVerify",
		"superauto/FinalCritiqueReplayPrep",
		"superauto/FinalCritiqueReplay",
		"product-critique/ProductCritiquePrep",
		"product-critique/ProductCritique",
		"spec-oracle-eval/SpecOracleEval",
		"spec-oracle-eval/SpecOracleAdjudicate",
		"test-diff-audit/TestDiffAuditPrep",
		"test-diff-audit/TestDiffAudit",
		"critique-scenario-replay/ReplayScenario",
		"task-worker/TaskRecoverPrep",
		"task-worker/TaskRecover",
	} {
		if _, ok := states[want]; !ok {
			t.Errorf("missing expected state %q", want)
		}
	}

	for _, retired := range []string{
		"superauto/ProductPolishPrep",
		"superauto/ProductPolish",
		"superauto/ProductPolishLand",
		"superauto/ProductPolishRemoveWT",
		"superauto/ProductCritiqueExit",
		"superauto/PostOracleRoute",
	} {
		if _, ok := states[retired]; ok {
			t.Errorf("retired state %q must not exist in Definition()", retired)
		}
	}

	if len(states["superauto/PostTaskEval"].Labels) > 0 {
		t.Errorf("PostTaskEval must have zero parent labels so child templates stay isolated, got %v", states["superauto/PostTaskEval"].Labels)
	}
	if strings.Contains(states["product-critique/ProductCritique"].Dispatch, "writable") {
		t.Errorf("ProductCritique must be non-writable on the integration tree, got dispatch=%q", states["product-critique/ProductCritique"].Dispatch)
	}
	if strings.Contains(states["superauto/ProductCritiqueVerify"].Dispatch, "writable") {
		t.Errorf("ProductCritiqueVerify must be non-writable on the integration tree, got dispatch=%q", states["superauto/ProductCritiqueVerify"].Dispatch)
	}
}

func TestProductCritiqueChecksAndScenarioContracts(t *testing.T) {
	t.Parallel()

	// Verify per-scenario replay Python harness uses 570.0s (<10m engine cap headroom)
	// and has NO arbitrary 60s or 450s cap.
	if !strings.Contains(critiqueSingleReplayPy, "570.0") {
		t.Error("critiqueSingleReplayPy missing 570.0s (<10m) clean teardown budget")
	}
	for _, bannedCap := range []string{"60.0", "180.0", "450.0"} {
		if strings.Contains(critiqueSingleReplayPy, bannedCap) {
			t.Errorf("critiqueSingleReplayPy must not contain arbitrary timeout cap %q", bannedCap)
		}
	}

	if err := validateProductCritique(ProductCritiqueOutput{
		Verdict: "pass",
		Summary: "Built binary and ran CLI with --help, valid input, and malformed input; all passed.",
		Defects: []ProductDefect{},
	}); err != nil {
		t.Errorf("valid pass rejected: %v", err)
	}
	if err := validateProductCritique(ProductCritiqueOutput{
		Verdict: "pass",
		Summary: "Built binary and ran CLI with --help, valid input, and malformed input; all passed.",
		Defects: []ProductDefect{{
			Severity:    SeverityNit,
			Area:        "Help spacing",
			Observed:    "Extra blank line in --help output.",
			Expected:    "Single blank line.",
			FixGuidance: "Trim trailing newline in usage text.",
		}},
	}); err != nil {
		t.Errorf("valid pass with Nit-only defect rejected: %v", err)
	}
	for _, badSev := range []RoastSeverity{SeverityBlocking, SeverityShouldFix, RoastSeverity("blocking"), RoastSeverity("should-fix")} {
		if err := validateProductCritique(ProductCritiqueOutput{
			Verdict: "pass",
			Summary: "Built binary and ran CLI with --help, valid input, and malformed input; all passed.",
			Defects: []ProductDefect{{
				Severity:    badSev,
				Area:        "CLI flags",
				Observed:    "Broken flag.",
				Expected:    "Works.",
				FixGuidance: "Fix flag.",
			}},
		}); err == nil {
			t.Errorf("pass verdict with %q defect should be rejected", badSev)
		}
	}
	if err := validateProductCritique(ProductCritiqueOutput{
		Verdict: "pass",
		Summary: "ok",
		Defects: []ProductDefect{},
	}); err == nil {
		t.Error("trivial pass summary should be rejected")
	}
	if err := validateProductCritique(ProductCritiqueOutput{
		Verdict: "revise",
		Summary: "Found broken flag.",
		Defects: nil,
	}); err == nil {
		t.Error("revise with empty defects should be rejected")
	}

	// spw-mu4s.7: Refuse SUITE_COMMAND inside CritiqueScenario.Command.
	if err := validateProductCritiqueWithSuite(ProductCritiqueOutput{
		Verdict: "pass",
		Summary: "Exercised CLI end-to-end across valid and invalid inputs.",
		Defects: []ProductDefect{},
		Scenarios: []CritiqueScenario{{
			ID:           "S1",
			Title:        "full suite",
			Command:      "npm test -- --run",
			ExpectedExit: 0,
			Status:       "pass",
			Observed:     "all green",
		}},
	}, "  npm   test -- --run "); err == nil || !strings.Contains(err.Error(), "SUITE_COMMAND") {
		t.Errorf("expected SUITE_COMMAND scenario refusal, got %v", err)
	}

	// spw-mu4s.7: Refuse brittle exact test-count substrings in ExpectedOutput, allow normal domain substrings.
	for _, brittle := range []string{"67 passed", "42 tests passed", "10 passed, 0 failed", "1 spec passed"} {
		if err := validateProductCritiqueWithSuite(ProductCritiqueOutput{
			Verdict: "pass",
			Summary: "Exercised CLI end-to-end across valid and invalid inputs.",
			Defects: []ProductDefect{},
			Scenarios: []CritiqueScenario{{
				ID:             "S1",
				Title:          "brittle count",
				Command:        "./bin/app --check",
				ExpectedExit:   0,
				ExpectedOutput: brittle,
				Status:         "pass",
				Observed:       brittle,
			}},
		}, "go test ./..."); err == nil || !strings.Contains(err.Error(), "brittle exact test count") {
			t.Errorf("expected brittle test count %q to be refused, got %v", brittle, err)
		}
	}
	for _, domainOut := range []string{"status: ready", "score=100", "level 3 unlocked"} {
		if err := validateProductCritiqueWithSuite(ProductCritiqueOutput{
			Verdict: "pass",
			Summary: "Exercised CLI end-to-end across valid and invalid inputs.",
			Defects: []ProductDefect{},
			Scenarios: []CritiqueScenario{{
				ID:             "S1",
				Title:          "domain output",
				Command:        "./bin/app --status",
				ExpectedExit:   0,
				ExpectedOutput: domainOut,
				Status:         "pass",
				Observed:       domainOut,
			}},
		}, "go test ./..."); err != nil {
			t.Errorf("domain expectedOutput %q should be accepted, got %v", domainOut, err)
		}
	}

	// spw-mu4s.7: Superseding timed-out Round-1 scenarios in ProductCritiqueVerify.
	prepTimeout := productCritiquePrepOut{
		SuiteCommand:         "go test ./...",
		ScenarioReplayFailed: 1,
		ScenarioReplayReport: CritiqueReplayReport{
			Ran:           true,
			Total:         2,
			Passed:        1,
			Failed:        1,
			TimedOutCount: 1,
			Results: []CritiqueScenarioReplay{
				{ID: "S1", Title: "monolithic flow", Passed: false, TimedOut: true, ActualExit: 124},
				{ID: "S2", Title: "fast check", Passed: true, ActualExit: 0},
			},
		},
	}
	// Unsuperseded timeout -> refused!
	if err := validateProductCritiqueVerify(ProductCritiqueOutput{
		Verdict: "pass",
		Summary: "Verified all Round 1 flows manually and deterministically.",
		Defects: []ProductDefect{},
	}, prepTimeout); err == nil || !strings.Contains(err.Error(), "not superseded") {
		t.Errorf("expected unsuperseded timeout refusal, got %v", err)
	}
	// Superseded by passing Round-2 scenario -> ACCEPTED!
	r2Superseding := []CritiqueScenario{
		{ID: "S1", Title: "split flow part A", Supersedes: []string{"R1-S1"}, Command: "./app --part-a", ExpectedExit: 0, Status: "pass", Observed: "ok A"},
		{ID: "S2", Title: "split flow part B", Supersedes: []string{"S1"}, Command: "./app --part-b", ExpectedExit: 0, Status: "pass", Observed: "ok B"},
	}
	if err := validateProductCritiqueVerify(ProductCritiqueOutput{
		Verdict:   "pass",
		Summary:   "Split timed-out R1-S1 into focused passing scenarios S1 and S2.",
		Defects:   []ProductDefect{},
		Scenarios: r2Superseding,
	}, prepTimeout); err != nil {
		t.Errorf("expected superseded timeout pass to be accepted, got %v", err)
	}
	// Non-timeout failure -> ALWAYS refused even if Supersedes is set!
	prepRealFail := prepTimeout
	prepRealFail.ScenarioReplayReport.Results = []CritiqueScenarioReplay{
		{ID: "S1", Title: "broken assertion", Passed: false, TimedOut: false, ActualExit: 1},
	}
	if err := validateProductCritiqueVerify(ProductCritiqueOutput{
		Verdict:   "pass",
		Summary:   "Attempted to supersede a genuine exit-1 failure.",
		Defects:   []ProductDefect{},
		Scenarios: r2Superseding,
	}, prepRealFail); err == nil {
		t.Error("expected non-timeout failure to be refused even when Supersedes is declared")
	}

	// mergeCritiqueScenarios drops superseded timed-out R1-S1 while keeping R1-S2 and R2-S1/R2-S2.
	r1List := []CritiqueScenario{
		{ID: "S1", Title: "monolithic flow", Command: "./app --monolith", ExpectedExit: 0, Status: "pass", Observed: "slow"},
		{ID: "S2", Title: "fast check", Command: "./app --fast", ExpectedExit: 0, Status: "fail", Observed: "fixed now"},
	}
	merged := mergeCritiqueScenarios(r1List, r2Superseding, prepTimeout.ScenarioReplayReport)
	var mergedIDs []string
	for _, sc := range merged {
		mergedIDs = append(mergedIDs, sc.ID+":"+sc.Status)
		if sc.Command == "./app --monolith" {
			t.Errorf("superseded timed-out R1-S1 should have been retired from merged scenarios: %+v", merged)
		}
	}
	if want := "R1-S2:pass,R2-S1:pass,R2-S2:pass"; strings.Join(mergedIDs, ",") != want {
		t.Errorf("merged scenarios = %v, want %s", mergedIDs, want)
	}

	rendered := formatProductDefects([]ProductDefect{{
		Severity:    SeverityShouldFix,
		Area:        "Error messages",
		Observed:    "Prints stack trace on missing file.",
		Expected:    "Prints concise user-facing error and exits 1.",
		FixGuidance: "Handle os.ErrNotExist cleanly.",
	}})
	if !strings.Contains(rendered, "[Should-fix] Error messages") || !strings.Contains(rendered, "Handle os.ErrNotExist cleanly.") {
		t.Errorf("unexpected formatted defects: %q", rendered)
	}
}

func TestShape1ModelClassWiring(t *testing.T) {
	t.Parallel()
	view := wf.Inspect(Definition())
	states := map[string]wf.StateView{}
	var walk func(wf.DefView)
	walk = func(v wf.DefView) {
		for _, s := range v.States {
			states[v.Name+"/"+s.Name] = s
		}
		for _, c := range v.Children {
			walk(c)
		}
	}
	walk(view)

	for _, name := range []string{
		"superauto/Design",
		"superauto/DesignRefine",
		"task-worker/TaskWorker",
		"task-worker/TaskRecover",
		"product-critique/ProductCritique",
		"superauto/ProductCritiqueVerify",
		"spec-oracle-eval/SpecOracleAdjudicate",
	} {
		s, ok := states[name]
		if !ok {
			t.Fatalf("missing state %q", name)
		}
		found := false
		for _, in := range s.Inputs {
			if strings.Contains(in, "model-class MODEL_CLASS") {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("state %q missing model-class MODEL_CLASS input (inputs=%v)", name, s.Inputs)
		}
	}
}

func TestTaskWorkerBlockedRoutesToRecoverWithoutRecoveryPause(t *testing.T) {
	t.Parallel()

	repo := preflightReadyRepo(t, "main")
	specRel := "docs/spec.md"
	if err := os.MkdirAll(filepath.Dir(filepath.Join(repo, specRel)), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, specRel), []byte("# Spec\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	testGitCmd(t, repo, "add", specRel)
	testGitCmd(t, repo, "commit", "-q", "-m", "add spec")
	baseSHA := testGitCmd(t, repo, "rev-parse", "HEAD")

	intTreeRel := ".worktrees/super-auto/rec-test"
	intBranch := "super-auto/rec-test"
	testGitCmd(t, repo, "worktree", "add", "-q", "-b", intBranch, filepath.Join(repo, intTreeRel), baseSHA)

	type (
		RunGraph struct{}
		AllDone  struct{}
		Partial  struct{}
	)
	parent := wf.New("test-task-worker-recovery")
	g := wf.NewSpawnGraph[RunGraph](parent, func(wf.Ctx) (wf.GraphSpec, error) {
		return wf.GraphSpec{
			Nodes: []wf.NodeSpec{{
				ID:       "T1",
				Template: "task-worker",
				Tier:     wf.TierStandard,
				Input: TaskWorkerInput{
					Mode:              WorkerModeTask,
					TaskID:            "T1",
					Slug:              "rec-test",
					Title:             "Test task",
					Goal:              "Verify recovery routing",
					Paths:             []string{"README.md"},
					SpecPath:          specRel,
					IntegrationTree:   intTreeRel,
					IntegrationBranch: intBranch,
					BaseSHA:           baseSHA,
					SuiteCommand:      "true",
					BuildCommand:      "",
				},
			}},
		}, nil
	}).
		Template("task-worker", taskWorkerChild().Def()).
		Bounds(wf.GraphBounds{MaxNodes: 4, MaxDepth: 2, MaxExpandRounds: 2})
	allDone := wf.NewTerminal[AllDone](parent, wf.Success)
	partial := wf.NewTerminal[Partial](parent, wf.Partial)
	g.Join(wf.AllSettled(), g.To(allDone, "all done"), g.To(partial, "partial"))

	reg := wf.NewAdapters()
	for _, rt := range []wf.AdapterRuntime{fsx.Runtime(fsx.Config{}), shell.Runtime(shell.Config{}), git.Runtime(git.Config{})} {
		if err := reg.Register(rt); err != nil {
			t.Fatal(err)
		}
	}
	stateDir := filepath.Join(t.TempDir(), "state")
	x := wf.NewEngine(wf.FileJournal(stateDir), reg, wf.EngineOptions{
		Defs:      []*wf.Def{parent},
		Assets:    skillsRootDir(t),
		Harness:   "claude",
		Workspace: repo,
		RunDir:    func(r wf.RunID) string { return filepath.Join(stateDir, "runs", string(r)) },
	})
	runID, err := x.Run(parent, nil, Options{Autonomous: true})
	if err != nil {
		t.Fatalf("run: %v", err)
	}

	next := func() wf.Instruction {
		t.Helper()
		for range 16 {
			ins, err := x.Next(runID, "")
			if err != nil {
				t.Fatalf("next: %v", err)
			}
			if len(ins) == 0 {
				continue
			}
			if len(ins) != 1 {
				t.Fatalf("expected 1 instruction, got %d: %+v", len(ins), ins)
			}
			return ins[0]
		}
		t.Fatalf("no instruction after 16 Next calls")
		return wf.Instruction{}
	}

	in := next()
	if in.Kind != wf.InstructionAgent || !strings.HasSuffix(in.State, "TaskWorker") {
		t.Fatalf("step 1: got %v %s, want Agent TaskWorker", in.Kind, in.State)
	}
	if _, err := x.FailedAs(runID, in.Name, "worker stuck on build", wf.FailBlocked); err != nil {
		t.Fatalf("FailedAs TaskWorker: %v", err)
	}

	in = next()
	if in.Kind != wf.InstructionAgent || !strings.HasSuffix(in.State, "TaskRecover") {
		t.Fatalf("step 2: got %v %s, want Agent TaskRecover directly (no intermediate coordinator recovery pause)", in.Kind, in.State)
	}

	if _, err := x.FailedAs(runID, in.Name, "recover also blocked", wf.FailBlocked); err != nil {
		t.Fatalf("FailedAs TaskRecover: %v", err)
	}
	in = next()
	if in.Kind != wf.InstructionRecovery || !strings.HasSuffix(in.State, "TaskRecover") {
		t.Fatalf("step 3: got %v %s, want InstructionRecovery for TaskRecover", in.Kind, in.State)
	}

	if err := x.Recover(runID, in.Name, wf.RecoveryGiveUp); err != nil {
		t.Fatalf("Recover TaskRecover: %v", err)
	}
	in = next()
	if in.Kind != wf.InstructionEnded {
		t.Fatalf("step 4: got %v outcome=%s, want Ended", in.Kind, in.Outcome)
	}
	recs, err := wf.ReadJournal(stateDir, runID)
	if err != nil {
		t.Fatalf("ReadJournal: %v", err)
	}
	settledFailed := false
	for _, r := range recs {
		if r.Kind == wf.JournalChildSettled && strings.Contains(string(r.Data), `"Terminal":"TaskWorkerFailed"`) {
			settledFailed = true
			break
		}
	}
	if !settledFailed {
		t.Fatalf("expected T1 to settle at TaskWorkerFailed after TaskRecover give-up")
	}
}

func TestProductCritiqueReadinessAndWorktreeIsolation(t *testing.T) {
	t.Parallel()

	type scenario struct {
		name               string
		critiqueBehavior   func(round int, x *wf.Engine, runID wf.RunID, in wf.Instruction)
		fixBehavior        func(repo, intWT string, x *wf.Engine, runID wf.RunID, in wf.Instruction)
		suiteCommand       string
		wantOutcome        wf.Outcome
		wantReady          bool
		wantBlocking       int
		wantShouldFix      int
		wantReasonContains string
		wantFixedFile      bool
	}

	commitFile := func(t *testing.T, wt, file, body, msg string) string {
		t.Helper()
		if err := os.WriteFile(filepath.Join(wt, file), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		testGitCmd(t, wt, "add", file)
		testGitCmd(t, wt, "commit", "-q", "-m", msg)
		return testGitCmd(t, wt, "rev-parse", "HEAD")
	}

	cases := []scenario{
		{
			name:         "round_cap_without_confirming_pass_is_partial",
			suiteCommand: "true",
			critiqueBehavior: func(round int, x *wf.Engine, runID wf.RunID, in wf.Instruction) {
				sev := SeverityBlocking
				area := "CLI output"
				if round == 2 {
					sev = SeverityShouldFix
					area = "Error formatting"
				}
				out, _ := json.Marshal(ProductCritiqueOutput{
					Verdict: "revise",
					Summary: fmt.Sprintf("Round %d critique found concrete defect.", round),
					Defects: []ProductDefect{{
						Severity:    sev,
						Area:        area,
						Observed:    fmt.Sprintf("Round %d defect observed", round),
						Expected:    "Matches GOAL cleanly",
						FixGuidance: "Fix implementation and verify end-to-end",
					}},
				})
				if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: out}); err != nil {
					t.Fatalf("submit ProductCritique r%d: %v", round, err)
				}
			},
			fixBehavior: func(repo, intWT string, x *wf.Engine, runID wf.RunID, in wf.Instruction) {
				wtRel := strings.TrimSpace(in.Inputs["WORKTREE"])
				if wtRel == "" || filepath.Join(repo, wtRel) == intWT {
					t.Fatalf("FixTasks worker must run in isolated worktree, got %q (integration=%q)", wtRel, intWT)
				}
				sha := commitFile(t, filepath.Join(repo, wtRel), "fix-r1.txt", "fixed\n", "fix critique defect")
				out, _ := json.Marshal(TaskWorkerOutput{Head: sha, TestsPassed: true, Summary: "fixed round 1 critique defect"})
				if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: out}); err != nil {
					t.Fatalf("submit fix worker: %v", err)
				}
			},
			wantOutcome:        wf.Partial,
			wantReady:          false,
			wantBlocking:       0,
			wantShouldFix:      1,
			wantReasonContains: "round cap (2)",
			wantFixedFile:      true,
		},
		{
			name:         "critique_blocked_give_up_is_partial",
			suiteCommand: "true",
			critiqueBehavior: func(_ int, x *wf.Engine, runID wf.RunID, in wf.Instruction) {
				if _, err := x.FailedAs(runID, in.Name, "critique environment blocked", wf.FailBlocked); err != nil {
					t.Fatalf("FailedAs ProductCritique: %v", err)
				}
			},
			wantOutcome:        wf.Partial,
			wantReady:          false,
			wantBlocking:       0,
			wantShouldFix:      0,
			wantReasonContains: "product critique failed or was blocked",
		},
		{
			name:         "fix_worker_blocked_with_dirty_files_keeps_integration_tree_clean_and_is_partial",
			suiteCommand: "test ! -e dirty-leak.txt",
			critiqueBehavior: func(round int, x *wf.Engine, runID wf.RunID, in wf.Instruction) {
				out, _ := json.Marshal(ProductCritiqueOutput{
					Verdict: "revise",
					Summary: fmt.Sprintf("Round %d critique found blocking defect.", round),
					Defects: []ProductDefect{{
						Severity:    SeverityBlocking,
						Area:        "Core command",
						Observed:    "Exits non-zero on valid input",
						Expected:    "Exits 0 with formatted output",
						FixGuidance: "Fix argument parsing",
					}},
				})
				if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: out}); err != nil {
					t.Fatalf("submit ProductCritique r%d: %v", round, err)
				}
			},
			fixBehavior: func(repo, intWT string, x *wf.Engine, runID wf.RunID, in wf.Instruction) {
				wtRel := strings.TrimSpace(in.Inputs["WORKTREE"])
				fixWT := filepath.Join(repo, wtRel)
				if wtRel == "" || fixWT == intWT {
					t.Fatalf("FixTasks worker must run in isolated worktree, got %q (integration=%q)", wtRel, intWT)
				}
				_ = os.WriteFile(filepath.Join(fixWT, "dirty-leak.txt"), []byte("uncommitted\n"), 0o644)
				_ = os.WriteFile(filepath.Join(fixWT, "T1.txt"), []byte("dirty modification\n"), 0o644)
				if _, err := x.FailedAs(runID, in.Name, "fix worker blocked mid-edit", wf.FailBlocked); err != nil {
					t.Fatalf("FailedAs fix worker: %v", err)
				}
			},
			wantOutcome:        wf.Partial,
			wantReady:          false,
			wantBlocking:       1,
			wantShouldFix:      0,
			wantReasonContains: "round cap (2)",
		},
		{
			name:         "round_1_revise_then_fix_tasks_and_round_2_verify_pass_is_success",
			suiteCommand: "test -f fix-r1.txt",
			critiqueBehavior: func(round int, x *wf.Engine, runID wf.RunID, in wf.Instruction) {
				var out json.RawMessage
				if round == 1 {
					out, _ = json.Marshal(ProductCritiqueOutput{
						Verdict: "revise",
						Summary: "Round 1 critique found missing fix-r1.txt.",
						Defects: []ProductDefect{{
							Severity:    SeverityBlocking,
							Area:        "Artifact output",
							Observed:    "fix-r1.txt missing",
							Expected:    "fix-r1.txt present",
							FixGuidance: "Add fix-r1.txt",
						}},
						Scenarios: []CritiqueScenario{
							{ID: "S1", Title: "T1 content", Command: "grep -qx t1 T1.txt", ExpectedExit: 0, Status: "pass", Observed: "T1.txt ok"},
							{ID: "S2", Title: "fix-r1 content", Command: "grep -qx fixed fix-r1.txt", ExpectedExit: 0, Status: "fail", Observed: "missing"},
						},
					})
				} else {
					if !strings.Contains(in.Inputs["SCENARIO_REPLAY_RESULTS"], "[S1] PASS") ||
						!strings.Contains(in.Inputs["SCENARIO_REPLAY_RESULTS"], "[S2] PASS") {
						t.Errorf("expected parallel wf.Map CritiqueVerifyReplay to report [S1] PASS and [S2] PASS:\n%s", in.Inputs["SCENARIO_REPLAY_RESULTS"])
					}
					out, _ = json.Marshal(ProductCritiqueOutput{
						Verdict: "pass",
						Summary: "Round 2 verified fix-r1.txt end-to-end at tip and all GOAL checks passed.",
						Defects: []ProductDefect{},
					})
				}
				if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: out}); err != nil {
					t.Fatalf("submit ProductCritique r%d: %v", round, err)
				}
			},
			fixBehavior: func(repo, intWT string, x *wf.Engine, runID wf.RunID, in wf.Instruction) {
				wtRel := strings.TrimSpace(in.Inputs["WORKTREE"])
				if wtRel == "" || filepath.Join(repo, wtRel) == intWT {
					t.Fatalf("FixTasks worker must run in isolated worktree, got %q (integration=%q)", wtRel, intWT)
				}
				sha := commitFile(t, filepath.Join(repo, wtRel), "fix-r1.txt", "fixed\n", "fix r1")
				out, _ := json.Marshal(TaskWorkerOutput{Head: sha, TestsPassed: true, Summary: "added fix-r1.txt"})
				if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: out}); err != nil {
					t.Fatalf("submit fix worker: %v", err)
				}
			},
			wantOutcome:   wf.Success,
			wantReady:     true,
			wantBlocking:  0,
			wantShouldFix: 0,
			wantFixedFile: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			repo := preflightReadyRepo(t, "main")
			reg := wf.NewAdapters()
			for _, rt := range []wf.AdapterRuntime{fsx.Runtime(fsx.Config{}), shell.Runtime(shell.Config{}), git.Runtime(git.Config{})} {
				if err := reg.Register(rt); err != nil {
					t.Fatal(err)
				}
			}
			stateDir := filepath.Join(t.TempDir(), "state")
			def := Definition()
			x := wf.NewEngine(wf.FileJournal(stateDir), reg, wf.EngineOptions{
				Defs:      []*wf.Def{def},
				Assets:    skillsRootDir(t),
				Harness:   "claude",
				Workspace: repo,
				RunDir:    func(r wf.RunID) string { return filepath.Join(stateDir, "runs", string(r)) },
			})
			slug := "pc-iso"
			runID, err := x.Run(def, map[string]string{
				"goal":           "Verify product critique readiness and worktree isolation",
				"slug":           slug,
				"base":           "main",
				"repo":           ".",
				DesignRoastParam: string(DepthOff),
				CodeRoastParam:   string(DepthOff),
				SpecOracleParam:  string(DepthOff),
				"suite-command":  tc.suiteCommand,
				"build-command":  "",
			}, Options{Autonomous: true, SkipPlanRoast: true, SkipCodeRoast: true, SkipSpecOracle: true})
			if err != nil {
				t.Fatalf("run: %v", err)
			}

			intWT := filepath.Join(repo, ".worktrees/super-auto", slug)
			critiqueRounds := 0
			ended := false
			var endOutcome wf.Outcome

			for range 200 {
				ins, err := x.Next(runID, "")
				if err != nil {
					t.Fatalf("next: %v", err)
				}
				if len(ins) == 0 {
					continue
				}
				if ins[0].Kind == wf.InstructionEnded {
					ended = true
					endOutcome = ins[0].Outcome
					break
				}
				for _, in := range ins {
					switch in.Kind {
					case wf.InstructionHumanGate:
						if err := x.Answer(runID, in.State, "coordinator"); err != nil {
							t.Fatalf("answer %s: %v", in.State, err)
						}
					case wf.InstructionRecovery:
						if err := x.Recover(runID, in.Name, wf.RecoveryGiveUp); err != nil {
							t.Fatalf("recover %s: %v", in.Name, err)
						}
					case wf.InstructionAgent:
						switch {
						case in.State == "Design":
							specRel := "docs/superpowers/specs/" + slug + "/design.md"
							_ = os.MkdirAll(filepath.Dir(filepath.Join(intWT, specRel)), 0o755)
							_ = os.WriteFile(filepath.Join(intWT, specRel), []byte("# Spec\n"), 0o644)
							testGitCmd(t, intWT, "add", specRel)
							testGitCmd(t, intWT, "commit", "-q", "-m", "add spec")
							out := json.RawMessage(`{"specPath":"` + specRel + `","summary":"spec","tasks":[{"id":"T1","title":"task 1","goal":"g1","paths":["T1.txt"]}]}`)
							if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: out}); err != nil {
								t.Fatalf("submit Design: %v", err)
							}
						case in.State == "DesignTrim":
							if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: passThroughDesignTrim(t, in)}); err != nil {
								t.Fatalf("submit DesignTrim: %v", err)
							}
						case strings.HasSuffix(in.State, "TaskWorker") && !strings.HasPrefix(strings.TrimSpace(in.Inputs["TASK_ID"]), "fix-"):
							wt := filepath.Join(repo, strings.TrimSpace(in.Inputs["WORKTREE"]))
							sha := commitFile(t, wt, "T1.txt", "t1\n", "task T1")
							out, _ := json.Marshal(TaskWorkerOutput{Head: sha, TestsPassed: true, Summary: "done T1"})
							if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: out}); err != nil {
								t.Fatalf("submit TaskWorker: %v", err)
							}
						case (strings.HasSuffix(in.State, "TaskWorker") || strings.HasSuffix(in.State, "TaskRecover")) &&
							(strings.HasPrefix(strings.TrimSpace(in.Inputs["TASK_ID"]), "fix-") || strings.Contains(in.Child, "fix-")):
							if strings.HasSuffix(in.State, "TaskRecover") {
								if _, err := x.FailedAs(runID, in.Name, "recover also blocked", wf.FailBlocked); err != nil {
									t.Fatalf("FailedAs TaskRecover: %v", err)
								}
							} else if tc.fixBehavior != nil {
								tc.fixBehavior(repo, intWT, x.(*wf.Engine), runID, in)
							}
						case strings.HasSuffix(in.State, "ProductCritique") || in.State == "ProductCritiqueVerify":
							critiqueRounds++
							if tc.critiqueBehavior != nil {
								tc.critiqueBehavior(critiqueRounds, x.(*wf.Engine), runID, in)
							}
						default:
							t.Fatalf("unexpected agent state %s", in.State)
						}
					}
				}
			}

			if !ended || endOutcome != tc.wantOutcome {
				t.Fatalf("ended=%v outcome=%s, want %s", ended, endOutcome, tc.wantOutcome)
			}

			if st := testGitCmd(t, intWT, "status", "--porcelain"); st != "" {
				t.Errorf("integration worktree is dirty:\n%s", st)
			}
			if _, err := os.Stat(filepath.Join(intWT, "dirty-leak.txt")); err == nil {
				t.Errorf("dirty-leak.txt leaked into integration worktree")
			}
			if tc.wantFixedFile {
				if _, err := os.Stat(filepath.Join(intWT, "fix-r1.txt")); err != nil {
					t.Errorf("expected fix-r1.txt merged into integration worktree: %v", err)
				}
			}

			rawAssess, err := os.ReadFile(filepath.Join(stateDir, "runs", string(runID), "records", AssessmentPath))
			if err != nil {
				t.Fatalf("read assessment.json: %v", err)
			}
			var payload struct {
				Facts      ReadinessFacts      `json:"facts"`
				Assessment ReadinessAssessment `json:"assessment"`
			}
			if err := json.Unmarshal(rawAssess, &payload); err != nil {
				t.Fatalf("decode assessment.json: %v", err)
			}
			if payload.Assessment.Ready != tc.wantReady {
				t.Errorf("assessment.Ready = %v, want %v (reasons=%v)", payload.Assessment.Ready, tc.wantReady, payload.Assessment.Reasons)
			}
			if payload.Assessment.OpenBlockingCount != tc.wantBlocking {
				t.Errorf("OpenBlockingCount = %d, want %d", payload.Assessment.OpenBlockingCount, tc.wantBlocking)
			}
			if payload.Assessment.OpenShouldFixCount != tc.wantShouldFix {
				t.Errorf("OpenShouldFixCount = %d, want %d", payload.Assessment.OpenShouldFixCount, tc.wantShouldFix)
			}
			if tc.wantReasonContains != "" {
				joined := strings.Join(payload.Assessment.Reasons, "; ")
				if !strings.Contains(joined, tc.wantReasonContains) {
					t.Errorf("assessment.Reasons = %q, want substring %q", joined, tc.wantReasonContains)
				}
			}
		})
	}
}

// TestParallelPostTaskEvalUnifiedFixTasksAndSupersedesReplay verifies spw-mu4s.5,
// spw-mu4s.7, and spw-mu4s.8 end-to-end in a single full workflow run:
//  1. All 4 read-only evaluators (SpecOracleEval/Adjudicate, ProductCritique,
//     TestDiffAudit, RoastCode) fan out in parallel inside PostTaskEval.
//  2. StepBack accepts uncapped (>5,000-char) Diagnosis and Guidance.
//  3. Overlapping findings across all 4 sources on app.sh bundle into ONE cohesive
//     FixTasks worker.
//  4. After VerifySuite passes, CritiqueVerifyReplay (wf.Map) runs Round-1 scenarios,
//     ProductCritiqueVerify supersedes a timed-out Round-1 scenario (exit 124) with
//     a focused passing Round-2 scenario, and FinalCritiqueReplay runs only the new
//     Round-2 scenario (retiring the timed-out R1 scenario and reusing cached R1 passes).
func TestParallelPostTaskEvalUnifiedFixTasksAndSupersedesReplay(t *testing.T) {
	t.Parallel()
	isolate(t)

	repo := preflightReadyRepo(t, "main")
	def := Definition()
	x, stateDir := newWave1Engine(t, def, repo)
	slug := "pte-parallel"

	runID, err := x.Run(def, map[string]string{
		"goal":               "Ship app.sh supporting --hello and --export with real tests",
		"slug":               slug,
		"base":               "main",
		"repo":               ".",
		DesignRoastParam:     string(DepthOff),
		CodeRoastParam:       string(DepthStandard),
		ProductCritiqueParam: string(DepthStandard),
		SpecOracleParam:      string(DepthStandard),
		"suite-command":      "sh test_app.sh",
	}, Options{Autonomous: true, SkipPlanRoast: true, Scouts: ScoutsSame})
	if err != nil {
		t.Fatalf("run: %v", err)
	}

	intWT := filepath.Join(repo, ".worktrees/super-auto", slug)
	var (
		firstPostEvalBatch []string
		fixWorkerCount     int
		fixSummary         string
		sawStepBack        bool
		sawVerify          bool
		ended              bool
		endOutcome         wf.Outcome
	)

	for range 260 {
		ins, err := x.Next(runID, "")
		if err != nil {
			t.Fatalf("next: %v", err)
		}
		if len(ins) == 0 {
			continue
		}
		if ins[0].Kind == wf.InstructionEnded {
			ended = true
			endOutcome = ins[0].Outcome
			break
		}
		if len(firstPostEvalBatch) == 0 {
			var batch []string
			for _, in := range ins {
				if strings.HasPrefix(in.Child, "PostTaskEval") {
					batch = append(batch, in.Child+"/"+in.State)
				}
			}
			if len(batch) > 0 {
				firstPostEvalBatch = batch
			}
		}
		for _, in := range ins {
			switch in.Kind {
			case wf.InstructionHumanGate:
				_ = x.Answer(runID, in.State, "coordinator")
			case wf.InstructionAgent:
				switch {
				case in.State == "Design":
					specRel := "docs/superpowers/specs/" + slug + "/design.md"
					_ = commitInWorktree(t, intWT, specRel, "# Spec\n--hello -> HI\n--export -> EXPORT_OK\n", "add spec")
					raw, _ := json.Marshal(map[string]any{
						"specPath": specRel,
						"summary":  "Ship app.sh and test_app.sh",
						"requirementChecklist": []map[string]string{
							{"id": "R1", "text": "--hello prints HI"},
							{"id": "R2", "text": "--export prints EXPORT_OK"},
						},
						"tasks": []map[string]any{{
							"id":    "T1",
							"title": "implement app.sh",
							"goal":  "implement app.sh and tests",
							"paths": []string{"app.sh", "test_app.sh"},
						}},
					})
					if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: raw}); err != nil {
						t.Fatalf("submit Design: %v", err)
					}
				case in.State == "DesignTrim":
					_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: passThroughDesignTrim(t, in)})
				case in.State == "SpecOracle":
					visDir := strings.TrimSpace(in.Inputs["VISIBLE_DIR"])
					if !filepath.IsAbs(visDir) {
						visDir = filepath.Join(repo, visDir)
					}
					_ = os.MkdirAll(visDir, 0o755)
					_ = os.WriteFile(filepath.Join(visDir, "o1.sh"), []byte("#!/bin/sh\nsh app.sh --export | grep -qx EXPORT_OK\n"), 0o755)
					raw, _ := json.Marshal(SpecOracleOutput{
						Summary: "Verify --export contract",
						Cases: []OracleCase{{
							ID:             "O1",
							Tier:           OracleTierVisible,
							Title:          "--export prints EXPORT_OK",
							RequirementIDs: []string{"R2"},
							Command:        "sh \"$ORACLE_DIR/visible/o1.sh\"",
							Expected:       "EXPORT_OK",
							Files:          []string{"visible/o1.sh"},
						}},
					})
					_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: raw})
				case strings.HasSuffix(in.State, "TaskWorker") && !strings.HasPrefix(strings.TrimSpace(in.Inputs["TASK_ID"]), "fix-"):
					tw := filepath.Join(repo, strings.TrimSpace(in.Inputs["WORKTREE"]))
					_ = commitInWorktree(t, tw, "app.sh", "#!/bin/sh\nif [ \"$1\" = \"--hello\" ]; then echo HI; exit 0; fi\nif [ \"$1\" = \"--slow\" ]; then exit 124; fi\nexit 1\n", "initial app")
					head := commitInWorktree(t, tw, "test_app.sh", "#!/bin/sh\n# sleep hack\nsh app.sh --hello | grep -qx HI\n", "initial test")
					raw, _ := json.Marshal(TaskWorkerOutput{Head: head, TestsPassed: true, Summary: "initial T1"})
					_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: raw})
				case strings.HasSuffix(in.State, "SpecOracleAdjudicate"):
					ap := form.MustParse[form.RepoPath]("app.sh")
					raw, _ := json.Marshal(SpecOracleAdjudication{
						Summary: "O1 caught missing --export handler",
						Judgments: []OracleCaseJudgment{{
							CaseID:      "O1",
							Verdict:     OracleCodeWrong,
							Severity:    SeverityBlocking,
							Location:    "app.sh:3",
							Paths:       []form.Of[form.RepoPath]{ap},
							Rationale:   "app.sh exits 1 on --export",
							FixGuidance: "Add --export branch printing EXPORT_OK",
						}},
					})
					_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: raw})
				case strings.HasSuffix(in.State, "ProductCritique") && in.State != "ProductCritiqueVerify":
					ap := form.MustParse[form.RepoPath]("app.sh")
					raw, _ := json.Marshal(ProductCritiqueOutput{
						Verdict: "revise",
						Summary: "Exercised --hello (HI) and --export (failed exit 1).",
						Defects: []ProductDefect{{
							Severity:    SeverityShouldFix,
							Area:        "CLI --export UX",
							Observed:    "Exits 1 with empty output",
							Expected:    "Prints EXPORT_OK",
							FixGuidance: "Handle --export cleanly in app.sh",
							Paths:       []form.Of[form.RepoPath]{ap},
						}},
						Scenarios: []CritiqueScenario{
							{ID: "S1", Title: "overly slow monolith", Command: "sh app.sh --slow", ExpectedExit: 0, Status: "fail", Observed: "timed out"},
							{ID: "S2", Title: "hello check", RequirementIDs: []string{"R1"}, Command: "sh app.sh --hello", ExpectedExit: 0, ExpectedOutput: "HI", Status: "pass", Observed: "HI"},
						},
					})
					_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: raw})
				case strings.HasSuffix(in.State, "TestDiffAudit"):
					ap := form.MustParse[form.RepoPath]("app.sh")
					tp := form.MustParse[form.RepoPath]("test_app.sh")
					raw, _ := json.Marshal(TestDiffAuditOutput{
						Clean:   false,
						Summary: "test_app.sh omits --export assertion",
						Findings: []TestAuditFinding{{
							Kind:     "weakened-assertion",
							Location: "test_app.sh:2",
							Paths:    []form.Of[form.RepoPath]{ap, tp},
							Summary:  "Test only checks --hello and omits --export assertion.",
						}},
					})
					_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: raw})
				case strings.HasSuffix(in.State, "RoastExplore") || strings.HasSuffix(in.State, "RoastJudgeExplore"):
					raw, _ := json.Marshal(RoastExploreOut{Loaded: true, FilesRead: []string{"app.sh"}})
					_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: raw})
				case strings.HasSuffix(in.State, "RoastScoutRun"):
					findings := []RoastScoutFinding{}
					if !strings.HasPrefix(in.Child, "FinalFixRoast") && strings.HasPrefix(in.Inputs["LANE_NAME"], "correctness") {
						ap := form.MustParse[form.RepoPath]("app.sh")
						findings = []RoastScoutFinding{{
							Claim:    "app.sh missing --export flag",
							Location: "app.sh:3",
							Paths:    []form.Of[form.RepoPath]{ap},
							Category: "correctness",
							Evidence: "falls through to exit 1",
							Kind:     "ISSUE",
						}}
					}
					raw, _ := json.Marshal(RoastScoutAnswer{Findings: findings})
					_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: raw})
				case strings.HasSuffix(in.State, "RoastDedupe"):
					raw, _ := json.Marshal(RoastDedupeGroups{Groups: []RoastDedupeGroup{{
						IDs:               []int{1},
						SuggestedSeverity: SeverityBlocking,
						Rank:              1,
					}}})
					_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: raw})
				case strings.HasSuffix(in.State, "RoastSeatJudge"):
					writeAllocatedVoteMD(t, in)
					raw, _ := json.Marshal(RoastSeatAnswer{Verdict: "CONFIRM", Severity: SeverityBlocking, Evidence: "confirmed missing --export"})
					_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: raw})
				case in.State == "StepBack":
					sawStepBack = true
					// spw-mu4s.8: Submit >5,000-character Diagnosis and Guidance to verify uncapped schema acceptance!
					longDiag := "Root invariant: app.sh owns all CLI flag dispatch. " + strings.Repeat("Invariant analysis detail. ", 210)
					longGuide := "Cohesive component ownership: update app.sh and app_test.sh together. " + strings.Repeat("Boundary note. ", 360)
					raw, _ := json.Marshal(stepBackAdvice{Diagnosis: longDiag, Guidance: longGuide})
					sub, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: raw})
					if err != nil || len(sub.Refusal) > 0 {
						t.Fatalf("uncapped StepBack (>5000 chars) rejected: err=%v refusal=%v", err, sub.Refusal)
					}
				case strings.HasSuffix(in.State, "TaskWorker") && strings.HasPrefix(strings.TrimSpace(in.Inputs["TASK_ID"]), "fix-"):
					fixWorkerCount++
					fixSummary = in.Inputs["FINDINGS_SUMMARY"]
					tw := filepath.Join(repo, strings.TrimSpace(in.Inputs["WORKTREE"]))
					_ = commitInWorktree(t, tw, "app.sh", "#!/bin/sh\nif [ \"$1\" = \"--hello\" ]; then echo HI; exit 0; fi\nif [ \"$1\" = \"--export\" ]; then echo EXPORT_OK; exit 0; fi\nif [ \"$1\" = \"--slow\" ]; then exit 124; fi\nexit 1\n", "implement --export")
					head := commitInWorktree(t, tw, "test_app.sh", "#!/bin/sh\nsh app.sh --hello | grep -qx HI\nsh app.sh --export | grep -qx EXPORT_OK\n", "test --export")
					raw, _ := json.Marshal(TaskWorkerOutput{Head: head, TestsPassed: true, Summary: "Fixed F1, O1, PC1, TA1 cohesively in app.sh and test_app.sh"})
					_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: raw})
				case in.State == "ProductCritiqueVerify":
					sawVerify = true
					if !strings.Contains(in.Inputs["SCENARIO_REPLAY_RESULTS"], "[S1] TIMEOUT") ||
						!strings.Contains(in.Inputs["SCENARIO_REPLAY_RESULTS"], "[S2] PASS") {
						t.Fatalf("expected [S1] TIMEOUT and [S2] PASS in SCENARIO_REPLAY_RESULTS:\n%s", in.Inputs["SCENARIO_REPLAY_RESULTS"])
					}
					// Supersede timed-out R1-S1 with focused passing scenario S3!
					raw, _ := json.Marshal(ProductCritiqueOutput{
						Verdict: "pass",
						Summary: "Replaced timed-out S1 with focused --export scenario S3 and verified all outputs end-to-end.",
						Defects: []ProductDefect{},
						Scenarios: []CritiqueScenario{{
							ID:             "S3",
							Title:          "focused export check",
							RequirementIDs: []string{"R2"},
							Supersedes:     []string{"R1-S1"},
							Command:        "sh app.sh --export",
							ExpectedExit:   0,
							ExpectedOutput: "EXPORT_OK",
							Status:         "pass",
							Observed:       "EXPORT_OK",
						}},
					})
					sub, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: raw})
					if err != nil || len(sub.Refusal) > 0 {
						t.Fatalf("ProductCritiqueVerify superseding pass refused: err=%v refusal=%v", err, sub.Refusal)
					}
				default:
					t.Fatalf("unexpected state %q", in.State)
				}
			default:
				t.Fatalf("unexpected instruction kind=%v state=%q name=%q cause=%q", in.Kind, in.State, in.Name, in.Cause)
			}
		}
	}

	if !ended || endOutcome != wf.Success {
		t.Fatalf("ended=%v outcome=%v, want true / Success", ended, endOutcome)
	}
	if len(firstPostEvalBatch) < 3 {
		t.Errorf("expected parallel PostTaskEval batch to offer >=3 read-only evaluators simultaneously, got %v", firstPostEvalBatch)
	}
	if !sawStepBack || !sawVerify {
		t.Errorf("sawStepBack=%v sawVerify=%v, want both true", sawStepBack, sawVerify)
	}
	// All 4 connected findings ([F1], [O1], [PC1], [TA1]) touch app.sh -> MUST bundle into 1 cohesive FixTasks worker!
	if fixWorkerCount != 1 {
		t.Errorf("fixWorkerCount = %d, want 1 cohesive connected-component worker", fixWorkerCount)
	}
	for _, wantTag := range []string{"[F1]", "[O1]", "[PC1]", "[TA1]"} {
		if !strings.Contains(fixSummary, wantTag) {
			t.Errorf("cohesive fix worker FINDINGS_SUMMARY missing %s:\n%s", wantTag, fixSummary)
		}
	}
	facts, assess, _ := readWave1Assessment(t, stateDir, runID)
	if !assess.Ready || len(facts.CritiqueScenarioTimeouts) != 0 || len(facts.CritiqueScenarioRegressions) != 0 {
		t.Fatalf("assess.Ready=%v timeouts=%v regressions=%v reasons=%v",
			assess.Ready, facts.CritiqueScenarioTimeouts, facts.CritiqueScenarioRegressions, assess.Reasons)
	}
}
